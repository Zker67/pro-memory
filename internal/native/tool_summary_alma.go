package native

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"

	projectpath "github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

// Scope the header in the same read transaction as the messages. A former
// workspace, a background run or an unreadable branch is not a grant.
func almaToolThread(ctx context.Context, tx *sql.Tx, session, project, root string) (*almaThread, error) {
	if !almaID(session) || (!filepath.IsAbs(project) && project != store.HistoryUnassigned) || !filepath.IsAbs(root) {
		return nil, errGrant
	}
	threads, err := dbColumns(ctx, tx, "chat_threads")
	if err != nil {
		return nil, err
	}
	workspace, err := dbColumns(ctx, tx, "workspaces")
	if err != nil {
		return nil, err
	}
	if !threads["id"] {
		return nil, errExtraFormat
	}
	q := almaHeaderSQL(threads, workspace) + " AND t.id=? COLLATE BINARY"
	if threads["workspace_id"] && workspace.has("id path") {
		q += " AND COALESCE(octet_length(w.path),0)<=32768"
	}
	for _, name := range []string{"metadata", "title", "model", "parent_thread_id"} {
		if threads[name] {
			q += " AND COALESCE(octet_length(t." + name + "),0)<=2097152"
		}
	}
	rows, err := tx.QueryContext(ctx, q+" LIMIT 2", session)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var id, title, model, raw, parent, dir string
	if !rows.Next() || rows.Scan(&id, &title, &model, &raw, &parent, &dir) != nil || rows.Next() || rows.Err() != nil || id != session {
		return nil, errGrant
	}
	actual := almaWorkspace(root, dir)
	if actual == "" || projectpath.IsEphemeralPath(actual) {
		actual = store.HistoryUnassigned
	}
	if actual != project {
		return nil, errGrant
	}
	meta, err := almaMeta(raw)
	if err != nil || almaHidden(meta) {
		return nil, errGrant
	}
	thread, err := newAlmaThread(id, title, model, parent, meta)
	if err != nil || thread.background {
		return nil, errGrant
	}
	return thread, nil
}

func (t *toolTally) almaTools(ctx context.Context, tx *sql.Tx, session, project, root string) error {
	thread, err := almaToolThread(ctx, tx, session, project, root)
	if err != nil {
		return err
	}
	fields, err := dbColumns(ctx, tx, "chat_messages")
	if err != nil {
		return err
	}
	if !fields.has("id thread_id message") {
		return errExtraFormat
	}
	meta := "COALESCE(" + fields.column("m", "metadata", "NULL") + ",'')"
	q := `SELECT CASE WHEN octet_length(m.id)<=8192 THEN m.id END,
		CASE WHEN octet_length(m.message)<=2097152 THEN m.message END,
		CASE WHEN octet_length(` + meta + `)<=2097152 THEN ` + meta + ` END
		FROM chat_messages m WHERE m.thread_id=? COLLATE BINARY AND ` + almaVisible(fields, "m")
	args := []any{session}
	// Discard superseded answers before retrieving their bodies. Older
	// schemas use bare IDs, current ones prefix them with the thread ID.
	if len(thread.active) > 0 {
		keys, err := json.Marshal(thread.active)
		if err != nil {
			return err
		}
		prefix := session + "--"
		q += ` AND (CASE WHEN substr(m.id,1,length(?))=? COLLATE BINARY
			THEN substr(m.id,length(?)+1) ELSE m.id END) IN (SELECT key FROM json_each(?))`
		args = append(args, prefix, prefix, prefix, string(keys))
	}
	rows, err := tx.QueryContext(ctx, q+" LIMIT 16385", args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id sql.NullString
		var body []byte
		var raw sql.NullString
		if err := rows.Scan(&id, &body, &raw); err != nil {
			return err
		}
		if !t.allowDBRow(len(body) + len(id.String) + len(raw.String)) {
			break
		}
		if !id.Valid || !almaID(thread.messageID(id.String)) {
			t.partial = true
			continue
		}
		if _, ok := thread.active[thread.messageID(id.String)]; len(thread.active) > 0 && !ok {
			continue
		}
		if !raw.Valid || len(body) == 0 {
			t.partial = true
			continue
		}
		info, err := almaMeta(raw.String)
		if err != nil {
			t.partial = true
			continue
		}
		if almaHidden(info) {
			continue
		}
		msg, err := almaMeta(body)
		if err != nil {
			t.partial = true
			continue
		}
		inner, _ := msg["metadata"].(map[string]any)
		if msg["role"] != "assistant" || almaHidden(msg) || almaHidden(inner) || msg["model_only"] == true {
			continue
		}
		if tid, ok := msg["threadId"]; ok && tid != session {
			continue
		}
		// The only surviving copy of a fork prefix is history-only too.
		// Never attribute a parent's tools to this branch.
		if thread.parent != "" && (info["slotId"] != nil || inner["slotId"] != nil) {
			continue
		}
		parts, _ := msg["parts"].([]any)
		for _, item := range parts {
			part, _ := item.(map[string]any)
			if almaHidden(part) || part["model_only"] == true {
				continue
			}
			kind := transcriptString(part, "type")
			fallback, static := strings.CutPrefix(kind, "tool-")
			if !static && kind != "dynamic-tool" {
				continue
			}
			name := transcriptString(part, "toolName")
			if name == "" && static {
				name = fallback
			}
			call := transcriptString(part, "toolCallId")
			if len(name) > 1024 || len(call) > 256 || name == "" || call == "" {
				t.partial = true
				continue
			}
			t.add(strings.Clone(call), name)
			// An argument or partial input is not evidence of execution.
			switch part["state"] {
			case "output-available":
				t.resolve(call, toolSuccess)
			case "output-error":
				t.resolve(call, toolFailure)
			}
		}
	}
	return rows.Err()
}
