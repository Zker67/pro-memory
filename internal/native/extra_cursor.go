package native

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

// The global DB also stores unrelated IDE state. Only cache old, timestamped
// composers. Recent and undated conversations can still be streaming. Bound
// reuse in case a client edits a bubble without updating its composer.
type cursorSnapshot struct {
	Checked int64
	Reused  bool
	Stable  map[string]bool
}

const cursorReviewSeconds int64 = 6 * 60 * 60

func cursorRecheckDue(host, path, state string, now int64) bool {
	if host != "cursor" || !strings.EqualFold(filepath.Base(path), "state.vscdb") || state == "" {
		return false
	}
	var checkpoint struct {
		Checked int64
		Reused  bool
	}
	return json.Unmarshal([]byte(state), &checkpoint) != nil || checkpoint.Reused && (checkpoint.Checked > now || now-checkpoint.Checked >= cursorReviewSeconds)
}

func parseCursorDB(ctx context.Context, path, root string, start Cursor, emit func(Record) error) (Cursor, error) {
	now := time.Now().Unix()
	var before cursorSnapshot
	if json.Unmarshal([]byte(start.State), &before) != nil || before.Checked > now || now-before.Checked >= cursorReviewSeconds {
		before = cursorSnapshot{Checked: now}
	}
	after := cursorSnapshot{Checked: before.Checked, Stable: make(map[string]bool)}
	err := readCursorDB(ctx, path, root, emit, func(raw []byte, id, workspace string, changed int64) bool {
		if changed <= 0 || changed > now-86400 {
			return false
		}
		token := fmt.Sprintf("%x", sha256.Sum256(raw))
		digest := key(id, workspace, token)
		after.Stable[digest] = true
		after.Reused = after.Reused || before.Stable[digest]
		return before.Stable[digest]
	})
	if err != nil {
		return start, err
	}
	raw, err := json.Marshal(after)
	if err != nil {
		return start, err
	}
	return Cursor{State: string(raw)}, nil
}

// Cursor IDE keeps conversation headers and bubble bodies in separate rows.
// An incomplete reference must not advance the source's snapshot stamp.
func readCursorDB(ctx context.Context, path, root string, emit func(Record) error, cached func([]byte, string, string, int64) bool) error {
	return withNativeDB(ctx, path, func(tx *sql.Tx) error {
		return cursorQueryDB(ctx, tx, path, root, emit, cached)
	})
}

func cursorQueryDB(ctx context.Context, tx *sql.Tx, path, root string, emit func(Record) error, cached func([]byte, string, string, int64) bool) error {
	tables := map[string]bool{}
	rows, err := tx.QueryContext(ctx, "SELECT lower(name) FROM sqlite_master WHERE type='table'")
	if err != nil {
		return err
	}
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			return err
		}
		tables[table] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !tables["cursordiskkv"] && !tables["itemtable"] {
		return errExtraFormat
	}
	dir := filepath.Dir(path)
	cwd := cursorWorkspace(root, dir)
	if tables["itemtable"] {
		for _, key := range []string{"workbench.panel.aichat.view.aichat.chatdata", "composer.composerData", "composerData"} {
			var raw []byte
			err := tx.QueryRowContext(ctx, "SELECT value FROM ItemTable WHERE key=?", key).Scan(&raw)
			if err == sql.ErrNoRows {
				continue
			}
			if err != nil {
				return err
			}
			var parsed any
			if json.Unmarshal(raw, &parsed) != nil {
				return errExtraFormat
			}
			items, _ := parsed.([]any)
			if obj, ok := parsed.(map[string]any); ok {
				switch {
				case obj["tabs"] != nil:
					items, _ = obj["tabs"].([]any)
				case obj["allComposers"] != nil:
					items, _ = obj["allComposers"].([]any)
				default:
					items = []any{obj}
				}
			}
			for _, raw := range items {
				chat, _ := raw.(map[string]any)
				if len(cursorMessages(chat)) == 0 {
					continue
				}
				id := extraFirst(chat, "composerId", "tabId", "id")
				if id == "" {
					return errExtraFormat
				}
				if err := cursorEmit(ctx, tx, id, cwd, chat, emit); err != nil {
					return err
				}
			}
		}
	}
	if !tables["cursordiskkv"] {
		return nil
	}
	query := "SELECT key, value, '' FROM cursorDiskKV WHERE key GLOB 'composerData:*'"
	if tables["composerheaders"] {
		query = "SELECT kv.key, kv.value, coalesce(h.workspaceId,'') FROM cursorDiskKV kv LEFT JOIN composerHeaders h ON h.composerId=substr(kv.key,14) WHERE kv.key GLOB 'composerData:*'"
	}
	rows, err = tx.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key, ws string
		var raw []byte
		if err := rows.Scan(&key, &raw, &ws); err != nil {
			return err
		}
		var chat map[string]any
		if json.Unmarshal(raw, &chat) != nil || chat == nil {
			return errExtraFormat
		}
		id := strings.TrimPrefix(key, "composerData:")
		if id == "" {
			return errExtraFormat
		}
		if cached(raw, id, ws, transcriptStamp(chat["lastUpdatedAt"])) {
			continue
		}
		project := cwd
		if ws != "" && ws != "." && filepath.IsLocal(ws) && filepath.Base(ws) == ws {
			project = cursorWorkspace(root, filepath.Join(filepath.Dir(dir), "workspaceStorage", ws))
		}
		if workspace, ok := chat["workspaceIdentifier"].(map[string]any); ok {
			uri, _ := workspace["uri"].(map[string]any)
			if dir := transcriptMeta(uri, "fsPath"); filepath.IsAbs(dir) {
				project = dir
			}
		}
		if err := cursorEmit(ctx, tx, id, project, chat, emit); err != nil {
			return err
		}
	}
	return rows.Err()
}

