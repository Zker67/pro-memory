package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

// Alma edits and moves a thread without changing its message IDs. The local
// database owns its current text and workspace, even when a longer or older
// exported copy arrived first. A completed claim remains consumed.
const almaPrimaryUpdate = `ON CONFLICT(uid) DO UPDATE SET
 ts=excluded.ts, cwd=excluded.cwd, body=excluded.body, body_source=excluded.body_source,
 subagent=excluded.subagent, owner=excluded.owner,
 status=CASE WHEN status IN ('queued','filtered') THEN status ELSE excluded.status END,
 revised_at=CASE WHEN body<>excluded.body THEN unixepoch() ELSE revised_at END,
 revision=revision+1
 WHERE status<>'cleared' AND (body_source<>excluded.body_source OR body<>excluded.body OR ts<>excluded.ts
 OR cwd<>excluded.cwd OR subagent<>excluded.subagent OR owner<>excluded.owner
 OR (status NOT IN ('queued','filtered') AND status<>excluded.status))`

// An Alma header describes one source and workspace. Check the previous
// binding before the first chunk can move a turn or introduce a new UID.
// Missing fields may still supplement a header within the same binding.
func invalidateAlmaHeaders(ctx context.Context, tx *sql.Tx, file string, batch []NativeMessage) error {
	type binding struct{ root, session, cwd string }
	seen := make(map[binding]bool)
	var args []any
	for _, m := range batch {
		key := binding{m.Root, m.Session, m.CWD}
		if !seen[key] {
			seen[key] = true
			args = append(args, key.root, key.session, key.cwd)
		}
	}
	values := strings.TrimSuffix(strings.Repeat("(?,?,?),", len(seen)), ",")
	// An inactive turn from a previous workspace is not evidence of a
	// current binding, including when a private thread becomes public again.
	changed := `WITH incoming(root,sid,cwd) AS (VALUES ` + values + `)
 SELECT 'alma',i.root,i.sid FROM incoming i WHERE NOT EXISTS (
 SELECT 1 FROM native_messages m INDEXED BY native_sessions
 CROSS JOIN native_origins o ON o.message_row=m.id AND o.file_key=m.body_source
 WHERE m.host='alma' AND m.root=i.root AND m.session=i.sid AND m.body_source=?
 AND m.cwd=i.cwd AND m.status<>'withdrawn' AND o.hidden=0)`
	return deleteHistoryHeaders(ctx, tx, changed, append(args, file)...)
}

