package store

import (
	"context"
	"path"

	"github.com/Zker67/pro-memory/internal/project"
)

// Old Hooks did not record an account. Walk distinct host keys by index
// seeks, then probe only the relevant session's five-second window per slot.
const legacyCandidates = `WITH RECURSIVE slots(host) AS (
 SELECT min(host) FROM native_messages
 UNION ALL SELECT (SELECT min(host) FROM native_messages WHERE host>s.host) FROM slots s WHERE s.host IS NOT NULL
)
SELECT c.id,c.project_key,coalesce(nullif(c.project_root,''),p.root,''),m.uid,m.cwd
 FROM slots s CROSS JOIN capture_queue c CROSS JOIN native_messages m INDEXED BY native_sessions
 LEFT JOIN projects p ON p.project_key=c.project_key
 WHERE c.processed=0 AND c.host<>'' AND c.session_id<>''
 AND (s.host=c.host OR substr(s.host,1,instr(s.host,'@')-1)=c.host)
 AND m.host=s.host AND m.session=c.session_id AND m.ts BETWEEN c.created_at-5 AND c.created_at+5
 AND m.role=c.role AND m.body=c.text AND m.status NOT IN ('cleared','withdrawn')
 AND m.id NOT IN (` + hiddenNativeRows + `)`

func legacyProjectMatches(key, root, cwd string, registered map[string]bool) bool {
	if root == "" && key == "" {
		return true // Pre-project Hooks still require a unique match across all projects.
	}
	if cwd == "" {
		return false
	}
	if root == "" {
		return project.FromRoot(cwd).Key == key
	}
	root, cwd = project.RootID(root), project.RootID(cwd)
	if root == cwd {
		return root != ""
	}
	if !project.IsSubPath(root, cwd) {
		return false
	}
	// A directory below a hub can itself belong to a registered project.
	// Avoid filesystem probes of historical or no-longer-mounted paths.
	for dir := cwd; dir != root; dir = path.Dir(dir) {
		if registered[dir] || path.Dir(dir) == dir {
			return false
		}
	}
	return true
}

// LinkLegacy updates review metadata only. A later scan can reveal a second
// account or another matching turn, invalidating a previously unique pair.
func (s *Store) LinkLegacy(ctx context.Context) error {
	var pending bool
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM capture_queue WHERE processed=0)").Scan(&pending); err != nil || !pending {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	projects, err := tx.QueryContext(ctx, "SELECT root FROM projects WHERE root<>''")
	if err != nil {
		return err
	}
	defer projects.Close()
	registered := make(map[string]bool)
	for projects.Next() {
		var root string
		if err := projects.Scan(&root); err != nil {
			return err
		}
		registered[project.RootID(root)] = true
	}
	if err := projects.Err(); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, legacyCandidates)
	if err != nil {
		return err
	}
	defer rows.Close()
	pairs := make(map[int64]string)
	count := make(map[string]int)
	for rows.Next() {
		var id int64
		var key, root, uid, cwd string
		if err := rows.Scan(&id, &key, &root, &uid, &cwd); err != nil {
			return err
		}
		if legacyProjectMatches(key, root, cwd, registered) {
			count[uid]++
			if _, seen := pairs[id]; seen {
				uid = ""
			}
			pairs[id] = uid
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for id, uid := range pairs {
		if uid == "" || count[uid] != 1 {
			delete(pairs, id)
		}
	}
	links, err := tx.QueryContext(ctx, `SELECT capture_id,uid FROM native_legacy JOIN capture_queue ON id=capture_id WHERE processed=0`)
	if err != nil {
		return err
	}
	defer links.Close()
	var stale []int64
	for links.Next() {
		var id int64
		var uid string
		if err := links.Scan(&id, &uid); err != nil {
			return err
		}
		if pairs[id] == uid {
			delete(pairs, id)
		} else {
			stale = append(stale, id)
		}
	}
	if err := links.Err(); err != nil {
		return err
	}
	for _, id := range stale {
		if _, err := tx.ExecContext(ctx, "DELETE FROM native_legacy WHERE capture_id=?", id); err != nil {
			return err
		}
	}
	for id, uid := range pairs {
		if _, err := tx.ExecContext(ctx, "INSERT INTO native_legacy(capture_id,uid) VALUES(?,?) ON CONFLICT(uid) DO NOTHING", id, uid); err != nil {
			return err
		}
	}
	return tx.Commit()
}