func cursorWorkspace(root, dir string) string {
	var doc struct{ Folder string }
	if !extraMetadata(root, filepath.Join(dir, "workspace.json"), &doc) {
		return ""
	}
	u, err := url.Parse(doc.Folder)
	if err != nil || u.Scheme != "file" || u.Host != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	p := u.Path
	if len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	return filepath.FromSlash(p)
}

func cursorMessages(chat map[string]any) []any {
	if conv, ok := chat["conversation"].([]any); ok && len(conv) > 0 {
		return conv
	}
	bubbles, _ := chat["bubbles"].([]any)
	return bubbles
}

// Some old IDE bubbles only persist a Lexical document. Restrict traversal
// to the visible tree so attached context and command metadata stay private.
func cursorRichText(raw string) string {
	var doc struct{ Root map[string]any }
	if raw == "" || json.Unmarshal([]byte(raw), &doc) != nil || doc.Root == nil {
		return ""
	}
	var b strings.Builder
	var visit func(map[string]any, int)
	visit = func(node map[string]any, depth int) {
		if depth > 64 {
			return
		}
		switch node["type"] {
		case "text", "extended-text", nil:
			b.WriteString(transcriptString(node, "text"))
		case "linebreak":
			b.WriteByte('\n')
		case "root", "paragraph", "link", "list", "listitem":
		default:
			return
		}
		children, _ := node["children"].([]any)
		for _, child := range children {
			item, _ := child.(map[string]any)
			visit(item, depth+1)
		}
		if node["type"] == "paragraph" {
			b.WriteByte('\n')
		}
	}
	visit(doc.Root, 0)
	return transcriptText(b.String())
}

func cursorReadValue(ctx context.Context, tx *sql.Tx, key string, dst any) error {
	var raw []byte
	err := tx.QueryRowContext(ctx, "SELECT value FROM cursorDiskKV WHERE key=?", key).Scan(&raw)
	if err != nil {
		return err
	}
	if json.Unmarshal(raw, dst) != nil {
		return errExtraFormat
	}
	return nil
}

