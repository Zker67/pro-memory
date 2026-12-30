package native

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Zker67/pro-memory/internal/redact"
)

func matchDBSource(host, path string) bool {
	name := strings.ToLower(filepath.Base(path))
	switch host {
	case "hermes":
		return name == "state.db"
	case "zcode":
		return name == "db.sqlite"
	case "opencode":
		return name == "opencode.db" || name == "opencode-next.db"
	case "kilo":
		return name == "kilo.db"
	}
	return false
}

// A WAL write may affect only UI settings. Compare short, ordered blocks of
// already sanitized turns to avoid rewriting an entire database for each
// notification. The checkpoint stores digests, never prompts or session names.
type dbBlocks struct {
	before, after []string
	block         []Record
	emit          func(Record) error
	retained      *[]dbTurnIdentity
}

// Cache hits are absent from the delta, but still visible in the current
// database snapshot. Keep only their identities until we know whether the
// snapshot changed. Never keep the cached body or invoke the emitter twice.
type dbTurnIdentity struct{ session, branch, id, role string }
type retainedDBTurnsKey struct{}

func (b *dbBlocks) add(r Record) error {
	b.block = append(b.block, r)
	if len(b.block) == 128 {
		return b.flush()
	}
	return nil
}

func (b *dbBlocks) flush() error {
	if len(b.block) == 0 {
		return nil
	}
	raw, err := json.Marshal(b.block)
	if err != nil {
		return err
	}
	digest := key(string(raw))
	if n := len(b.after); n >= len(b.before) || b.before[n] != digest {
		for _, r := range b.block {
			if err := b.emit(r); err != nil {
				return err
			}
		}
	} else if b.retained != nil {
		for _, r := range b.block {
			*b.retained = append(*b.retained, dbTurnIdentity{r.Session, r.Branch, r.ID, r.Role})
		}
	}
	b.after = append(b.after, digest)
	clear(b.block)
	b.block = b.block[:0]
	return nil
}

func parseDBSource(ctx context.Context, host, path, root string, start Cursor, _ int64, emit func(Record) error) (Cursor, error) {
	if !matchDBSource(host, path) {
		return start, errExtraFormat
	}
	var hidden string
	var indexed bool
	if host == "zcode" {
		var err error
		hidden, indexed, err = zcodeTaskFilter(ctx, root, path, start)
		if err != nil {
			return start, err
		}
	}
	next, err := parseDBSnapshot(ctx, host, path, root, start, emit, func(ctx context.Context, tx *sql.Tx, emit func(Record) error) error {
		if host == "hermes" {
			return readHermes(ctx, tx, emit)
		}
		if host == "zcode" {
			fields, err := dbColumns(ctx, tx, "part")
			if err != nil {
				return err
			}
			if len(fields) == 0 {
				return readClassicZCode(ctx, tx, hidden, emit)
			}
		}
		return readOpenCode(ctx, tx, host == "zcode", hidden, emit)
	})
	if indexed && err == nil {
		next.State = indexedZCode
	}
	return next, err
}

func parseDBSnapshot(ctx context.Context, host, path, root string, start Cursor, emit func(Record) error, read func(context.Context, *sql.Tx, func(Record) error) error) (Cursor, error) {
	if !within(root, path) {
		return start, errExtraFormat
	}
	blocks := dbBlocks{emit: emit}
	blocks.retained, _ = ctx.Value(retainedDBTurnsKey{}).(*[]dbTurnIdentity)
	fullSnapshot := host == "hermes" || host == "zcode"
	if !fullSnapshot && start.State != "" {
		blocks.before = strings.Split(start.State, ",")
	}
	rel, err := filepath.Rel(root, filepath.Dir(path))
	if err != nil {
		return start, err
	}
	var headers metadataSet
	var visible map[string]bool
	if extensionMetadataEnabled(ctx) {
		headers = metadataSet{}
		visible = make(map[string]bool)
	}
	deliver := func(r Record) error {
		if r.Text == "" || (r.Role != "user" && r.Role != "assistant") {
			return nil
		}
		if r.ID == "" || r.Session == "" || strings.ContainsAny(r.ID+r.Session, "\x00\r\n") || len(r.ID)+len(r.Session) > 8192 {
			return errExtraFormat
		}
		if visible != nil {
			visible[r.Session] = true
		}
		r.Session = dbSessionID(rel, r.Session)
		r.ID = redact.Sanitize(r.ID)
		r.Parent = redact.Sanitize(r.Parent)
		r.CWD = redact.Sanitize(r.CWD)
		if fullSnapshot {
			return emit(r)
		}
		return blocks.add(r)
	}
	err = withNativeDB(ctx, path, func(tx *sql.Tx) error {
		if headers != nil {
			// Optional metadata failure must not block complete visible turns.
			_ = databaseHeaders(ctx, tx, host, "", headers.merge)
			return read(headers.context(ctx), tx, deliver)
		}
		return read(ctx, tx, deliver)
	})
	if err != nil {
		return start, err
	}
	if err := blocks.flush(); err != nil {
		return start, err
	}
	for id, meta := range headers {
		if visible[id] {
			recordMetadata(ctx, dbHeaderIdentity(rel, meta))
		}
	}
	return Cursor{State: strings.Join(blocks.after, ",")}, nil
}

