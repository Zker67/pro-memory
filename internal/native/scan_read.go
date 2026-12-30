package native

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/store"
)

func sqliteFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".vscdb", ".db", ".sqlite", ".sqlite3":
		return true
	}
	return false
}

func (s *scanner) fileStamp(host, root, path string, info fs.FileInfo) string {
	tag := stamp(parserHost(host), root, path, info)
	if host == "kiro" {
		if src, ok := kiroV3Location(path); ok && src.owner != "" {
			dependency := kiroChildStamp(s.ctx, root, src)
			if dependency != "|kiro-orphan" {
				base, clock, _ := splitStamp(tag)
				tag = base
				if clock != "" {
					tag += "|ct=" + clock
				}
			}
			return tag + dependency
		}
	}
	switch {
	case (host == "opencode" || host == "kilo") && sqliteFile(path):
		return tag + "|part-v3"
	case host == "factory":
		return tag + "|droid-v3"
	case host == "alma", host == "finch":
		return tag + "|branch-v2"
	}
	if host == "zcode" {
		return tag + "|" + zcodeTaskStamp(root, path)
	}
	if host == "craft" {
		return tag + "|craft-v2"
	}
	if host == "cursor" && !sqliteFile(path) {
		return tag + "|cursor-turn-v1:" + key(cursorProjectFor(s.cursorProjects, path))
	}
	if parserHost(host) == "antigravity" {
		if metadata := s.ag.stamp(s.ctx, root, path); metadata != "" {
			return tag + "|" + metadata
		}
	}
	return tag
}

// A workspace marker may arrive after the transcript, with no change to
// the transcript itself. Keep the metadata suffix separate so a Cursor
// database update can still reuse unchanged conversation summaries.
func stamp(host, root, path string, info fs.FileInfo) string {
	tag := stampedVersion(path, info)
	if host == "deepseek_harness" {
		// A migrated log can become authoritative again when its successor
		// disappears. The old file's own size and mtime will not change.
		active, err := currentHarnessLog(path)
		if err != nil {
			return tag + "|unknown"
		}
		return tag + "|active=" + strconv.FormatBool(active)
	}
	paths := extraMetadataPaths(host, root, path)
	if matchKiroV3(host, path) {
		paths = append(paths, kiroV3MetadataPaths(root, path)...)
	}
	paths = append(paths, cliMetadataPaths(host, root, path)...)
	paths = append(paths, agentMetadataPaths(host, root, path)...)
	if host == "opencode" && matchExportSource(host, path) {
		paths = append(paths, openCodeMetadataPaths(root, path)...)
	}
	if host == "doubao" {
		paths = append(paths, filepath.Join(filepath.Dir(path), "assignment.md"))
	}
	if len(paths) > 0 {
		h := sha256.New()
		for _, p := range paths {
			if marker, err := os.Lstat(p); err == nil && marker.Mode().IsRegular() {
				fmt.Fprintf(h, "%s:%d:%d\x00", p, marker.Size(), marker.ModTime().UnixNano())
			}
		}
		tag += "|" + hex.EncodeToString(h.Sum(nil))
	}
	return tag
}

