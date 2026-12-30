package native

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
)

// Hermes tool output rows have no reliable success flag. Count only
// assistant invocations and keep the result unknown rather than inferring
// it from a tool's free-form output.
func (t *toolTally) hermesTools(ctx context.Context, tx *sql.Tx, session, project string) error {
	sessions, err := dbColumns(ctx, tx, "sessions")
	if err != nil {
		return err
	}
	messages, err := dbColumns(ctx, tx, "messages")
	if err != nil {
		return err
	}
	if !sessions.has("id cwd") || !messages.has("id session_id role tool_calls") {
		return errExtraFormat
	}
	permission := "s.id=? AND s.cwd=?"
	if sessions["hidden"] {
		permission += " AND coalesce(s.hidden,0)=0"
	}
	if sessions["model_config"] {
		permission += " AND CASE WHEN json_valid(s.model_config) THEN json_extract(s.model_config,'$._delegate_from') IS NULL ELSE s.model_config IS NULL END"
	}
	var ok bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sessions s WHERE "+permission+")", session, project).Scan(&ok); err != nil || !ok {
		return errGrant
	}
	_, choice, where, visible := hermesTurnSelection(sessions, messages)
	q := `WITH turns AS (SELECT m.id,m.session_id,` + choice + ` AS chosen,` + visible + ` AS visible
         FROM sessions s JOIN messages m ON m.session_id=s.id WHERE m.session_id=? AND ` + where + `)
         SELECT m.id,CASE WHEN octet_length(m.tool_calls)<=2097152 THEN m.tool_calls END
         FROM turns t JOIN messages m ON m.id=t.id AND m.session_id=t.session_id
         WHERE t.chosen=1 AND t.visible AND m.role='assistant' AND m.tool_calls IS NOT NULL LIMIT 16385`
	rows, err := tx.QueryContext(ctx, q, session)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return err
		}
		if !t.allowDBRow(len(id) + len(raw)) {
			break
		}
		var calls []struct {
			ID, Name string
			Function struct{ Name string }
		}
		if json.Unmarshal(raw, &calls) != nil {
			t.partial = true
			continue
		}
		for i, c := range calls {
			if c.Name == "" {
				c.Name = c.Function.Name
			}
			if c.ID == "" {
				c.ID = "row:" + id + ":" + strconv.Itoa(i)
			}
			t.add(c.ID, c.Name)
		}
	}
	return rows.Err()
}
