package native

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/redact"
)

// Wake and MemoDock use conversation_summaries.workspace_uris. The desktop,
// IDE and CLI can share a conversation ID. Never use another application's
// index or infer a project from a search path, tool argument or active editor.
// One scan owns one snapshot. Keep only the title of an already captured conversation.
type antigravityIndex struct {
	root string
	rows map[antigravityID]antigravityProject
	err  error
}

type antigravityID struct{ app, id string }

type antigravityProject struct {
	cwd, title string
	subagent   bool
}

func antigravityScope(root, path string) (string, string) {
	app := strings.ToLower(filepath.Base(filepath.Clean(root)))
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return "", ""
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if app == ".gemini" && len(parts) == 6 {
		app, parts = strings.ToLower(parts[0]), parts[1:]
	}
	if !antigravityApp(app) || len(parts) != 5 || parts[0] != "brain" || parts[2] != ".system_generated" || parts[3] != "logs" || !matchExtra("antigravity", path) {
		return "", ""
	}
	return app, parts[1]
}

// Accept exactly one distinct local file URI. A single ill-formed member
// makes the entire association ambiguous. Do not stat the referenced folder.
func antigravityDirectory(raw string) string {
	var uris []string
	if json.Unmarshal([]byte(raw), &uris) != nil {
		return ""
	}
	var dir string
	for _, uri := range uris {
		u, err := url.Parse(uri)
		if err != nil || u.Scheme != "file" || u.Host != "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
			!strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") || strings.ContainsAny(u.Path, "\x00\r\n\\") {
			return ""
		}
		path := u.Path
		if len(path) >= 4 && path[2] == ':' && path[3] == '/' {
			path = path[1:]
		}
		path = filepath.Clean(filepath.FromSlash(path))
		if !filepath.IsAbs(path) || filepath.Dir(path) == path || dir != "" && canonical(path) != canonical(dir) {
			return ""
		}
		dir = path
	}
	return redact.Sanitize(dir)
}

func mergeAntigravityProject(rows map[antigravityID]antigravityProject, id antigravityID, p antigravityProject) {
	if old, found := rows[id]; found && (canonical(old.cwd) != canonical(p.cwd) || old.subagent != p.subagent) {
		p.cwd = ""
		p.subagent = p.subagent || old.subagent
	}
	if old, found := rows[id]; found && old.title != "" && old.title != p.title {
		// A conflicting title is not authoritative across mirrored indexes.
		if p.title == "" {
			p.title = old.title
		} else {
			p.title = ""
		}
	}
	rows[id] = p
}

// The CLI index can contain all three apps. A desktop or IDE index may
// provide its own entries. Conflicting associations stay unassigned.
func (a *antigravityIndex) load(ctx context.Context, root, app string) {
	*a = antigravityIndex{root: root, rows: make(map[antigravityID]antigravityProject)}
	combined := strings.EqualFold(filepath.Base(filepath.Clean(root)), ".gemini")
	apps := []string{app}
	if combined {
		apps = []string{"antigravity", "antigravity-ide", "antigravity-cli"}
	}
	for _, name := range apps {
		dir := root
		if combined {
			dir = filepath.Join(root, name)
		}
		found, err := readAntigravityIndex(ctx, dir, name, combined)
		if err != nil {
			a.err = errors.Join(a.err, err)
			continue
		}
		for id, p := range found {
			mergeAntigravityProject(a.rows, id, p)
		}
	}
}

func readAntigravityIndex(ctx context.Context, dir, app string, combined bool) (map[antigravityID]antigravityProject, error) {
	return readAntigravityIndexFor(ctx, dir, app, combined, "")
}