// Verify both the header and the last committed record boundary before
// resuming. Size alone cannot distinguish rotation from an append.
func anchor(path string, end int64) (string, error) {
	if end == 0 {
		return "", nil
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	n := min(end, int64(4096))
	if _, err := io.CopyN(h, io.NewSectionReader(f, 0, n), n); err != nil {
		return "", err
	}
	if end > n {
		if _, err := io.CopyN(h, io.NewSectionReader(f, end-n, n), n); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// fileRead fixes the file identity, parser strategy and upper bound for a
// single pass. A concurrent append is picked up by the next bounded pass.
type fileRead struct {
	*scanner
	ctx                   context.Context
	host, root, path, tag string
	firstSession          string
	excludedUIDs          []string
	trackExcluded         bool
	info                  fs.FileInfo
	lines                 bool
	replay                bool
}

func (s *scanner) read(host, root, path, k string, forced bool) (bool, error) {
	fast := !forced && !s.upgrade.probe && !s.upgrade.files[k] && parserHost(host) != "cursor" && !s.needsMetadata(host, path)
	if fast && s.stamps[k] != "" && (host == "codex" || parserHost(host) == "claude") {
		if tag := quickLogStamp(path); tag != "" && s.sameStamp(host, root, s.stamps[k], tag) {
			s.report.Skipped++
			return false, nil
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, errors.New("not a regular transcript")
	}
	// Validate watcher paths and linked-file adapters before probing sibling
	// metadata. For other sweeps WalkDir has just skipped symlink entries.
	checked := forced || host == "deepseek_harness" || host == "opencode"
	if checked && !realPath(path) {
		return false, errors.New("native source contains a link")
	}
	if host == "cursor" && !sqliteFile(path) && s.cursorProjects == nil {
		s.cursorProjects, err = cursorRegisteredProjects(s.st)
		if err != nil {
			return false, err
		}
	}
	if parserHost(host) == "antigravity" && s.ag.root == "" {
		if app, _ := antigravityScope(root, path); app != "" && !Granted(s.st.HomeDir(), s.cfg, host, root) {
			return false, errGrant
		}
	}
	tag := s.fileStamp(host, root, path, info)
	if fast && s.sameStamp(host, root, s.stamps[k], tag) {
		s.report.Skipped++
		return false, nil
	}
	f, err := s.st.NativeProgress(s.ctx, k)
	if err != nil {
		return false, err
	}
	f.RelativePath, err = filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(f.RelativePath) {
		return false, errGrant
	}
	replay := s.upgrade.files[k]
	if s.upgrade.probe && f.Revision > 0 {
		if !Granted(s.st.HomeDir(), s.cfg, host, root) {
			return false, errGrant
		}
		replay, err = needsPrimaryReplay(s.ctx, parserHost(host), root, path, f.Offset)
		if err != nil {
			return false, err
		}
	}
	if !replay && !forced && !f.Failed && s.sameStamp(host, root, f.Stamp, tag) && !cursorRecheckDue(parserHost(host), path, f.State, s.now) {
		s.report.Skipped++
		if s.needsMetadata(host, path) {
			return false, s.backfillMetadata(host, root, path, f)
		}
		return false, nil
	}
	if !Granted(s.st.HomeDir(), s.cfg, host, root) {
		return false, errGrant
	}
	if !checked && !realPath(path) {
		return false, errors.New("native source contains a link")
	}
	lines := host != "gemini" && strings.HasSuffix(strings.ToLower(path), ".jsonl")
	if matchExtension(parserHost(host), path) {
		lines = extensionLines(parserHost(host), path)
	}
	batch := make(metadataSet)
	r := fileRead{scanner: s, ctx: batch.context(s.ctx), host: host, root: root, path: path, tag: tag, info: info, lines: lines, replay: replay}
	start, skipped, err := r.resume(f)
	if err == nil && s.needsMetadata(host, path) && f.Revision > 0 && (start.Offset > 0 || start.State != "") {
		if err := s.backfillMetadata(host, root, path, f); err != nil {
			return false, err
		}
	}
	if skipped {
		s.report.Skipped++
	}
	if err != nil || skipped {
		return false, err
	}
	s.report.Changed++
	added := s.report.Added
	committed := f
	more, err := r.collect(&committed, start)
	if err == nil {
		if host == "alma" {
			s.metadata.queueAlma(committed, batch)
		} else {
			err = r.acceptMetadata(f, start, batch, s.report.Added > added)
		}
	}
	return more, err
}

// Database summaries may be reused only while the accompanying workspace
// metadata is unchanged. Resuming a JSONL log also verifies its byte boundary.
func (r *fileRead) resume(f store.NativeFile) (Cursor, bool, error) {
	if r.replay {
		return Cursor{}, false, nil
	}
	if r.host == "zcode" {
		return Cursor{State: f.State}, false, nil
	}
	var start Cursor
	prior, _, oldMeta := splitStamp(f.Stamp)
	_, _, newMeta := splitStamp(r.tag)
	if oldMeta != newMeta {
		return start, false, nil
	}
	if sqliteFile(r.path) {
		start.State = f.State
	}
	if !r.lines || f.Offset <= 0 || r.info.Size() < f.Offset {
		return start, false, nil
	}
	// A same-length edit can leave both the header and the last committed
	// boundary unchanged. A shorter replacement can even keep a matching
	// boundary when the old file ended in a partial record.
	if f.Stamp != r.tag {
		n, _, _ := strings.Cut(prior, ":")
		if size, err := strconv.ParseInt(n, 10, 64); err == nil && r.info.Size() <= size {
			return start, false, nil
		}
	}
	digest, err := anchor(r.path, f.Offset)
	if err != nil || digest != f.Anchor {
		return start, false, err
	}
	if r.host == "factory" && r.info.Size() > f.Offset {
		again, err := droidRestart(r.ctx, r.path, r.root, f.State, f.Offset, r.info.Size())
		if err != nil || again {
			return Cursor{}, false, err
		}
	}
	unchanged := !f.Failed && f.Stamp == r.tag && f.Offset == r.info.Size()
	return Cursor{Offset: f.Offset, State: f.State}, unchanged, nil
}

func (r *fileRead) collect(f *store.NativeFile, start Cursor) (bool, error) {
	if r.host == "alma" && strings.EqualFold(f.RelativePath, almaDB) {
		f.AlmaRoot = r.root
		r.ctx = context.WithValue(r.ctx, almaThreadIDsKey{}, &f.AlmaSessions)
	}
	dbDelta := f.Revision > 0 && (r.host == "opencode" || r.host == "kilo") && matchDBSource(r.host, r.path)
	var retained []dbTurnIdentity
	if dbDelta {
		r.ctx = context.WithValue(r.ctx, retainedDBTurnsKey{}, &retained)
	}
	// A versioned replay spans many JSONL sections. Only reconcile the
	// union at the last successfully parsed boundary. A crash leaves the
	// source upgrade marker unset and all prior claims intact.
	reconcile := r.authoritativeSnapshot() || r.replay || r.host == "factory" && start.Offset == 0 && f.Revision > 0
	r.trackExcluded = reconcile || dbDelta
	var visible []string
	if reconcile {
		visible = make([]string, 0)
	}
	for {
		next, batch, complete, err := r.section(start)
		if err != nil {
			return false, err
		}
		if err := r.verify(); err != nil {
			return false, err
		}
		previous := *f
		f.Offset, f.State, f.Stamp = next.Offset, next.State, r.tag
		if !complete {
			f.Stamp = "partial"
		}
		// A database edit can hide a single message, a whole session or
		// even the last visible turn. A matching digest needs no SQL work.
		if dbDelta && complete && (start.State == "" || start.State != next.State) {
			visible = make([]string, 0, len(retained)+len(batch))
			root := canonical(r.root)
			for _, t := range retained {
				visible = append(visible, nativeMessageUID(r.host, root, Record{Session: t.session, Branch: t.branch, ID: t.id, Role: t.role}))
			}
			reconcile = true
		}
		if reconcile {
			// Excluding a folder must not withdraw previously captured turns.
			// The snapshot uses these identities only to check existing rows.
			visible = append(visible, r.excludedUIDs...)
			for i := range batch {
				visible = append(visible, batch[i].UID)
			}
			if complete {
				f.SnapshotUIDs = visible
			}
		}
		if complete && r.host == "kiro" {
			f.KiroSession, f.KiroRoot = strings.TrimSuffix(filepath.Base(r.path), filepath.Ext(r.path)), r.root
			if src, ok := kiroV3Location(r.path); ok {
				f.KiroSession = src.session
				if src.owner != "" {
					f.KiroSession = ""
				}
			}
		}
		f.Anchor, err = anchor(r.path, next.Offset)
		if err != nil {
			return false, err
		}
		if err := r.commit(previous, f, batch); err != nil {
			return false, err
		}
		if complete {
			// Check again after committing. A large transaction sequence can
			// outlive another append, replacement, or WAL checkpoint.
			after, err := os.Lstat(r.path)
			if err != nil {
				return false, err
			}
			return !os.SameFile(r.info, after) || r.tag != r.fileStamp(r.host, r.root, r.path, after), nil
		}
		start = next
	}
}

// Only an adapter emitting the entire visible branch may withdraw earlier
// pending turns. Resumable logs and cached database blocks omit older rows.
func (r *fileRead) authoritativeSnapshot() bool {
	if r.lines {
		return false
	}
	switch r.host {
	case "kiro":
		return matchKiroV3(r.host, r.path)
	case "alma", "finch", "gemini", "hermes", "qoder", "kimi", "openclaw", "kilocode", "craft", "zcode":
		return true
	case "qwen_work", "qwen_legacy":
		return qwenProject(r.path)
	}
	return false
}

func (r *fileRead) verify() error {
	after, err := os.Lstat(r.path)
	if err != nil {
		return err
	}
	if !os.SameFile(r.info, after) || after.Size() < r.info.Size() {
		return errChanged
	}
	if r.lines {
		if after.Size() == r.info.Size() && (!after.ModTime().Equal(r.info.ModTime()) || r.tag != r.fileStamp(r.host, r.root, r.path, after)) {
			return errChanged
		}
		return nil
	}
	tag := r.fileStamp(r.host, r.root, r.path, after)
	if sqliteFile(r.path) {
		// A read transaction is a consistent snapshot even while the client
		// appends WAL frames. Keep its original stamp, then catch up after
		// commit. Workspace metadata is outside that transaction.
		_, _, oldMeta := splitStamp(r.tag)
		_, _, newMeta := splitStamp(tag)
		if oldMeta != newMeta {
			return errChanged
		}
		return nil
	}
	if r.tag != tag {
		return errChanged
	}
	return nil
}

// Slice append-only logs at complete JSONL boundaries. Only grow this
// section when a single line exceeds the normal window. SQLite, compressed
// archives and other snapshots use the adapter's own consistent boundary.
func (r *fileRead) section(start Cursor) (Cursor, []store.NativeMessage, bool, error) {
	end := r.info.Size()
	if r.lines {
		end = min(end, start.Offset+(1<<20))
	}
	var batch []store.NativeMessage
	emit := func(rec Record) error {
		if rec.Session == "" || rec.ID == "" {
			return errors.New("incomplete message identity")
		}
		if rec.Role == "user" || rec.Role == "assistant" {
			if r.host == "cursor" && rec.CWD == "" && !sqliteFile(r.path) {
				rec.CWD = cursorProjectFor(r.cursorProjects, r.path)
			}
			switch r.cfg.FolderMode(rec.CWD) {
			case "off":
				if r.trackExcluded {
					r.excludedUIDs = append(r.excludedUIDs, nativeMessageUID(r.host, canonical(r.root), rec))
				}
				if r.metadata.excluded == nil {
					r.metadata.excluded = make(map[string]bool)
				}
				r.metadata.excluded[rec.Session] = true
				return r.ctx.Err()
			case "history":
				rec.HistoryOnly = true
			}
			if r.firstSession == "" {
				r.firstSession = rec.Session
			}
			m := r.message(r.host, r.root, rec)
			if m.Body != "" {
				batch = append(batch, m)
			}
		}
		return r.ctx.Err()
	}
	for {
		batch = batch[:0]
		r.excludedUIDs = r.excludedUIDs[:0]
		next, err := r.parse(start, end, emit)
		complete := end >= r.info.Size()
		if err != nil || complete || next.Offset > start.Offset {
			return next, batch, complete, err
		}
		end = min(r.info.Size(), start.Offset+2*(end-start.Offset))
	}
}

func (r *fileRead) parse(start Cursor, end int64, emit func(Record) error) (Cursor, error) {
	switch {
	case matchPrimary(parserHost(r.host), r.path):
		return parsePrimaryWithVolumes(r.ctx, parserHost(r.host), r.path, start, end, emit, r.volumes)
	case parserHost(r.host) == "antigravity":
		return r.ag.parse(r.ctx, parserHost(r.host), r.path, r.root, start, end, emit)
	case r.host == "factory":
		return parseDroid(r.ctx, r.path, r.root, start, end, r.info.Size(), emit)
	case matchExtra(parserHost(r.host), r.path):
		return parseExtra(r.ctx, parserHost(r.host), r.path, r.root, start, end, emit)
	default:
		return parseExtension(r.ctx, parserHost(r.host), r.path, r.root, start, end, emit)
	}
}

// Keep the previous checkpoint until every row in this section is durable.
// A crash or a competing reader can replay a section, never skip its tail.
func (r *fileRead) commit(previous store.NativeFile, f *store.NativeFile, batch []store.NativeMessage) error {
	for {
		if err := r.waitForWriter(); err != nil {
			return err
		}
		if !Granted(r.st.HomeDir(), r.cfg, r.host, r.root) {
			return errGrant
		}
		// Keep transactions short even for large SQLite/compressed snapshots.
		n := 0
		for size := 0; n < len(batch) && n < 64 && size < 512<<10; n++ {
			size += len(batch[n].Body)
		}
		progress := *f
		if len(batch) > n {
			progress = previous
			progress.Stamp = "partial"
			progress.Revision = f.Revision
		}
		started := time.Now()
		added, latest, err := r.st.CommitNative(r.ctx, progress, batch[:n])
		if err != nil {
			return err
		}
		r.report.Added += added
		r.latest = max(r.latest, latest)
		f.Revision++
		batch = batch[n:]
		// Leave a real gap outside the transaction for foreground prompts.
		spent := time.Since(started)
		if len(batch) > 0 || spent >= 12*time.Millisecond {
			r.resumeAfter = time.Now().Add(min(250*time.Millisecond, max(8*time.Millisecond, spent)))
		}
		if len(batch) == 0 {
			return nil
		}
	}
}
