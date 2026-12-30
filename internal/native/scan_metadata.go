package native

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
)

// The metadata watermark is independent of the transcript checkpoint. A
// client-only rename must never rewind a cursor or enqueue an existing turn.
type scanMetadata struct {
	pending, catalog        metadataSet
	marker, previous, stamp string
	backfill, retry         bool
	newSessions             map[string]bool
	excluded                map[string]bool
	alma                    []almaHeaders
}

type almaHeaders struct {
	file store.NativeFile
	rows metadataSet
}

// Never merge optional fields from different Alma checkpoints. A newer
// snapshot may have moved a thread or removed all of its display fields.
func (m *scanMetadata) queueAlma(f store.NativeFile, rows metadataSet) {
	// Retries for the same file run consecutively. Keep export order so
	// overlapping backups supplement fields in the original scan order.
	if last := len(m.alma) - 1; last >= 0 && m.alma[last].file.Key == f.Key {
		m.alma = m.alma[:last]
	}
	if len(rows) != 0 {
		// Retain only the checkpoint, not the snapshot or private thread IDs.
		checkpoint := store.NativeFile{Key: f.Key, RelativePath: f.RelativePath, Revision: f.Revision}
		m.alma = append(m.alma, almaHeaders{file: checkpoint, rows: rows})
	}
}

func (s *scanner) beginMetadata(host, root string) error {
	m := &s.metadata
	version := "history_metadata_v1_"
	switch config.SourceBase(host) {
	case "codex", "claude", "opencode", "kilo":
		// Inspect bounded headers once on upgrade. Do not move a transcript
		// checkpoint or route existing turns back to consolidation.
		version = "history_metadata_v2_"
	}
	m.marker = version + key(host, canonical(root))
	var err error
	m.previous, err = s.st.GetWatermark(m.marker)
	if err != nil {
		return err
	}
	m.stamp = metadataStamp(host, root)
	m.backfill = m.previous == "" || (config.SourceBase(host) == "antigravity" && m.previous != m.stamp)
	if host == "codex" && codexHome(root) && m.previous != m.stamp {
		before := s.report.Errors
		s.loadCodexCatalog(root)
		if s.report.Errors != before {
			// Retry the sidecar independently of the bounded log backfill.
			m.stamp = "retry-index"
		}
	}
	return nil
}

// Only inspect fixed client-owned paths inside an explicit home grant.
// Never include sidecars in the transcript stamp. A single changed index
// would otherwise cause a complete replay of every log.
func metadataStamp(host, root string) string {
	var paths []string
	switch {
	case host == "codex" && codexHome(root) && realPath(root):
		paths = []string{filepath.Join(root, codexDB), filepath.Join(root, codexIndex)}
	case config.SourceBase(host) == "antigravity":
		for _, dir := range directories(host, root) {
			if dir != root && realPath(filepath.Dir(dir)) {
				paths = append(paths, filepath.Join(filepath.Dir(dir), "conversation_summaries.db"))
			}
		}
	default:
		return "ready"
	}
	var stamps []string
	for _, p := range paths {
		if info, err := os.Lstat(p); err == nil && info.Mode().IsRegular() {
			stamps = append(stamps, p, stampedVersion(p, info))
		}
	}
	return key(stamps...)
}

func (s *scanner) needsMetadata(host, path string) bool {
	if !s.metadata.backfill {
		return false
	}
	if host == "codex" && len(s.metadata.catalog) > 0 {
		if match := rolloutVolumeName.FindStringSubmatch(filepath.Base(path)); match != nil {
			if row := s.metadata.catalog[match[1]]; row.ParentSession != "" && row.Model != "" && row.Tokens > 0 && row.GitBranch != "" {
				return false
			}
		}
	}
	return true
}