// Only source-owned headers expire. User flags, transcript identities and
// delivery receipts stay attached to the same thread. Older libraries may
// never have recorded a parent relationship.
func deleteHistoryHeaders(ctx context.Context, tx *sql.Tx, changed string, args ...any) error {
	where := " WHERE (host,root,session) IN (" + changed + ")"
	if _, err := tx.ExecContext(ctx, "DELETE FROM history_metadata"+where, args...); err != nil {
		return err
	}
	var parents bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='history_parents')`).Scan(&parents); err != nil || !parents {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM history_parents"+where, args...)
	return err
}

// SaveAlmaMetadata binds display fields to the parser's committed revision.
// A delayed export can still have its original checkpoint after the real
// database took ownership, so also check the session's visible origin and
// reject exports once a database turn exists (including a partial import).
func (s *Store) SaveAlmaMetadata(ctx context.Context, root string, file NativeFile, rows []SessionMetadata) error {
	if file.Key == "" || file.Revision <= 0 {
		return ErrHistoryUnavailable
	}
	captured := `EXISTS (SELECT 1 FROM native_files WHERE file_key=? AND revision=?
 AND failed=0 AND stamp<>'partial' AND (relative_path='chat_threads.db' COLLATE NOCASE)=?)
 AND EXISTS (SELECT 1 FROM native_messages m INDEXED BY native_sessions
 CROSS JOIN native_origins o ON o.message_row=m.id
 WHERE m.host='alma' AND m.root=? AND m.session=input.sid AND m.status<>'withdrawn'
 AND o.file_key=? AND o.hidden=0)`
	primary := strings.EqualFold(file.RelativePath, "chat_threads.db")
	binds := []any{file.Key, file.Revision, primary, root, file.Key}
	if !primary {
		captured += ` AND NOT EXISTS (
 SELECT 1 FROM native_messages m INDEXED BY native_sessions
 CROSS JOIN native_origins o ON o.message_row=m.id
 JOIN native_files f ON f.file_key=o.file_key
 WHERE m.host='alma' AND m.root=? AND m.session=input.sid
 AND f.relative_path='chat_threads.db' COLLATE NOCASE)`
		binds = append(binds, root)
	}
	return s.saveHistoryMetadata(ctx, "alma", root, rows, captured, binds)
}

// The source may be deleted or switched between parsing a backup and its
// commit. Retain native ownership for that whole thread, including turns
// missing from the latest active path. Column 3 is root and 4 is session.
func almaExportInput(values string) string {
	return `SELECT * FROM (VALUES ` + values + `) AS v WHERE NOT EXISTS (
 SELECT 1 FROM native_messages m INDEXED BY native_sessions
 JOIN native_origins o ON o.message_row=m.id
 JOIN native_files f ON f.file_key=o.file_key
 WHERE m.host='alma' AND m.session=v.column4 AND m.root=v.column3
 AND f.relative_path='chat_threads.db' COLLATE NOCASE)`
}

// CommitNative also adds origins for unchanged UIDs. A filtered export
// must not acquire a second visible origin for an existing native turn.
const almaExportOriginFilter = ` AND NOT EXISTS (
 SELECT 1 FROM native_origins o JOIN native_files f ON f.file_key=o.file_key
 WHERE o.message_row=native_messages.id AND f.relative_path='chat_threads.db' COLLATE NOCASE)`

// A database can appear after an export was indexed. Transfer only the
// duplicate origin links to it. Its complete snapshot will then hide every
// previously imported inactive turn, even if the thread is now private.
// Never copy the private ID list into the durable checkpoint.
func claimAlmaOrigins(ctx context.Context, tx *sql.Tx, f NativeFile) error {
	if len(f.AlmaSessions) > 0 {
		ids, err := json.Marshal(f.AlmaSessions)
		if err != nil {
			return err
		}
		// An exported child may have been indexed while the parent was
		// missing. When that parent appears, including as a private thread,
		// withdraw its copied prefix even if the backup file did not change.
		// The child's own messages continue to belong to the export.
		if _, err = tx.ExecContext(ctx, `UPDATE native_origins SET hidden=1
 WHERE file_key<>? AND hidden=0 AND message_row IN (
 SELECT id FROM native_messages WHERE host='alma' AND root=? AND owner<>''
 AND owner IN (SELECT value FROM json_each(?)))`, f.Key, f.AlmaRoot, string(ids)); err != nil {
			return err
		}
		claimed, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO native_origins(file_key,message_row,hidden)
 SELECT ?,m.id,1 FROM native_messages m INDEXED BY native_sessions
 WHERE m.host='alma' AND m.root=? AND m.session IN (SELECT value FROM json_each(?))
 AND NOT EXISTS (SELECT 1 FROM native_origins o WHERE o.file_key=? AND o.message_row=m.id)`,
			f.Key, f.AlmaRoot, string(ids), f.Key)
		if err != nil {
			return err
		}
		// A private or empty database thread has no incoming batch. Invalidate
		// its former export header while both origin links are still present.
		n, err := claimed.RowsAffected()
		if err != nil {
			return err
		}
		if n > 0 {
			if err := deleteHistoryHeaders(ctx, tx, `SELECT m.host,m.root,m.session FROM native_origins o
 JOIN native_messages m ON m.id=o.message_row
 WHERE o.file_key=? AND m.host='alma' AND m.root=? AND m.body_source<>?
 AND EXISTS (SELECT 1 FROM native_origins e WHERE e.message_row=m.id AND e.file_key<>?)`,
				f.Key, f.AlmaRoot, f.Key, f.Key); err != nil {
				return err
			}
		}
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM native_origins WHERE file_key<>?
 AND message_row IN (SELECT message_row FROM native_origins WHERE file_key=?)`, f.Key, f.Key)
	return err
}

func clearHiddenAlmaWorkspaces(ctx context.Context, tx *sql.Tx, file string) error {
	_, err := tx.ExecContext(ctx, `UPDATE native_messages SET cwd='', revision=revision+1
 WHERE id IN (SELECT message_row FROM native_origins WHERE file_key=? AND hidden=1) AND cwd<>''`, file)
	return err
}
