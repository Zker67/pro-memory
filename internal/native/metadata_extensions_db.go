package native

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/Zker67/pro-memory/internal/redact"
)

func extensionMetadataEnabled(ctx context.Context) bool {
	sink, _ := ctx.Value(metadataContextKey{}).(metadataSet)
	return sink != nil
}

// Mirror the parser's identity even when an authorization includes several
// independent profiles. The database directory is never exposed to the UI.
func dbSessionID(rel, id string) string {
	id = redact.Sanitize(id)
	if rel != "." {
		return key(canonical(rel))[:16] + ":" + id
	}
	return id
}

func dbHeaderIdentity(rel string, m SessionMetadata) SessionMetadata {
	m.Session = dbSessionID(rel, m.Session)
	if m.ParentSession != "" {
		m.ParentSession = dbSessionID(rel, m.ParentSession)
	}
	return m
}

// Only client-maintained header fields are used here. Rebuilding metadata
// must never read message bodies, tool results or private provider settings.
func databaseHeaders(ctx context.Context, tx *sql.Tx, host, hiddenTasks string, record func(SessionMetadata)) error {
	var tables []string
	switch host {
	case "copilot", "hermes", "devin":
		tables = []string{"sessions"}
	case "opencode", "kilo", "mimo":
		tables = []string{"session", "session_v2"}
	case "zcode":
		tables = []string{"session", "sessions", "conversations", "chats"}
	default:
		return nil
	}
	budget := 32 << 20
	for _, table := range tables {
		fields, err := dbColumns(ctx, tx, table)
		if err != nil {
			return err
		}
		id := fields.column("s", "id session_id conversation_id uuid", "")
		if id == "" {
			continue
		}
		column := func(names string) string {
			return "substr(coalesce(" + fields.column("s", names, "''") + ",''),1,4096)"
		}
		title := column("title name")
		if host == "copilot" {
			title = column("summary")
		}
		if fields["title_source"] {
			title = "CASE WHEN s.title_source='default' THEN '' ELSE " + title + " END"
		}
		source, tokenFields := "''", ""
		switch host {
		case "hermes":
			source = column("source")
			tokenFields = "input_tokens output_tokens cache_read_tokens cache_write_tokens reasoning_tokens"
		case "kilo", "opencode", "mimo", "zcode":
			tokenFields = "tokens_input tokens_output tokens_reasoning"
		}
		var tokens []string
		for _, name := range strings.Fields(tokenFields) {
			if fields[name] {
				tokens = append(tokens, "max(0,cast(coalesce(s."+name+",0) AS integer))")
			}
		}
		sum := "0"
		if len(tokens) > 0 && (fields.has("input_tokens output_tokens") || fields.has("tokens_input tokens_output")) {
			sum = strings.Join(tokens, "+")
		}
		where := id + " IS NOT NULL AND length(" + id + ") BETWEEN 1 AND 8192"
		parent := "''"
		if host == "opencode" || host == "kilo" {
			if fields["parent_id"] {
				parent = "CASE WHEN length(s.parent_id) BETWEEN 1 AND 8192 THEN s.parent_id ELSE '' END"
			}
			if table == "session" {
				// Use the same session generation as the body reader. A
				// superseded row must not supply a stale title or parent.
				preview, err := dbColumns(ctx, tx, "session_v2")
				if err != nil {
					return err
				}
				if preview["id"] {
					where += " AND NOT EXISTS(SELECT 1 FROM session_v2 v WHERE v.id=" + id + ")"
				}
			}
		}
		if fields["hidden"] {
			where += " AND coalesce(s.hidden,0)=0"
		}
		if fields["time_deleted"] {
			where += " AND coalesce(s.time_deleted,0)=0"
		}
		if fields["is_incognito"] {
			where += " AND coalesce(s.is_incognito,0)=0"
		}
		var prefix string
		var args []any
		if host == "zcode" && hiddenTasks != "" {
			if table == "session" {
				prefix = "WITH RECURSIVE hidden(id) AS (" + zcodeHiddenCTE(fields) + ") "
				where += " AND " + id + " NOT IN (SELECT id FROM hidden)"
			} else {
				where += " AND CAST(" + id + " AS TEXT) NOT IN (SELECT value FROM json_each(?))"
			}
			args = append(args, hiddenTasks)
		}
		query := prefix + "SELECT " + id + "," + title + "," + column("model model_name") + "," + column("git_branch branch") + "," + source + "," + sum + "," + parent + " FROM " + table + " s WHERE " + where
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var m SessionMetadata
			var n any
			if err := rows.Scan(&m.Session, &m.Title, &m.Model, &m.GitBranch, &m.Source, &n, &m.ParentSession); err != nil {
				rows.Close()
				return err
			}
			budget -= 192 + len(m.Session) + len(m.Title) + len(m.Model) + len(m.GitBranch) + len(m.Source) + len(m.ParentSession)
			if budget < 0 {
				return rows.Close()
			}
			if strings.HasPrefix(strings.TrimSpace(m.Model), "{") {
				var obj map[string]any
				_ = json.Unmarshal([]byte(m.Model), &obj)
				m.Model = extraFirst(obj, "id", "modelID", "modelId")
			}
			if host == "mimo" && (m.Title == "Auto Dream" || m.Title == "Auto Distill") {
				continue
			}
			m.Tokens, _ = n.(int64)
			if m.ParentSession != "" && m.ParentSession != m.Session && redact.Sanitize(m.ParentSession) == m.ParentSession {
				m.Relation = "subagent"
			} else {
				m.ParentSession = ""
			}
			record(m)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if host == "zcode" {
			break
		}
	}
	return nil
}

// IDE bubbles may carry a more specific per-request model. Use the
// composer only as fallback. Never use "default" as a model identifier.
func cursorHeader(session string, chat map[string]any) SessionMetadata {
	model := metadataField(chat, "modelConfig", "modelName")
	if model == "default" {
		model = ""
	}
	return SessionMetadata{Session: session, Title: extraFirst(chat, "name", "title"), Model: model}
}

func cursorBubbleMetadata(m *SessionMetadata, msg map[string]any) {
	if model := metadataField(msg, "modelInfo", "modelName"); model != "" && model != "default" {
		m.Model = model
	}
	tokens, _ := msg["tokenCount"].(map[string]any)
	m.Tokens += metadataTokens(tokens, "inputTokens", "outputTokens")
}

func backfillCursor(ctx context.Context, tx *sql.Tx) error {
	fields, err := dbColumns(ctx, tx, "cursorDiskKV")
	if err != nil || !fields.has("key value") {
		return err
	}
	// Do not fetch bubble values or reassemble paged conversations for
	// historical checkpoints. New snapshots collect per-bubble usage.
	rows, err := tx.QueryContext(ctx, `SELECT substr(key,14),
        coalesce(json_extract(cast(value AS text),'$.name'),json_extract(cast(value AS text),'$.title'),''),
        coalesce(json_extract(cast(value AS text),'$.modelConfig.modelName'),'')
        FROM cursorDiskKV WHERE key GLOB 'composerData:*' AND json_valid(cast(value AS text))`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var m SessionMetadata
		if err := rows.Scan(&m.Session, &m.Title, &m.Model); err != nil {
			return err
		}
		if m.Model == "default" {
			m.Model = ""
		}
		recordMetadata(ctx, m)
	}
	return rows.Err()
}
