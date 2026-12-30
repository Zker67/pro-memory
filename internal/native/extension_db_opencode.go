package native

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

// Stable OpenCode and Kilo use message + part. Next and preview builds can
// store session_message in the same file, sometimes only for shell events.
// Select the generation per session, with user-visible v2 turns taking priority.
func readOpenCode(ctx context.Context, tx *sql.Tx, zcode bool, hidden string, emit func(Record) error) error {
	sessions, err := dbColumns(ctx, tx, "session")
	if err != nil {
		return err
	}
	next, err := dbColumns(ctx, tx, "session_message")
	if err != nil {
		return err
	}
	preview, err := dbColumns(ctx, tx, "session_v2")
	if err != nil {
		return err
	}
	messages, err := dbColumns(ctx, tx, "message")
	if err != nil {
		return err
	}
	parts, err := dbColumns(ctx, tx, "part")
	if err != nil {
		return err
	}
	if !sessions["id"] && !preview["id"] {
		return errExtraFormat
	}
	var sessionSQL []string
	for _, table := range []string{"session_v2", "session"} {
		fields := sessions
		if table == "session_v2" {
			fields = preview
		}
		if !fields["id"] {
			continue
		}
		where := "1"
		if hidden != "" {
			where += " AND x.id NOT IN (SELECT id FROM hidden)"
		}
		if fields["time_deleted"] {
			where += " AND coalesce(x.time_deleted,0)=0"
		}
		if fields["hidden"] {
			where += " AND coalesce(x.hidden,0)=0"
		}
		if fields["is_incognito"] {
			where += " AND coalesce(x.is_incognito,0)=0"
		}
		if table == "session" && preview["id"] {
			where += " AND NOT EXISTS(SELECT 1 FROM session_v2 v WHERE v.id=x.id)"
		}
		child := "coalesce(" + fields.column("x", "parent_id", "''") + ",'')!=''"
		if zcode && fields["task_type"] {
			where += " AND x.task_type IN ('interactive','fork','workflow_parent','selection_side_chat','subagent_child','workflow_child','nested_workflow_child')"
			child = "(" + child + " AND coalesce(x.task_type,'')!='fork')"
		}
		sessionSQL = append(sessionSQL, "SELECT x.id AS sid,coalesce("+fields.column("x", "directory cwd", "''")+",'') AS cwd,"+child+" AS child FROM "+table+" x WHERE "+where)
	}
	var params []any
	prefix := "WITH "
	if hidden != "" {
		prefix += "RECURSIVE hidden(id) AS (" + zcodeHiddenCTE(sessions) + "), "
		params = append(params, hidden)
	}
	prefix += "visible AS (" + strings.Join(sessionSQL, " UNION ALL ") + ") "
	where := ""
	if len(next) != 0 {
		if !next.has("session_id type data seq") {
			return errExtraFormat
		}
		split, err := dbColumns(ctx, tx, "session_part")
		if err != nil {
			return err
		}
		id := next.column("m", "id", "m.seq")
		part, join, order := "NULL", "", "s.sid,m.seq,"+id
		if len(split) != 0 {
			if !next["id"] || !split.has("session_id message_id type ordinal data") {
				return errExtraFormat
			}
			// Only assistant text moved to this table. Its type column is
			// authoritative, even when the JSON omits or disagrees with it.
			join = " LEFT JOIN session_part p ON m.type='assistant' AND p.message_id=m.id AND p.session_id=s.sid AND p.type='text'"
			// SQL NULL is the left-join sentinel only. A damaged text row
			// must fail the snapshot instead of publishing the other pieces.
			part = "CASE WHEN p.type IS NULL THEN NULL WHEN typeof(p.ordinal)='integer' AND length(p.data)>0 THEN p.data ELSE 'null' END"
			order += ",p.ordinal"
		}
		q := prefix + "SELECT s.sid,s.cwd,s.child," + id + ",m.type," + next.column("m", "time_created", "NULL") + ",m.data," + part +
			" FROM visible s JOIN session_message m ON m.session_id=s.sid" + join +
			" WHERE m.type IN ('user','assistant') ORDER BY " + order
		if err := openCodeRows(ctx, tx, q, true, false, emit, params...); err != nil {
			return err
		}
		where = " AND s.sid NOT IN (SELECT session_id FROM session_message WHERE session_id IS NOT NULL AND type IN ('user','assistant'))"
	}
	if len(messages) == 0 && len(parts) == 0 && len(next) != 0 {
		return nil
	}
	if !messages.has("session_id id data") || !parts.has("message_id data id") {
		return errExtraFormat
	}
	order := "s.sid,"
	if messages["sequence"] {
		order += "m.sequence,"
	}
	if messages["time_created"] {
		order += "m.time_created,"
	}
	order += "m.id,"
	if parts["sequence"] {
		order += "p.sequence,"
	}
	if parts["time_created"] {
		order += "p.time_created,"
	}
	order += "p.id"
	join := "p.message_id=m.id"
	if parts["session_id"] {
		// Prefer message_id to a session-wide index when both are available.
		join += " AND CAST(p.session_id AS TEXT)=s.sid"
	}
	// Exclude arbitrarily large tool results before sorting or decoding rows.
	partJoin := " JOIN part p ON "
	if zcode {
		// A fork marker can be a message with no visible part at all.
		partJoin = " LEFT JOIN part p ON "
	}
	q := prefix + "SELECT s.sid,s.cwd,s.child,m.id,''," + messages.column("m", "time_created", "NULL") + ",m.data,p.data " +
		"FROM visible s JOIN message m ON m.session_id=s.sid" + partJoin + join +
		" AND CASE WHEN json_valid(p.data) THEN json_extract(p.data,'$.type')='text' ELSE 1 END WHERE 1" + where + " ORDER BY " + order
	return openCodeRows(ctx, tx, q, false, zcode, emit, params...)
}