// Always build identifiers from constant, known aliases. A client schema
// can select among them, never add SQL text to the statement.
func (fields dbFields) column(alias, names, fallback string) string {
	for _, name := range strings.Fields(names) {
		if fields[name] {
			return alias + "." + name
		}
	}
	return fallback
}

func (fields dbFields) has(names string) bool {
	for _, name := range strings.Fields(names) {
		if !fields[name] {
			return false
		}
	}
	return true
}

func dbStamp(v any) int64 {
	switch t := v.(type) {
	case int64:
		return transcriptStamp(float64(t))
	case string:
		if n, err := strconv.ParseFloat(t, 64); err == nil {
			return transcriptStamp(n)
		}
	}
	return transcriptStamp(v)
}

func dbTextBlock(v map[string]any) string {
	if v["synthetic"] == true || v["ignored"] == true || v["hidden"] == true || v["model_only"] == true {
		return ""
	}
	switch v["type"] {
	case "input_text", "output_text", "text":
		return transcriptText(transcriptString(v, "text"))
	}
	return ""
}

func dbContent(value any) string {
	if plain, ok := value.(string); ok {
		return transcriptText(plain)
	}
	if v, ok := value.(map[string]any); ok {
		return dbTextBlock(v)
	}
	parts, _ := value.([]any)
	var body []string
	for _, part := range parts {
		v, _ := part.(map[string]any)
		if text := dbTextBlock(v); text != "" {
			body = append(body, text)
		}
	}
	return strings.Join(body, "\n")
}

func hermesTurnSelection(sessions, messages dbFields) (order, choice, where, visible string) {
	var priority string
	// Choose the actual turn at a position *before* filtering it. Otherwise a
	// hidden replacement can accidentally unhide a superseded older answer.
	priority, order, choice = "m.id DESC", "m.id", "1"
	where = "1"
	if messages["active"] {
		priority = "m.active DESC, " + priority
		where = "(m.active=1 OR " + messages.column("m", "compacted", "0") + "=1)"
	}
	if messages["display_order"] {
		order = "coalesce(m.display_order,m.id)"
		choice = "row_number() OVER (PARTITION BY m.session_id,m.display_order,CASE WHEN m.display_order IS NULL THEN m.id END ORDER BY " + priority + ")"
	}
	if sessions["hidden"] {
		where += " AND coalesce(s.hidden,0)=0"
	}
	visible = "m.role IN ('user','assistant')"
	if messages["display_kind"] {
		visible += " AND coalesce(m.display_kind,'') NOT IN ('hidden','failed_turn')"
	}
	if messages["_compressed_summary"] {
		visible += " AND coalesce(m._compressed_summary,0)=0"
	}
	if messages["display_metadata"] {
		visible += " AND CASE WHEN json_valid(m.display_metadata) THEN coalesce(json_extract(m.display_metadata,'$.model_only'),0)=0 ELSE 1 END"
	}
	return order, choice, where, visible
}

func readHermes(ctx context.Context, tx *sql.Tx, emit func(Record) error) error {
	sessions, err := dbColumns(ctx, tx, "sessions")
	if err != nil {
		return err
	}
	messages, err := dbColumns(ctx, tx, "messages")
	if err != nil {
		return err
	}
	if !sessions["id"] || !messages.has("id session_id role content timestamp") {
		return errExtraFormat
	}
	cwd := sessions.column("s", "cwd", "''")
	subagent := "0"
	if sessions["model_config"] {
		subagent = "CASE WHEN json_valid(s.model_config) THEN json_extract(s.model_config,'$._delegate_from') IS NOT NULL ELSE 0 END"
	}
	order, choice, where, visible := hermesTurnSelection(sessions, messages)
	q := "WITH turns AS (SELECT m.id,m.session_id,m.role,m.timestamp," + order + " AS pos," + choice + " AS chosen," + visible + " AS visible,coalesce(" + cwd + ",'') AS cwd," + subagent + " AS child FROM sessions s JOIN messages m ON s.id=m.session_id WHERE " + where + ") " +
		"SELECT t.id,t.session_id,t.role,t.timestamp,t.cwd,t.child,coalesce(m.content,'') FROM turns t JOIN messages m ON m.session_id=t.session_id AND m.id=t.id WHERE t.chosen=1 AND t.visible ORDER BY t.session_id,t.pos,t.id"
	rows, err := tx.QueryContext(ctx, q)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r Record
		var ts any
		var raw string
		if err := rows.Scan(&r.ID, &r.Session, &r.Role, &ts, &r.CWD, &r.Subagent, &raw); err != nil {
			return err
		}
		r.Timestamp = dbStamp(ts)
		// Plain pasted JSON is genuine message text. Only decode explicitly
		// tagged rich content and recognized legacy multimodal block arrays.
		if body, ok := strings.CutPrefix(raw, "\x00json:"); ok {
			var blocks []any
			if json.Unmarshal([]byte(body), &blocks) != nil {
				return errExtraFormat
			}
			r.Text = dbContent(blocks)
		} else {
			r.Text = transcriptText(raw)
			var blocks []any
			if strings.HasPrefix(strings.TrimSpace(raw), "[") && json.Unmarshal([]byte(raw), &blocks) == nil && len(blocks) > 0 {
				if first, _ := blocks[0].(map[string]any); first["type"] != nil {
					r.Text = dbContent(blocks)
				}
			}
		}
		if err := emit(r); err != nil {
			return err
		}
	}
	return rows.Err()
}