func (s *scanner) backfillMetadata(host, root, path string, f store.NativeFile) error {
	if !Granted(s.st.HomeDir(), s.cfg, host, root) {
		return errGrant
	}
	if !within(root, path) || !realPath(path) {
		s.metadata.retry = true
		s.report.Errors++
		return nil
	}
	ctx := s.metadata.pending.context(s.ctx)
	cursor := Cursor{State: f.State, Offset: f.Offset}
	var err error
	switch config.SourceBase(host) {
	case "codex", "claude", "claude-code", "gemini":
		err = backfillPrimaryMetadata(ctx, config.SourceBase(host), root, path, cursor)
	case "antigravity":
		err = s.ag.backfillMetadata(ctx, root, path, cursor)
	case "alma":
		rows := make(metadataSet)
		err = backfillAlmaMetadata(rows.context(s.ctx), root, path)
		if err == nil {
			// A live database may move while a metadata-only pass reads it.
			// Defer to the next transcript scan if the file changed.
			info, statErr := os.Lstat(path)
			if statErr != nil || s.fileStamp(host, root, path, info) != f.Stamp {
				s.metadata.retry = true
				return s.ctx.Err()
			}
			s.metadata.queueAlma(f, rows)
		}
	default:
		err = backfillExtensionMetadata(ctx, parserHost(host), root, path)
	}
	if err != nil {
		// Retry the display fields later. An optional lookup failure must
		// never invalidate a successfully imported transcript.
		s.metadata.retry = true
		s.report.Errors++
	}
	return s.ctx.Err()
}

// A client may flush its header before the first visible message. The
// metadata table deliberately rejects a header-only session. Recover the
// header once when the first turn finally becomes durable.
func firstPrimaryTurn(host string, start Cursor) bool {
	if start.Offset == 0 || (host != "codex" && host != "claude" && host != "claude-code") {
		return false
	}
	var previous struct {
		Session  string
		Sequence int64
	}
	return json.Unmarshal([]byte(start.State), &previous) == nil && previous.Session != "" && previous.Sequence == 0
}

func (r *fileRead) acceptMetadata(f store.NativeFile, start Cursor, batch metadataSet, added bool) error {
	if added {
		first := firstPrimaryTurn(config.SourceBase(r.host), start)
		if first && !r.needsMetadata(r.host, r.path) {
			if err := r.backfillMetadata(r.host, r.root, r.path, f); err != nil {
				return err
			}
		}
		if r.host == "codex" && r.metadata.catalog == nil && codexHome(r.root) && (start.Offset == 0 || first) {
			if r.metadata.newSessions == nil {
				r.metadata.newSessions = make(map[string]bool)
			}
			r.metadata.newSessions[r.firstSession] = true
		}
	}
	for _, row := range batch {
		r.metadata.pending.merge(row)
	}
	return nil
}

func (s *scanner) finishMetadata(host, root string, available bool) error {
	m := &s.metadata
	if len(m.newSessions) > 0 && m.catalog == nil {
		s.loadCodexCatalog(root)
		// A newly encountered transcript may refer to an existing index.
		// A notification must not rewrite unrelated historical sessions.
		for id := range m.newSessions {
			m.pending.merge(m.catalog[id])
		}
	} else {
		for _, row := range m.catalog {
			m.pending.merge(row)
		}
	}
	if host == "alma" {
		for _, headers := range m.alma {
			if err := s.flushMetadata(host, root, headers.rows, headers.file); err != nil {
				return err
			}
		}
	} else if err := s.flushMetadata(host, root, m.pending, store.NativeFile{}); err != nil {
		return err
	}
	if available && !m.retry && !(config.SourceBase(host) == "antigravity" && s.ag.err != nil) && m.marker != "" && m.stamp != m.previous {
		return s.st.SetWatermark(m.marker, m.stamp)
	}
	return s.ctx.Err()
}

