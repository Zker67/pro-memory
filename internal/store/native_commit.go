package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/Zker67/pro-memory/internal/redact"
)

// CommitNative is an optimistic claim. A concurrent reader can parse the same
// bytes but cannot publish stale data or advance a newer checkpoint.
func (s *Store) CommitNative(ctx context.Context, f NativeFile, batch []NativeMessage) (int, int64, error) {
	// Marshal and redact before acquiring the writer. Use one statement
	// per table rather than parsing and executing two statements per message.
	args := make([]any, 0, len(batch)*16)
	origins := make([]any, 1, len(batch)+1)
	origins[0] = f.Key
	for _, m := range batch {
		files, err := json.Marshal(m.Files)
		if err != nil {
			return 0, 0, err
		}
		args = append(args, m.UID, m.Host, m.Root, m.Session, m.TS, m.CWD, m.Role, redact.Sanitize(m.Body), m.Subagent, m.MessageID, m.Parent, m.Branch, m.Owner, string(files), m.Status, f.Key)
		origins = append(origins, m.UID)
	}
	var snapshot []byte
	if f.SnapshotUIDs != nil && f.Stamp != "partial" {
		var err error
		snapshot, err = json.Marshal(f.SnapshotUIDs)
		if err != nil {
			return 0, 0, err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO native_files(file_key,relative_path,stamp,offset,state,anchor,revision) VALUES(?,?,?,?,?,?,1)
 ON CONFLICT(file_key) DO UPDATE SET relative_path=excluded.relative_path,stamp=excluded.stamp,offset=excluded.offset,state=excluded.state,
 anchor=excluded.anchor,revision=revision+1,failed=0 WHERE revision=?`, f.Key, redact.Sanitize(f.RelativePath), f.Stamp, f.Offset, f.State, f.Anchor, f.Revision)
	if err != nil {
		return 0, 0, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return 0, 0, ErrNativeConflict
	}

	add, latest := 0, int64(0)
	if len(batch) > 0 {
		if batch[0].Host == "alma" && strings.EqualFold(f.RelativePath, "chat_threads.db") {
			if err := invalidateAlmaHeaders(ctx, tx, f.Key, batch); err != nil {
				return 0, 0, err
			}
		}
		add, latest, err = writeNativeRows(ctx, tx, f, batch[0].Host, args, origins)
		if err != nil {
			return 0, 0, err
		}
	}
	if err := reconcileNativeFile(ctx, tx, f, snapshot); err != nil {
		return 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return add, latest, nil
}

// Keep parser-specific conflict rules out of checkpoint and transaction handling.
func nativeInsertSQL(f NativeFile, host string, n int) (string, string) {
	// Same-file edits may shorten a reply. A shorter mirrored copy must
	// not overwrite it. Workspace resolution only releases unowned rows.
	values := strings.TrimSuffix(strings.Repeat("(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?),", n), ",")
	const replaceBody = `(body!=excluded.body AND
		 (body_source=excluded.body_source OR length(excluded.body)>length(body)))`
	const recoverTime = `(host='cursor' AND ts=0 AND excluded.ts>0 AND status IN ('unassigned','history'))`
	const reparent = `(host IN ('factory','codex','finch','alma') AND body_source=excluded.body_source
         AND (owner<>excluded.owner OR subagent<>excluded.subagent OR parent<>excluded.parent))`
	// A Finch fork can publish its commit marker after the new suffix.
	// Only that verified suffix loses its inherited owner in this file.
	const reclassify = `(status='withdrawn' OR
         (host='finch' AND status='history' AND owner<>'' AND excluded.owner=''
          AND body_source=excluded.body_source AND excluded.status='pending') OR
         (status='pending' AND excluded.status='history' AND ` + reparent + `) OR
         ((host IN ('cursor','antigravity') OR host GLOB 'antigravity@*') AND status='pending' AND excluded.cwd<>cwd
          AND body_source=excluded.body_source) OR
		 (status='unassigned' AND excluded.status IN ('history','pending') AND excluded.cwd!=''))`
	conflict := `ON CONFLICT(uid) DO UPDATE SET
 ts=CASE WHEN ` + recoverTime + ` THEN excluded.ts ELSE ts END,
 body=CASE WHEN ` + replaceBody + ` THEN excluded.body ELSE body END,
 body_source=CASE WHEN ` + replaceBody + ` THEN excluded.body_source ELSE body_source END,
 owner=CASE WHEN ` + reparent + ` THEN excluded.owner ELSE owner END,
 parent=CASE WHEN ` + reparent + ` THEN excluded.parent ELSE parent END,
 subagent=CASE WHEN ` + reparent + ` THEN excluded.subagent ELSE subagent END,
 files=coalesce(nullif(excluded.files,'null'),files),
 revised_at=CASE WHEN ` + replaceBody + ` THEN unixepoch() ELSE revised_at END,
 cwd=CASE WHEN ` + reclassify + ` THEN excluded.cwd ELSE cwd END,
 status=CASE WHEN ` + reclassify + ` THEN excluded.status ELSE status END,
 revision=revision+1 WHERE status<>'cleared' AND (` + recoverTime + ` OR ` + replaceBody + ` OR ` + reclassify + ` OR ` + reparent + `
 OR (body=excluded.body AND excluded.files!='null' AND excluded.files!=files))`
	input := "VALUES " + values
	originFilter := ""
	if host == "alma" {
		if strings.EqualFold(f.RelativePath, "chat_threads.db") {
			conflict = almaPrimaryUpdate
		} else {
			input = almaExportInput(values)
			originFilter = almaExportOriginFilter
		}
	}

	return `INSERT INTO native_messages
 (uid,host,root,session,ts,cwd,role,body,subagent,message_id,parent,branch,owner,files,status,body_source)
 ` + input + " " + conflict + ` RETURNING revision,ts,status`, originFilter
}

func writeNativeRows(ctx context.Context, tx *sql.Tx, f NativeFile, host string, args, origins []any) (int, int64, error) {
	n := len(origins) - 1
	query, originFilter := nativeInsertSQL(f, host, n)
	add, latest := 0, int64(0)
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return 0, 0, err
	}
	for rows.Next() {
		var revision, ts int64
		var status string
		if err := rows.Scan(&revision, &ts, &status); err != nil {
			rows.Close()
			return 0, 0, err
		}
		if revision == 1 {
			add++
		}
		if status == "pending" {
			latest = max(latest, ts)
		}
	}
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}
	// Sequential row IDs keep both origin indexes append-friendly. Indexing
	// two random message hashes dirtied hundreds of WAL pages per chunk.
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO native_origins(file_key,message_row)
			SELECT ?,id FROM native_messages WHERE status<>'cleared' AND uid IN (`+placeholders(n)+`)`+originFilter, origins...); err != nil {
		return 0, 0, err
	}
	return add, latest, nil
}

func reconcileNativeFile(ctx context.Context, tx *sql.Tx, f NativeFile, snapshot []byte) error {
	// A retracted turn is invisible only when its last visible origin
	// retracts it. Ownership survives a later restore, including zero-fact jobs.
	if snapshot != nil {
		if f.AlmaRoot != "" {
			if err := claimAlmaOrigins(ctx, tx, f); err != nil {
				return err
			}
		}
		if err := reconcileVisibility(ctx, tx, f.Key, string(snapshot)); err != nil {
			return err
		}
	}
	if snapshot != nil && f.AlmaRoot != "" {
		if err := clearHiddenAlmaWorkspaces(ctx, tx, f.Key); err != nil {
			return err
		}
	}
	if f.KiroRoot != "" && f.KiroSession != "" && f.Stamp != "partial" {
		if err := reconcileKiro(ctx, tx, f.KiroRoot, f.KiroSession); err != nil {
			return err
		}
	}

	return nil
}