// Limit each read to a short run of adjacent headers. The IN query need
// not return rows in transcript order, so join by ID before emitting.
func cursorBubbleBatch(ctx context.Context, tx *sql.Tx, sid string, headers []any) ([]map[string]any, error) {
	out := make([]map[string]any, len(headers))
	where := make([]any, len(headers))
	index := make(map[string]int, len(headers))
	for i, h := range headers {
		header, _ := h.(map[string]any)
		id := extraFirst(header, "bubbleId", "id")
		if id == "" {
			return nil, errExtraFormat
		}
		k := "bubbleId:" + sid + ":" + id
		if _, exists := index[k]; exists {
			return nil, errExtraFormat
		}
		where[i], index[k] = k, i
	}
	query := "SELECT key,value FROM cursorDiskKV WHERE key IN (" + strings.Repeat("?,", len(headers)-1) + "?)"
	rows, err := tx.QueryContext(ctx, query, where...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var raw sql.RawBytes
		if err := rows.Scan(&k, &raw); err != nil {
			return nil, err
		}
		i, ok := index[k]
		if !ok {
			return nil, errExtraFormat
		}
		// Ignore nested tool output, reasoning and attachments at decode time.
		var msg struct {
			Type, Content, CreatedAt, Timestamp any
			Role, Text, RawText, RichText       any
			ModelInfo, TokenCount               any
		}
		if json.Unmarshal(raw, &msg) != nil {
			return nil, errExtraFormat
		}
		out[i] = map[string]any{"type": msg.Type, "content": msg.Content, "createdAt": msg.CreatedAt, "timestamp": msg.Timestamp, "role": msg.Role, "text": msg.Text, "rawText": msg.RawText, "richText": msg.RichText, "modelInfo": msg.ModelInfo, "tokenCount": msg.TokenCount}
		delete(index, k)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(index) != 0 {
		return nil, sql.ErrNoRows
	}
	return out, nil
}

func cursorEmit(ctx context.Context, tx *sql.Tx, sid, cwd string, chat map[string]any, emit func(Record) error) error {
	meta := cursorHeader(sid, chat)
	list := cursorMessages(chat)
	linked := len(list) == 0
	if linked {
		list, _ = chat["fullConversationHeadersOnly"].([]any)
		log, _ := chat["headerLog"].(map[string]any)
		count, _ := log["count"].(float64)
		if count > float64(len(list)) {
			chunks, _ := log["chunkCount"].(float64)
			if chunks < 1 || chunks > count || chunks > 100000 {
				return errExtraFormat
			}
			list = nil
			for i := 0; i < int(chunks); i++ {
				var part []any
				if err := cursorReadValue(ctx, tx, fmt.Sprintf("composerConvHeaders:%s:%06d", sid, i), &part); err != nil {
					return err
				}
				list = append(list, part...)
			}
			if len(list) != int(count) {
				return errExtraFormat
			}
		}
	}
	prev := ""
	var batch []map[string]any
	for i, item := range list {
		if err := ctx.Err(); err != nil {
			return err
		}
		msg, ok := item.(map[string]any)
		if !ok {
			return errExtraFormat
		}
		id := extraFirst(msg, "bubbleId", "id")
		kind := msg["type"]
		if linked {
			if len(batch) == 0 {
				var err error
				batch, err = cursorBubbleBatch(ctx, tx, sid, list[i:min(len(list), i+64)])
				if err != nil {
					return err
				}
			}
			msg, batch = batch[0], batch[1:]
			if msg["type"] != nil {
				kind = msg["type"]
			}
		}
		cursorBubbleMetadata(&meta, msg)
		role := transcriptString(msg, "role")
		switch kind {
		case float64(1), "user":
			role = "user"
		case float64(2), "assistant", "ai":
			role = "assistant"
		}
		if role != "user" && role != "assistant" {
			continue
		}
		text := transcriptContent(msg["content"])
		if text == "" && msg["content"] == nil {
			text = cursorRichText(transcriptString(msg, "richText"))
		}
		for _, key := range []string{"text", "rawText"} {
			if raw := transcriptString(msg, key); strings.TrimSpace(raw) != "" {
				text = transcriptText(raw)
				break
			}
		}
		if role == "user" {
			text = extraTag(text, "user_query")
		}
		if text == "" {
			continue
		}
		if id == "" {
			id = extraSnapshotID(msg, i, prev)
		}
		ts := transcriptStamp(msg["createdAt"])
		if ts == 0 {
			ts = transcriptStamp(msg["timestamp"])
		}
		rec := Record{ID: id, Session: sid, Parent: prev, CWD: cwd, Text: text, Role: role, Timestamp: ts}
		if err := emit(rec); err != nil {
			return err
		}
		prev = id
	}
	recordMetadata(ctx, meta)
	return nil
}
