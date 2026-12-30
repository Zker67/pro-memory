package store

import (
	"context"
	"database/sql"
)

// File paths are relative to a grant and may have either Windows or Unix
// separators. No glob pattern is constructed from a client-provided ID.
const kiroMainLog = `(path='messages.jsonl' OR
 substr('/'||path,-length(session)-length('//messages.jsonl'))='/'||lower(session)||'/messages.jsonl')`
const kiroLegacyLog = `(substr('/'||path,-length(session)-length('/.jsonl'))='/'||lower(session)||'.jsonl')`

// Change only the visibility of v2 origins. A v3 snapshot can later become
// empty, so the prior pending/queued/filtered state must survive a switch.
func reconcileKiro(ctx context.Context, tx *sql.Tx, root, session string) error {
	if root == "" || session == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `WITH links AS MATERIALIZED (
 SELECT o.file_key,o.message_row,o.hidden,m.session,m.status,f.stamp,
        lower(replace(f.relative_path,char(92),'/')) path
 FROM native_messages m INDEXED BY native_sessions
 JOIN native_origins o ON o.message_row=m.id
 JOIN native_files f ON f.file_key=o.file_key
 WHERE m.host='kiro' AND m.session=? AND m.root=? AND m.subagent=0
   AND m.role IN ('user','assistant') AND m.body<>''
), current AS MATERIALIZED (
 SELECT EXISTS(SELECT 1 FROM links WHERE `+kiroMainLog+`
   AND hidden=0 AND status<>'withdrawn' AND stamp NOT IN ('','partial')) AS present
)
UPDATE native_origins AS dst SET hidden=current.present
 FROM links CROSS JOIN current
 WHERE dst.file_key=links.file_key AND dst.message_row=links.message_row
   AND links.hidden<>current.present AND `+kiroLegacyLog+`
   AND NOT `+kiroMainLog+` AND '/'||path NOT LIKE '%/sub-executions/%'`, session, root)
	return err
}

// Kiro rewrites event IDs during migration. Pair the nth occurrence of the
// same text within each source, role and project. Keep the test symmetric
// so restoring a v2 transcript cannot reclaim work already done in v3.
// Use the sparse retraction index once per statement. Unmigrated sessions
// never need to compare the contents of their previous turns.
const kiroMirror = ` AND (host<>'kiro' OR status<>'pending' OR subagent OR (root,session) NOT IN (
 SELECT q.root,q.session FROM (` + hiddenNativeRows + `) h CROSS JOIN native_messages q ON q.id=h.message_row
 WHERE q.host='kiro' AND q.status IN ('queued','filtered') AND q.subagent=0
) OR NOT EXISTS (
 SELECT 1 FROM native_messages p INDEXED BY native_sessions
 JOIN native_files pf ON pf.file_key=p.body_source
 JOIN native_files nf ON nf.file_key=native_messages.body_source
 WHERE p.host='kiro' AND p.root=native_messages.root AND p.session=native_messages.session
 AND p.subagent=0 AND p.role=native_messages.role AND p.cwd=native_messages.cwd
 AND p.status IN ('queued','filtered') AND p.id IN (` + hiddenNativeRows + `)
 AND p.body=native_messages.body
 AND (lower('/'||replace(pf.relative_path,char(92),'/')) LIKE '%/messages.jsonl')
  <> (lower('/'||replace(nf.relative_path,char(92),'/')) LIKE '%/messages.jsonl')
 AND (SELECT count(*) FROM native_messages x INDEXED BY native_sessions
  WHERE x.host='kiro' AND x.session=p.session AND x.root=p.root AND x.body_source=p.body_source
  AND x.role=p.role AND x.body=p.body AND x.id<p.id)
 = (SELECT count(*) FROM native_messages x INDEXED BY native_sessions
  WHERE x.host='kiro' AND x.session=native_messages.session AND x.root=native_messages.root
  AND x.body_source=native_messages.body_source AND x.role=native_messages.role
  AND x.body=native_messages.body AND x.id<native_messages.id)))`
