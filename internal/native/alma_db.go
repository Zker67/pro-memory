package native

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"

	"github.com/Zker67/pro-memory/internal/redact"
)

// Only add names from this fixed allowlist. Older Alma versions omit several
// of these columns. The unrelated provider and account tables are never read.
func almaVisible(fields dbFields, alias string) string {
	where := "1"
	for _, col := range []string{"is_incognito", "is_deleted", "hidden", "is_hidden", "deleted", "deleted_at", "parent_tool_call_id"} {
		if fields[col] {
			where += " AND COALESCE(" + alias + "." + col + ",'') IN ('',0,'0')"
		}
	}
	return where
}

type almaThreadIDsKey struct{}

// Probe only IDs, never titles or bodies, for threads that cannot be
// imported. A backup may contain an older, formerly public copy of one.
func almaThreadIDs(ctx context.Context, tx *sql.Tx) ([]string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id FROM chat_threads")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if almaID(id) {
			ids = append(ids, id)
		}
	}
	return ids, rows.Err()
}

func almaHeaderSQL(threads, workspace dbFields) string {
	join, cwd := "", "''"
	if threads["workspace_id"] && workspace.has("id path") {
		join = " LEFT JOIN workspaces w ON w.id=t.workspace_id"
		for _, name := range []string{"is_session", "is_temporary", "remote_host_id"} {
			if workspace[name] {
				join += " AND COALESCE(w." + name + ",'') IN ('',0,'0')"
			}
		}
		cwd = "COALESCE(w.path,'')"
	}
	col := func(name string) string { return "COALESCE(" + threads.column("t", name, "NULL") + ",'')" }
	return "SELECT t.id," + col("title") + "," + col("model") + "," + col("metadata") + "," + col("parent_thread_id") + "," + cwd +
		" FROM chat_threads t" + join + " WHERE " + almaVisible(threads, "t")
}

func almaWorkspace(root, dir string) string {
	if filepath.IsAbs(dir) && !strings.HasPrefix(filepath.ToSlash(dir), "//") && !within(root, dir) {
		return redact.Sanitize(filepath.Clean(dir))
	}
	return ""
}

func almaDatabase(ctx context.Context, tx *sql.Tx, root string, emit func(Record) error) error {
	threads, err := dbColumns(ctx, tx, "chat_threads")
	if err != nil {
		return err
	}
	messages, err := dbColumns(ctx, tx, "chat_messages")
	if err != nil {
		return err
	}
	if !threads["id"] || !messages.has("thread_id id message") {
		return errExtraFormat
	}
	ids, err := almaThreadIDs(ctx, tx)
	if err != nil {
		return err
	}
	if snapshot, _ := ctx.Value(almaThreadIDsKey{}).(*[]string); snapshot != nil {
		*snapshot = ids
	}
	workspace, err := dbColumns(ctx, tx, "workspaces")
	if err != nil {
		return err
	}
	q := almaHeaderSQL(threads, workspace)
	rows, err := tx.QueryContext(ctx, q)
	if err != nil {
		return err
	}
	defer rows.Close()
	// A private parent remains authoritative for the inherited prefix.
	// Keep its ID only. A nil header cannot emit metadata or a message.
	headers := make(map[string]*almaThread, len(ids))
	for _, id := range ids {
		headers[id] = nil
	}
	for rows.Next() {
		var id, title, model, raw, parent, dir string
		if err := rows.Scan(&id, &title, &model, &raw, &parent, &dir); err != nil {
			return err
		}
		meta, err := almaMeta(raw)
		if err != nil {
			return err
		}
		if almaHidden(meta) {
			continue
		}
		t, err := newAlmaThread(id, title, model, parent, meta)
		if err != nil {
			return err
		}
		t.cwd = almaWorkspace(root, dir)
		headers[id] = t
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(headers) == 0 {
		return nil
	}
	return almaMessages(ctx, tx, threads, messages, headers, emit)
}

// Read in a single pass so a profile without a thread_id index does not
// incur one full message scan per thread. Buffer only one active branch.
func almaMessages(ctx context.Context, tx *sql.Tx, threads, messages dbFields, headers map[string]*almaThread, emit func(Record) error) error {
	usage, err := dbColumns(ctx, tx, "usage_records")
	if err != nil {
		return err
	}
	join, tokens := "", "0"
	if extensionMetadataEnabled(ctx) && usage.has("thread_id message_id total_tokens") {
		join = " LEFT JOIN (SELECT thread_id,message_id,SUM(total_tokens) AS tokens FROM usage_records GROUP BY thread_id,message_id) u" +
			" ON u.thread_id=m.thread_id AND u.message_id=m.id"
		tokens = "COALESCE(u.tokens,0)"
	}
	stamp := "COALESCE(" + messages.column("m", "timestamp", "NULL") + "," + messages.column("m", "created_at", "NULL") + ",'')"
	meta := "COALESCE(" + messages.column("m", "metadata", "NULL") + ",'')"
	q := "SELECT m.thread_id,m.id,m.message," + meta + "," + stamp + "," + tokens +
		" FROM chat_messages m JOIN chat_threads t ON t.id=m.thread_id" + join +
		" WHERE " + almaVisible(threads, "t") + " AND " + almaVisible(messages, "m") +
		" ORDER BY m.thread_id," + stamp + ",m.rowid"
	rows, err := tx.QueryContext(ctx, q)
	if err != nil {
		return err
	}
	defer rows.Close()
	var thread *almaThread
	flush := func() error {
		if thread == nil {
			return nil
		}
		parent, known := headers[thread.parent]
		err := thread.deliver(ctx, almaParent{present: known, visible: parent != nil}, emit)
		thread.turns = nil
		thread.active = nil
		return err
	}
	for rows.Next() {
		var sid, id, raw string
		var body []byte
		var stamp any
		var tokens int64
		if err := rows.Scan(&sid, &id, &body, &raw, &stamp, &tokens); err != nil {
			return err
		}
		next := headers[sid]
		if next == nil {
			continue
		}
		if thread != next {
			if err := flush(); err != nil {
				return err
			}
			thread = next
		}
		if len(thread.active) > 0 {
			if _, ok := thread.active[thread.messageID(id)]; !ok {
				continue
			}
		}
		msg, err := almaMeta(body)
		if err != nil {
			return err
		}
		info, err := almaMeta(raw)
		if err != nil {
			return err
		}
		if err := thread.add(id, almaStamp(stamp), tokens, msg, info); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return flush()
}