func (s *scanner) flushMetadata(host, root string, pending metadataSet, file store.NativeFile) error {
	batch := make([]SessionMetadata, 0, 128)
	remaining := len(pending)
	for _, row := range pending {
		remaining--
		if !s.metadata.excluded[row.Session] {
			batch = append(batch, row)
		}
		if len(batch) == cap(batch) || remaining == 0 && len(batch) > 0 {
			var err error
			batch, err = s.st.FilterHistoryMetadata(s.ctx, host, root, batch, s.cfg)
			if err != nil {
				return err
			}
			if len(batch) == 0 {
				continue
			}
			if !Granted(s.st.HomeDir(), s.cfg, host, root) {
				return errGrant
			}
			if host == "alma" {
				err = s.st.SaveAlmaMetadata(s.ctx, root, file, batch)
			} else {
				err = s.st.SaveHistoryMetadata(s.ctx, host, root, batch)
			}
			if err != nil {
				return err
			}
			batch = batch[:0]
		}
	}
	return nil
}

// Metadata follows the existing parser and grant, never the consolidation
// queue. Decoders may also run outside the scanner without a metadata sink.
type SessionMetadata = store.SessionMetadata
type metadataContextKey struct{}
type metadataSet map[string]SessionMetadata

func (m metadataSet) context(ctx context.Context) context.Context {
	return context.WithValue(ctx, metadataContextKey{}, m)
}

func recordMetadata(ctx context.Context, row SessionMetadata) {
	if batch, _ := ctx.Value(metadataContextKey{}).(metadataSet); batch != nil {
		batch.merge(row)
	}
}

func (m metadataSet) merge(row SessionMetadata) {
	if row.Session == "" {
		return
	}
	prior := m[row.Session]
	if row.Title != "" {
		if title := cleanMetadataTitle(row.Title); title != "" {
			prior.Title = title
		}
	}
	if row.Model != "" && row.Model != "<synthetic>" {
		prior.Model = row.Model
	}
	if row.GitBranch != "" && row.GitBranch != "HEAD" {
		prior.GitBranch = row.GitBranch
	}
	if row.Source != "" {
		prior.Source = row.Source
	}
	if row.Relation == "ambiguous" {
		prior.ParentSession, prior.Relation = "", "ambiguous"
	} else if row.ParentSession != "" && row.ParentSession != row.Session && (row.Relation == "fork" || row.Relation == "subagent") {
		if prior.Relation != "" && (prior.ParentSession != row.ParentSession || prior.Relation != row.Relation) {
			prior.ParentSession, prior.Relation = "", "ambiguous"
		} else {
			prior.ParentSession, prior.Relation = row.ParentSession, row.Relation
		}
	}
	if row.Tokens > 0 {
		prior.Tokens = row.Tokens
	}
	if prior != (SessionMetadata{}) {
		prior.Session = row.Session
		m[row.Session] = prior
	}
}

// Reject generated envelopes, placeholders and permission prompts. Their
// contents must never replace the existing sanitized first-question fallback.
func cleanMetadataTitle(raw string) string {
	if len(raw) > 16384 {
		return ""
	}
	title := strings.TrimSpace(raw)
	lower := strings.ToLower(title)
	switch lower {
	case "", "untitled", "new chat", "new conversation", "new session", "new task", "新对话", "未命名", "新会话":
		return ""
	}
	if strings.HasPrefix(lower, "<") || strings.HasPrefix(lower, "{") || strings.Contains(lower, "<pro-memory-context") {
		return ""
	}
	portable := strings.ReplaceAll(lower, "\\", "/")
	if strings.Contains(portable, "/.codex/plugins/") || strings.Contains(portable, "/plugins/cache/") && strings.Contains(portable, "skill.md") {
		return ""
	}
	for _, prefix := range []string{
		"# agents.md", "# claude.md", "# context from my ide setup:", "# files mentioned by the user",
		"# files pasted by the user", "## referenced chatgpt conversation", "# instructions",
		"you are codex", "you are chatgpt", "you are claude", "you are a coding agent",
		"you are an ai", "you are a helpful assistant", "system prompt:", "system reminder:",
		"important: do not read", "caveat: the messages below", "the following is the codex agent history",
		"this session is being continued", "[request interrupted by user", "please generate a short title",
		"generate a concise title", "[system-reminder]", "pro-memory status:",
	} {
		if strings.HasPrefix(lower, prefix) {
			return ""
		}
	}
	return title
}