func readAntigravityIndexFor(ctx context.Context, dir, app string, combined bool, onlyID string) (map[antigravityID]antigravityProject, error) {
	if info, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil || !info.IsDir() || !realPath(dir) {
		return nil, errExtraFormat
	}
	path := filepath.Join(dir, "conversation_summaries.db")
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	found := make(map[antigravityID]antigravityProject)
	err := withNativeDB(ctx, path, func(tx *sql.Tx) error {
		fields, err := dbColumns(ctx, tx, "conversation_summaries")
		if err != nil {
			return err
		}
		if !fields.has("conversation_id workspace_uris") || combined && !fields["app_data_dir"] {
			return errExtraFormat
		}
		title := fields.column("s", "title", "NULL")
		parent := fields.column("s", "parent_conversation_id", "NULL")
		depth := fields.column("s", "nesting_depth", "0")
		// Older per-app indexes did not record app_data_dir. They can only
		// be used under a single explicit app grant, never a combined one.
		appField, where, args := "?", "", []any{app}
		if fields["app_data_dir"] {
			appField = "s.app_data_dir"
			where = " WHERE s.app_data_dir COLLATE BINARY = ?"
			if combined && app == "antigravity-cli" {
				where = " WHERE s.app_data_dir COLLATE BINARY IN (?,?,?)"
				args = []any{"antigravity", "antigravity-ide", "antigravity-cli"}
			}
		}
		if onlyID != "" {
			if where == "" {
				where = " WHERE "
			} else {
				where += " AND "
			}
			where += "s.conversation_id COLLATE BINARY=?"
			args = append(args, onlyID)
			title = "NULL"
		}
		query := `SELECT ` + appField + `, substr(s.conversation_id,1,512),
			CASE WHEN length(s.workspace_uris)<=16384 THEN s.workspace_uris END,
			coalesce(` + parent + `,'')!='' OR coalesce(` + depth + `,0)>0, substr(` + title + `,1,1024)
			FROM conversation_summaries s` + where + " LIMIT 50001"
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		budget := 16 << 20
		titleBudget := 8 << 20
		for n := 0; rows.Next(); n++ {
			var id, raw, title sql.NullString
			var name string
			var child bool
			if err := rows.Scan(&name, &id, &raw, &child, &title); err != nil {
				return err
			}
			budget -= len(id.String) + len(raw.String)
			if n >= 50000 || budget < 0 {
				return errors.New("Antigravity workspace index exceeds limit")
			}
			if id.String == "" || len(id.String) >= 512 {
				continue
			}
			titleBudget -= len(title.String)
			if titleBudget < 0 {
				title.String = ""
			}
			mergeAntigravityProject(found, antigravityID{name, id.String}, antigravityProject{cwd: antigravityDirectory(raw.String), subagent: child, title: redact.Sanitize(title.String)})
		}
		return rows.Err()
	})
	return found, err
}

func (a *antigravityIndex) project(ctx context.Context, root, path string) (antigravityProject, bool) {
	app, id := antigravityScope(root, path)
	if app == "" {
		return antigravityProject{}, false
	}
	if a.root != root {
		a.load(ctx, root, app)
	}
	p, found := a.rows[antigravityID{app, id}]
	return p, found
}

// Scope the checkpoint to this specific conversation so unrelated index
// activity never forces a full transcript replay.
func (a *antigravityIndex) stamp(ctx context.Context, root, path string) string {
	p, found := a.project(ctx, root, path)
	if !found {
		return ""
	}
	return key(p.cwd, strconv.FormatBool(p.subagent))
}

func (a *antigravityIndex) parse(ctx context.Context, host, path, root string, start Cursor, size int64, emit func(Record) error) (Cursor, error) {
	combined := strings.EqualFold(filepath.Base(filepath.Clean(root)), ".gemini")
	var group struct{ AGSession string }
	var id string
	if combined {
		_, id = antigravityScope(root, path)
		if id == "" {
			return start, errExtraFormat
		}
		if start.Offset > 0 && json.Unmarshal([]byte(start.State), &group) != nil {
			return start, errExtraFormat
		}
	}
	project, found := a.project(ctx, root, path)
	recorded := ""
	parseCtx := ctx
	var metadata metadataSet
	if combined && extensionMetadataEnabled(ctx) {
		metadata = metadataSet{}
		parseCtx = metadata.context(ctx)
	}
	next, err := parseExtra(parseCtx, host, path, root, start, size, func(r Record) error {
		if combined {
			// Keep the first visible event as a stable conversation discriminator.
			// A copied log can arrive before the other app or its workspace index.
			// Neither the app nor a late project assignment changes its identity.
			if group.AGSession == "" {
				group.AGSession = redact.Sanitize(id) + "#" + key(r.Role, r.ID, strconv.FormatInt(r.Timestamp, 10), r.Text)[:24]
			}
			r.Session = group.AGSession
		}
		if found {
			if recorded != r.Session && project.title != "" {
				recorded = r.Session
				recordMetadata(ctx, SessionMetadata{Session: r.Session, Title: project.title})
			}
			r.Subagent = r.Subagent || project.subagent
			if r.CWD != "" && canonical(r.CWD) != canonical(project.cwd) {
				r.CWD = ""
			} else {
				r.CWD = project.cwd
			}
		}
		return emit(r)
	})
	if err != nil || group.AGSession == "" {
		return next, err
	}
	if model := metadata[id].Model; model != "" {
		recordMetadata(ctx, SessionMetadata{Session: group.AGSession, Model: model})
	}
	// Preserve the shared JSONL parser's checkpoint, including its replay tail.
	var state map[string]json.RawMessage
	if json.Unmarshal([]byte(next.State), &state) != nil || state == nil {
		return start, errExtraFormat
	}
	state["AGSession"], err = json.Marshal(group.AGSession)
	if err != nil {
		return start, err
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return start, err
	}
	next.State = string(raw)
	return next, nil
}