func openCodeRows(ctx context.Context, tx *sql.Tx, q string, next, zcode bool, emit func(Record) error, params ...any) error {
	rows, err := tx.QueryContext(ctx, q, params...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var pending Record
	var pendingModel, taskModel string
	var inline string
	var body []string
	var inherited []Record
	var task string
	flush := func() error {
		pending.Text = strings.Join(body, "\n")
		// After migration an older writer may still append inline blocks.
		// Keep their order without duplicating a full copy of the same reply.
		if inline != "" && inline != pending.Text {
			if pending.Text != "" {
				pending.Text += "\n"
			}
			pending.Text += inline
		}
		inline = ""
		clear(body)
		body = body[:0]
		if pending.Text == "" {
			return nil
		}
		// A fork notice marks the preceding turns as copies from the parent.
		// Keep at most one fork-capable conversation in memory.
		if task != "" {
			inherited = append(inherited, pending)
			if pendingModel != "" {
				taskModel = pendingModel
			}
			return nil
		}
		if pendingModel != "" {
			recordMetadata(ctx, SessionMetadata{Session: pending.Session, Model: pendingModel})
		}
		return emit(pending)
	}
	finishTask := func() error {
		for _, r := range inherited {
			if err := emit(r); err != nil {
				return err
			}
		}
		if taskModel != "" {
			recordMetadata(ctx, SessionMetadata{Session: task, Model: taskModel})
		}
		inherited = nil
		task, taskModel = "", ""
		return nil
	}
	for rows.Next() {
		var r Record
		var ts any
		var msg, part []byte
		if err := rows.Scan(&r.Session, &r.CWD, &r.Subagent, &r.ID, &r.Role, &ts, &msg, &part); err != nil {
			return err
		}
		if r.ID == "" || r.Session == "" {
			return errExtraFormat
		}
		if pending.Session != r.Session || pending.ID != r.ID {
			if err := flush(); err != nil {
				return err
			}
			if task != "" && task != r.Session {
				if err := finishTask(); err != nil {
					return err
				}
			}
			if zcode {
				task = r.Session
			}
			var message *struct {
				Role, ParentID, Text       string
				ModelID, Model             any
				Content                    any
				Time                       struct{ Created, Completed any }
				Summary                    any
				Semantics                  struct{ Origin, TranscriptVisibility, Kind, Source string }
				Synthetic, Ignored, Hidden bool
				ModelOnly                  bool `json:"model_only"`
			}
			if json.Unmarshal(msg, &message) != nil || message == nil {
				return errExtraFormat
			}
			if !next {
				r.Role = message.Role
			}
			r.Parent = message.ParentID
			r.Timestamp = dbStamp(ts)
			if r.Timestamp == 0 {
				r.Timestamp = dbStamp(message.Time.Created)
			}
			sem := message.Semantics
			if sem.Kind == "fork_notice" || sem.Kind == "system_reminder" && sem.Source == "selection_side_chat" {
				inherited = nil
				taskModel = ""
				r.Role = ""
			}
			// Don't commit a partial reply while OpenCode is streaming parts.
			// Formats without a time.created marker retain their old behavior.
			if message.Summary == true || (!zcode && (!next || part != nil) && r.Role == "assistant" && message.Time.Created != nil && message.Time.Completed == nil) {
				r.Role = ""
			}
			if message.Synthetic || message.Ignored || message.Hidden || message.ModelOnly || sem.TranscriptVisibility == "hidden" || sem.Kind == "compact_summary" || (r.Role == "user" && sem.Origin != "" && sem.Origin != "real_user") {
				r.Role = ""
			}
			pendingModel = ""
			if r.Role == "assistant" && extensionMetadataEnabled(ctx) {
				pendingModel, _ = message.ModelID.(string)
				if config, ok := message.Model.(map[string]any); pendingModel == "" && ok {
					pendingModel = extraFirst(config, "id", "modelID")
				}
			}
			pending = r
			if next && (r.Role == "user" || r.Role == "assistant") {
				inline = transcriptText(message.Text)
				blocks := dbContent(message.Content)
				if blocks != "" && blocks != inline {
					if inline != "" {
						inline += "\n"
					}
					inline += blocks
				}
			}
		}
		if part != nil && (pending.Role == "user" || pending.Role == "assistant") {
			var item map[string]any
			if json.Unmarshal(part, &item) != nil || item == nil {
				return errExtraFormat
			}
			if next {
				item["type"] = "text"
				if _, ok := item["text"].(string); !ok && item["hidden"] != true && item["ignored"] != true && item["model_only"] != true && item["synthetic"] != true {
					return errExtraFormat
				}
			}
			if text := dbTextBlock(item); text != "" {
				body = append(body, text)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := flush(); err != nil {
		return err
	}
	return finishTask()
}

func readClassicZCode(ctx context.Context, tx *sql.Tx, hidden string, emit func(Record) error) error {
	find := func(names string) (string, dbFields, error) {
		for _, table := range strings.Fields(names) {
			fields, err := dbColumns(ctx, tx, table)
			if err != nil || len(fields) > 0 {
				return table, fields, err
			}
		}
		return "", nil, nil
	}
	table, fields, err := find("messages chat_messages turns session_messages")
	if err != nil {
		return err
	}
	parent, sessions, err := find("sessions conversations chats")
	if err != nil {
		return err
	}
	sid := fields.column("m", "session_id conversation_id chat_id thread_id", "")
	role := fields.column("m", "role sender author type", "")
	body := fields.column("m", "content text body message parts", "")
	id := fields.column("m", "id message_id uuid seq sequence ordinal idx", "")
	if sid == "" || role == "" || body == "" || id == "" {
		return errExtraFormat
	}
	cwd, join, where := "''", "", "1"
	if key := sessions.column("s", "id session_id conversation_id uuid", ""); key != "" {
		cwd = sessions.column("s", "cwd workspace workspace_cwd project_path directory", "''")
		join = " LEFT JOIN " + parent + " s ON " + sid + "=" + key
		if sessions["hidden"] {
			where += " AND coalesce(s.hidden,0)=0"
		}
		if sessions["time_deleted"] {
			where += " AND coalesce(s.time_deleted,0)=0"
		}
	}
	var params []any
	if hidden != "" {
		where += " AND CAST(" + sid + " AS TEXT) NOT IN (SELECT value FROM json_each(?))"
		params = append(params, hidden)
	}
	ts := fields.column("m", "created_at createdat timestamp updated_at", "NULL")
	order := fields.column("m", "seq sequence ordinal idx", id)
	q := "SELECT " + sid + "," + id + "," + role + ",coalesce(" + body + ",''),coalesce(" + cwd + ",'')," + ts + " FROM " + table + " m" + join + " WHERE " + where + " ORDER BY " + sid + "," + order + "," + id
	rows, err := tx.QueryContext(ctx, q, params...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r Record
		var raw string
		var stamp any
		if err := rows.Scan(&r.Session, &r.ID, &r.Role, &raw, &r.CWD, &stamp); err != nil {
			return err
		}
		r.Timestamp = dbStamp(stamp)
		switch strings.ToLower(r.Role) {
		case "human", "user":
			r.Role = "user"
		case "model", "assistant", "ai":
			r.Role = "assistant"
		default:
			continue
		}
		var decoded any
		if s := strings.TrimSpace(raw); (strings.HasPrefix(s, "[") || strings.HasPrefix(s, "{")) && json.Unmarshal([]byte(s), &decoded) == nil {
			if obj, ok := decoded.(map[string]any); ok && obj["type"] == nil {
				for _, k := range []string{"content", "text", "parts"} {
					if obj[k] != nil {
						decoded = obj[k]
						break
					}
				}
			}
			r.Text = dbContent(decoded)
		} else {
			r.Text = transcriptText(raw)
		}
		if err := emit(r); err != nil {
			return err
		}
	}
	return rows.Err()
}
