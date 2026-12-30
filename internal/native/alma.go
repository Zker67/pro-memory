package native

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/redact"
)

const almaDB = "chat_threads.db"

func matchAlma(host, path string) bool {
	if host != "alma" {
		return false
	}
	name := strings.ToLower(filepath.Base(path))
	if name == almaDB {
		return true
	}
	if strings.HasPrefix(name, ".") || (filepath.Ext(name) != ".json" && filepath.Ext(name) != ".zip") {
		return false
	}
	if name == "data.zip" || name == "backup.zip" {
		return true
	}
	base := strings.ReplaceAll(strings.TrimSuffix(name, filepath.Ext(name)), "_", "-")
	if base == "alma" {
		return true
	}
	for _, prefix := range []string{"thread", "threads", "alma-thread", "alma-threads", "alma-export", "alma-backup", "alma-data"} {
		if base == prefix || strings.HasPrefix(base, prefix+"-") {
			return true
		}
	}
	return false
}

// Alma's profile also contains credentials and internal state. Only consider
// the main database and explicit exports. Do not follow links to attachments.
func parseAlma(ctx context.Context, host, path, root string, start Cursor, size int64, emit func(Record) error) (Cursor, error) {
	if err := ctx.Err(); err != nil {
		return start, err
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) || !realPath(path) {
		return start, errGrant
	}
	if !matchAlma(host, path) || size < 0 || start.Offset != 0 {
		return start, errExtraFormat
	}
	dir := filepath.Dir(rel)
	if strings.EqualFold(filepath.Base(path), almaDB) {
		if dir != "." {
			return start, errGrant
		}
		err = withNativeDB(ctx, path, func(tx *sql.Tx) error {
			return almaDatabase(ctx, tx, root, emit)
		})
	} else {
		if dir != "." && !strings.EqualFold(dir, "exports") {
			return start, errGrant
		}
		err = almaExport(ctx, root, path, size, emit)
	}
	if err != nil {
		return start, err
	}
	return Cursor{}, nil
}

