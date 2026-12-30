package store

import (
	"context"
	"database/sql"
)

type historyKey struct{ host, session, dir string }
type fileEvidence struct{ archived, incomplete bool }

// Scan the small file inventory once per request, not once per host or once
// per message. Only archive files and known failures touch the origin index.
// Copies of a message shadow a failed source if a healthy one is still visible.
func historyEvidence(ctx context.Context, tx *sql.Tx, roots map[string]string, f HistoryFilter, byDirectory bool) (map[historyKey]fileEvidence, error) {
	scope, args := nativeScope(historyGrants(roots, f.Host))
	if f.Project != "" {
		scope += " AND " + historyProject + "=?"
		args = append(args, f.Project)
	}
	dir := "''"
	if byDirectory {
		dir = historyProject
	}
	rows, err := tx.QueryContext(ctx, `WITH candidates AS (
 SELECT file_key, instr('/'||lower(replace(relative_path,'\','/'))||'/','/archived_sessions/')>0 archived,
     (stamp='partial' OR failed=1) fault FROM native_files
)
SELECT m.host,m.session,`+dir+` AS scoped_dir,max(f.archived),
 max(CASE WHEN f.fault THEN NOT EXISTS (
 SELECT 1 FROM native_origins v JOIN native_files g ON g.file_key=v.file_key
 WHERE v.message_row=m.id AND v.hidden=0 AND g.stamp<>'partial' AND g.failed=0)
 ELSE 0 END)
FROM candidates f
 CROSS JOIN native_origins o ON o.file_key=f.file_key AND o.hidden=0
 CROSS JOIN native_messages m ON m.id=o.message_row
WHERE (f.archived OR f.fault) AND m.status<>'withdrawn' AND m.role IN ('user','assistant') AND `+scope+`
GROUP BY m.host,m.session,scoped_dir`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[historyKey]fileEvidence{}
	for rows.Next() {
		var key historyKey
		var file fileEvidence
		if err := rows.Scan(&key.host, &key.session, &key.dir, &file.archived, &file.incomplete); err != nil {
			return nil, err
		}
		out[key] = file
	}
	return out, rows.Err()
}