// Antigravity's normal log replaces some long fields with a truncation
// marker, which can even be longer than the actual message. Resolve only
// explicitly truncated turns against a matching step in the sibling log.
type antigravityMirror struct {
	file   *os.File
	reader *bufio.Reader
	line   int64
	absent bool
}

func (m *antigravityMirror) close() {
	if m.file != nil {
		m.file.Close()
	}
}
func (m *antigravityMirror) restore(ctx context.Context, root, path string, ordinal int64, row map[string]any) error {
	kind := transcriptString(row, "type")
	if m.absent || (kind != "USER_INPUT" && kind != "PLANNER_RESPONSE") || row["step_index"] == nil || !strings.Contains(transcriptString(row, "content"), "<truncated ") {
		return nil
	}
	if m.reader == nil {
		full := filepath.Join(filepath.Dir(path), "transcript_full.jsonl")
		rel, err := filepath.Rel(root, full)
		if err != nil || !filepath.IsLocal(rel) {
			return nil
		}
		info, err := os.Lstat(full)
		if errors.Is(err, os.ErrNotExist) {
			m.absent = true
			return nil
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errExtraFormat
		}
		m.file, err = os.OpenInRoot(root, rel)
		if err != nil {
			return err
		}
		m.reader = bufio.NewReaderSize(io.LimitReader(m.file, info.Size()), 64<<10)
	}
	for m.line < ordinal {
		if err := ctx.Err(); err != nil {
			return err
		}
		raw, err := transcriptLine(m.reader)
		if err == io.EOF {
			m.absent = true
			return nil
		}
		if err != nil {
			return err
		}
		if len(bytes.TrimSpace(raw)) == 0 {
			continue
		}
		m.line++
		if m.line != ordinal {
			continue
		}
		var peer map[string]any
		if json.Unmarshal(raw, &peer) != nil {
			return errExtraFormat
		}
		switch row["step_index"].(type) {
		case float64, string:
		default:
			return errExtraFormat
		}
		if peer["step_index"] == row["step_index"] && transcriptString(peer, "type") == kind && transcriptString(peer, "source") == transcriptString(row, "source") && transcriptStamp(peer["created_at"]) == transcriptStamp(row["created_at"]) {
			if body := transcriptString(peer, "content"); body != "" {
				row["content"] = body
			}
		}
	}
	return nil
}

// Only a grant to an app or to .gemini includes its workspace index.
// A grant to brain does not cover any adjacent database.
func antigravityIndexChange(root, path string) bool {
	rel, err := filepath.Rel(root, filepath.Clean(path))
	if err != nil || !filepath.IsLocal(rel) {
		return false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	app := filepath.Base(filepath.Clean(root))
	if strings.EqualFold(app, ".gemini") && len(parts) == 2 {
		app, parts = parts[0], parts[1:]
	}
	if !antigravityApp(app) || len(parts) != 1 {
		return false
	}
	name := strings.ToLower(parts[0])
	return name == "conversation_summaries.db" || name == "conversation_summaries.db-wal"
}

func antigravityApp(app string) bool {
	switch strings.ToLower(app) {
	case "antigravity", "antigravity-cli", "antigravity-ide":
		return true
	}
	return false
}