func backfillAlmaMetadata(ctx context.Context, root, path string) error {
	if !within(root, path) || !realPath(path) {
		return errGrant
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	_, err = parseAlma(ctx, "alma", path, root, Cursor{}, info.Size(), func(Record) error { return nil })
	return err
}

type almaThread struct {
	id, cwd, parent string
	header          SessionMetadata
	background      bool
	active          map[string]int
	turns           []almaTurn
}

type almaTurn struct {
	record    Record
	position  int
	inherited bool
	tokens    int64
}

// The database uses <thread>--<message>, while a single-thread export
// may carry just the message part. Keep the same identity across both.
func (t *almaThread) messageID(id string) string {
	return strings.TrimPrefix(id, t.id+"--")
}

func almaID(id string) bool {
	return strings.TrimSpace(id) != "" && len(id) <= 4096 && !strings.ContainsAny(id, "\x00\r\n") && redact.Sanitize(id) == id
}

func newAlmaThread(id, title, model, parent string, meta map[string]any) (*almaThread, error) {
	if !almaID(id) {
		return nil, errExtraFormat
	}
	branch := transcriptString(meta, "branchOf")
	if branch != "" {
		parent = branch
	}
	if !almaID(parent) || parent == id {
		parent = ""
	}
	if _, name, ok := strings.Cut(model, ":"); ok {
		model = name
	}
	_, run := meta["personalRun"].(map[string]any)
	if len(model) > 4096 || strings.ContainsAny(model, "\x00\r\n") {
		model = ""
	}
	t := &almaThread{
		id: id, parent: parent,
		background: run || strings.HasPrefix(title, "⏰ Cron:"),
		header: SessionMetadata{
			Session: id,
			Title:   cleanMetadataTitle(redact.Sanitize(title)),
			Model:   redact.Sanitize(strings.TrimSpace(model)),
		},
	}
	if parent != "" {
		switch {
		case branch != "":
			t.header.ParentSession, t.header.Relation = parent, "fork"
		case t.background:
			t.header.ParentSession, t.header.Relation = parent, "subagent"
		}
	}
	// An explicit path is authoritative. A stale or partially written one
	// must never expose replies from a different branch.
	if raw := meta["activePath"]; raw != nil {
		ids, ok := raw.([]any)
		if !ok {
			return nil, errExtraFormat
		}
		if len(ids) > 0 {
			t.active = make(map[string]int, len(ids))
			for i, entry := range ids {
				rawID, _ := entry.(string)
				mid := t.messageID(rawID)
				if !almaID(mid) {
					return nil, errExtraFormat
				}
				t.active[mid] = i
			}
		}
	}
	return t, nil
}

func almaStamp(v any) int64 {
	if n := dbStamp(v); n > 0 {
		return n
	}
	if s, ok := v.(string); ok {
		if at, err := time.Parse("2006-01-02 15:04:05", s); err == nil {
			return at.Unix()
		}
	}
	return 0
}

func almaHidden(row map[string]any) bool {
	if exportHidden(row) {
		return true
	}
	for _, key := range []string{"isIncognito", "is_incognito", "incognito", "isDeleted", "is_deleted", "deleted", "deletedAt", "deleted_at", "parentToolCallId", "parent_tool_call_id", "_parentToolCallId"} {
		switch row[key] {
		case nil, false, float64(0), "", "0", "false":
		default:
			return true
		}
	}
	return false
}

// A reasoning/tool-only parts list can have a populated fallback content
// field. Use content only if there were no parts at all.
func almaBody(msg map[string]any) (string, bool) {
	raw := msg["parts"]
	if list, ok := raw.([]any); raw == nil || ok && len(list) == 0 {
		raw = msg["content"]
		if text, ok := raw.(string); ok {
			return transcriptText(text), false
		}
	}
	parts, _ := raw.([]any)
	var lines, attachments []string
	for _, entry := range parts {
		part, _ := entry.(map[string]any)
		if almaHidden(part) || part["model_only"] == true {
			continue
		}
		switch part["type"] {
		case "text":
			lines = append(lines, transcriptString(part, "text"))
		case "image", "file":
			// Never dereference a URL, read file data, or expose a name.
			// Keep markers separate until the prompt has been sanitized.
			marker := "[file]"
			if part["type"] == "image" || part["image_url"] != nil || part["imageUrl"] != nil ||
				strings.HasPrefix(strings.ToLower(extraFirst(part, "mediaType", "mimeType", "media_type", "mime_type")), "image/") {
				marker = "[image]"
			}
			attachments = append(attachments, marker)
		}
	}
	body := transcriptText(strings.Join(lines, "\n"))
	// Keep mixed messages byte-identical to the text from an ACP mirror.
	// Attachment-only messages get a local history marker, never a prompt.
	if body != "" || len(attachments) == 0 {
		return body, false
	}
	return strings.Join(attachments, "\n"), true
}

func (t *almaThread) add(id string, stamp, tokens int64, msg, meta map[string]any) error {
	inner, _ := msg["metadata"].(map[string]any)
	if almaHidden(msg) || almaHidden(meta) || almaHidden(inner) {
		return nil
	}
	if tid, ok := msg["threadId"]; ok && tid != t.id {
		return nil
	}
	role := transcriptString(msg, "role")
	if role != "user" && role != "assistant" {
		return nil
	}
	id = t.messageID(id)
	if !almaID(id) {
		return errExtraFormat
	}
	pos, onPath := t.active[id]
	if len(t.active) > 0 && !onPath {
		return nil
	}
	body, attachmentsOnly := almaBody(msg)
	rec := Record{Session: t.id, ID: id, Role: role, Timestamp: stamp, Text: body, CWD: t.cwd, Subagent: t.background, HistoryOnly: attachmentsOnly}
	if rec.Text == "" {
		return nil
	}
	t.turns = append(t.turns, almaTurn{record: rec, position: pos, inherited: meta["slotId"] != nil || inner["slotId"] != nil, tokens: tokens})
	return nil
}

// Distinguish a missing parent (a fork may now be the only copy) from
// a present but unavailable parent (neither a copy nor a navigation hint).
type almaParent struct{ present, visible bool }

func (t *almaThread) deliver(ctx context.Context, parent almaParent, emit func(Record) error) error {
	if len(t.active) > 0 {
		slices.SortStableFunc(t.turns, func(a, b almaTurn) int { return a.position - b.position })
	}
	seen := make(map[string]bool, len(t.turns))
	copying := t.parent != ""
	visible := false
	for _, turn := range t.turns {
		if err := ctx.Err(); err != nil {
			return err
		}
		rec := turn.record
		if seen[rec.ID] {
			continue
		}
		seen[rec.ID] = true
		copying = copying && turn.inherited
		if copying {
			if t.header.Relation == "" {
				t.header.ParentSession, t.header.Relation = t.parent, "fork"
			}
			if parent.present {
				continue
			}
			// A surviving fork may be the only readable copy. Retain it for
			// browsing without treating old prompts as new branch evidence.
			rec.OwnerSession = t.parent
		}
		if err := emit(rec); err != nil {
			return err
		}
		visible = true
		if !copying && turn.tokens > 0 {
			t.header.Tokens += turn.tokens
		}
	}
	if visible {
		if parent.present && !parent.visible {
			t.header.ParentSession, t.header.Relation = "", ""
		}
		recordMetadata(ctx, t.header)
	}
	return nil
}

// Native tables store metadata as JSON text. Some backup versions have
// already decoded the same fields into objects.
func almaMeta(raw any) (map[string]any, error) {
	var m map[string]any
	switch data := raw.(type) {
	case nil:
		return nil, nil
	case map[string]any:
		return data, nil
	case string:
		if data == "" || json.Unmarshal([]byte(data), &m) == nil {
			return m, nil
		}
	case []byte:
		if json.Unmarshal(data, &m) == nil {
			return m, nil
		}
	}
	return nil, errExtraFormat
}
