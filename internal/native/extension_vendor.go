package native

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
)

func matchVendorSource(host, path string) bool {
	switch host {
	case "mimo":
		return strings.EqualFold(filepath.Base(path), "mimocode.db")
	case "devin":
		return strings.EqualFold(filepath.Base(path), "sessions.db") && strings.EqualFold(filepath.Base(filepath.Dir(path)), "cli")
	}
	return false
}

func parseVendorSource(ctx context.Context, host, path, root string, start Cursor, _ int64, emit func(Record) error) (Cursor, error) {
	if !matchVendorSource(host, path) || !within(root, path) {
		return start, errExtraFormat
	}
	read := mimoMessages
	if host == "devin" {
		read = devinMessages
	}
	return parseDBSnapshot(ctx, host, path, root, start, emit, read)
}

// Devin stores a tree of retries and edits. Resolve the tip back to the root
// through metadata alone, so an abandoned prompt never enters a batch.
func devinMessages(ctx context.Context, tx *sql.Tx, emit func(Record) error) error {
	cols, err := dbColumns(ctx, tx, "sessions")
	if err != nil {
		return err
	}
	where, connected := "", "NULL"
	if cols["hidden"] {
		where = " WHERE COALESCE(s.hidden,0)=0"
	}
	if cols["main_chain_id"] {
		connected = "s.main_chain_id"
	}
	// UNION terminates even on a cycle. A damaged chain must not silently
	// fall back to revealing every discarded alternative in that session.
	q := "WITH RECURSIVE visible AS (SELECT s.id, s.working_directory, " + connected + " tip FROM sessions s" + where + `),
        chain(session_id,node_id,parent) AS (
          SELECT n.session_id, n.node_id, n.parent_node_id FROM message_nodes n JOIN visible v ON v.id=n.session_id AND n.node_id=v.tip
          UNION
          SELECT n.session_id,n.node_id,n.parent_node_id FROM message_nodes n JOIN chain c ON c.session_id=n.session_id AND n.node_id=c.parent
        )
        SELECT v.id,COALESCE(v.working_directory,''),n.node_id,COALESCE(CAST(n.parent_node_id AS TEXT),''),COALESCE(n.created_at,0),n.chat_message
        FROM visible v LEFT JOIN message_nodes n ON v.id=n.session_id AND (v.tip IS NULL OR
          (EXISTS(SELECT 1 FROM chain c WHERE c.session_id=v.id AND c.parent IS NULL)
           AND EXISTS(SELECT 1 FROM chain c WHERE c.session_id=v.id AND c.node_id=n.node_id)))
        WHERE v.tip IS NOT NULL OR n.node_id IS NOT NULL
        ORDER BY v.id,n.created_at,n.row_id`
	rows, err := tx.QueryContext(ctx, q)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r Record
		var raw []byte
		var id sql.NullString
		if err := rows.Scan(&r.Session, &r.CWD, &id, &r.Parent, &r.Timestamp, &raw); err != nil {
			return err
		}
		if !id.Valid {
			return errExtraFormat
		}
		r.ID = id.String
		var msg struct {
			Role, Content string
			Metadata      struct {
				User      *bool `json:"is_user_input"`
				Telemetry struct{ Source string }
			}
		}
		if err := json.Unmarshal(raw, &msg); err != nil {
			return errExtraFormat
		}
		r.Role = msg.Role
		r.Text = strings.TrimSpace(msg.Content)
		switch r.Role {
		case "user":
			if src := msg.Metadata.Telemetry.Source; src != "" && src != "user" {
				continue
			}
			if (msg.Metadata.User != nil && !*msg.Metadata.User) || strings.HasPrefix(r.Text, "Conversation to summarize:") || strings.HasPrefix(r.Text, "Now summarize the conversation") {
				continue
			}
		case "assistant":
			if strings.HasPrefix(r.Text, "<summary>") {
				continue
			}
		default:
			continue
		}
		if r.Text = transcriptText(r.Text); r.Text != "" {
			if err := emit(r); err != nil {
				return err
			}
		}
	}
	return rows.Err()
}
