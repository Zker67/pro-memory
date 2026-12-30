package native

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
)

func (t *toolTally) vendorTools(ctx context.Context, tx *sql.Tx, host, session, project string, in ToolInput) error {
	path := filepath.Join(in.Root, in.RelativePath)
	rel := filepath.Dir(in.RelativePath)
	id, ok := strings.CutPrefix(session, dbSessionID(rel, ""))
	if !ok || id == "" || dbSessionID(rel, id) != session || project == "" || !filepath.IsLocal(in.RelativePath) || !within(in.Root, path) {
		return errGrant
	}
	switch {
	case host == "devin" && matchVendorSource(host, path):
		return t.devinTools(ctx, tx, id, project)
	case host == "mimo" && matchVendorSource(host, path), host == "zcode" && matchDBSource(host, path):
		return t.vendorParts(ctx, tx, host, id, project, in)
	}
	return errGrant
}

func vendorVisible(cols dbFields) string {
	var filter string
	for _, column := range []string{"hidden", "time_deleted", "is_incognito"} {
		if cols[column] {
			filter += " AND coalesce(s." + column + ",0)=0"
		}
	}
	return filter
}

// Follow the same tip as devinMessages. Do not count a tool's free-form
// output as evidence of success. A missing root or cycle invalidates the tip.
func (t *toolTally) devinTools(ctx context.Context, tx *sql.Tx, id, project string) error {
	cols, err := dbColumns(ctx, tx, "sessions")
	if err != nil {
		return err
	}
	var tip sql.NullString
	q := "SELECT " + cols.column("s", "main_chain_id", "NULL") + " FROM sessions s WHERE s.id=? AND s.working_directory=?" +
		" AND (SELECT count(*) FROM sessions x WHERE x.id=s.id)=1" + vendorVisible(cols)
	if err := tx.QueryRowContext(ctx, q, id, project).Scan(&tip); err != nil {
		return errGrant
	}
	q = `WITH RECURSIVE chain(id,parent) AS (
		SELECT node_id,parent_node_id FROM message_nodes WHERE session_id=?1 AND node_id=?2
		UNION SELECT n.node_id,n.parent_node_id FROM message_nodes n JOIN chain c ON n.node_id=c.parent
		WHERE n.session_id=?1 LIMIT 16385)
		SELECT n.node_id,n.parent_node_id,CASE WHEN octet_length(n.chat_message)<=2097152 THEN n.chat_message END
		FROM message_nodes n WHERE n.session_id=?1 AND (?2 IS NULL OR n.node_id IN (SELECT id FROM chain)) LIMIT 16385`
	rows, err := tx.QueryContext(ctx, q, id, tip)
	if err != nil {
		return err
	}
	defer rows.Close()
	root := !tip.Valid
	seen := make(map[string]bool)
	for rows.Next() {
		var node string
		var parent sql.NullString
		var raw []byte
		if err := rows.Scan(&node, &parent, &raw); err != nil {
			return err
		}
		if seen[node] || node == "" {
			return errExtraFormat
		}
		seen[node] = true
		root = root || !parent.Valid
		if !t.allowDBRow(len(node) + len(raw) + len(parent.String)) {
			if tip.Valid {
				return errExtraFormat
			}
			break
		}
		var msg struct {
			Role, Content              string
			Hidden, Synthetic, Ignored bool
			Calls                      []struct{ ID, Name string } `json:"tool_calls"`
		}
		if json.Unmarshal(raw, &msg) != nil {
			t.partial = true
			continue
		}
		if msg.Role != "assistant" || msg.Hidden || msg.Synthetic || msg.Ignored || strings.HasPrefix(strings.TrimSpace(msg.Content), "<summary>") {
			continue
		}
		for _, call := range msg.Calls {
			t.add(call.ID, call.Name)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !root {
		return errExtraFormat
	}
	return nil
}
