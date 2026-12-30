package store

import (
	"context"

	"github.com/Zker67/pro-memory/internal/project"
)

// Existing databases have read-only grants. Create the separate permission
// table only on an explicit local change. A re-grant receives a fresh ID.
const nativeWriteSchema = `CREATE TABLE IF NOT EXISTS native_write_access (
 grant_id TEXT PRIMARY KEY REFERENCES shared_grants(id) ON DELETE CASCADE, epoch TEXT NOT NULL
);
CREATE TRIGGER IF NOT EXISTS native_write_revoke AFTER DELETE ON shared_grants
BEGIN DELETE FROM native_write_access WHERE grant_id=old.id; END;`

func (s *Store) SetNativeWrite(ctx context.Context, g SharedGrant, writable bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, nativeWriteSchema); err != nil {
		return err
	}
	var allowed bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM shared_grants g
 WHERE g.id=? AND g.agent=? AND g.path=? AND g.project_key=? AND
 (?=0 OR g.project_key='' OR EXISTS(SELECT 1 FROM projects p WHERE p.project_key=g.project_key
 AND p.status='active' AND p.role IN ('project','hub'))))`, g.ID, g.Agent, g.Path, g.ProjectKey, writable).Scan(&allowed); err != nil {
		return err
	}
	if !allowed {
		return ErrSharedUnavailable
	}
	query := "DELETE FROM native_write_access WHERE grant_id=?"
	if writable {
		query = "INSERT OR IGNORE INTO native_write_access(grant_id,epoch) VALUES(?,hex(randomblob(16)))"
	}
	if _, err = tx.ExecContext(ctx, query, g.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// NativeSettings does not widen the project's active facts or history. The
// registry and grant rows are read in one snapshot. Foreign entries cannot
// convey their write privileges through a broader read.
func (s *Store) NativeSettings(ctx context.Context, key, scope string) (bool, []SharedGrant, error) {
	if scope != "project" && scope != "all" && scope != "realm" {
		return false, nil, ErrSharedUnavailable
	}
	var exists, writeTable bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='shared_grants'),
 EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='native_write_access')`).Scan(&exists, &writeTable)
	if err != nil || !exists {
		return false, nil, err
	}
	write := "''"
	if writeTable {
		write = "COALESCE((SELECT epoch FROM native_write_access w WHERE w.grant_id=g.id),'')"
	}
	rows, err := s.db.QueryContext(ctx, `SELECT COALESCE(p.enabled,0),COALESCE(g.id,''),COALESCE(g.agent,''),
 COALESCE(g.path,''),COALESCE(g.project_key,''),`+write+`, COALESCE(src.realm,''), COALESCE(dst.realm,'')
 FROM (SELECT 1) LEFT JOIN shared_policy p ON p.singleton=1
 LEFT JOIN projects src ON src.project_key=?1 AND src.status='active'
 LEFT JOIN shared_grants g ON g.project_key IN ('',?1) OR (?2!='project' AND (?2='all' OR src.project_key IS NOT NULL)
 AND EXISTS(SELECT 1 FROM projects r WHERE r.project_key=g.project_key AND r.status='active' AND r.root<>'' AND r.role IN ('project','hub')))
 LEFT JOIN projects dst ON dst.project_key=g.project_key
 ORDER BY g.agent,CASE WHEN g.project_key=?1 THEN 0 WHEN g.project_key='' THEN 1 ELSE 2 END,g.id`, key, scope)
	if err != nil {
		return false, nil, err
	}
	defer rows.Close()
	var enabled bool
	var grants []SharedGrant
	for rows.Next() {
		var g SharedGrant
		var from, to string
		if err = rows.Scan(&enabled, &g.ID, &g.Agent, &g.Path, &g.ProjectKey, &g.WriteEpoch, &from, &to); err != nil {
			return false, nil, err
		}
		if g.ID == "" {
			continue
		}
		if g.ProjectKey != "" && g.ProjectKey != key {
			if scope == "realm" && !AllowsCrossProjectRealm(from, to) {
				continue
			}
			g.WriteEpoch = ""
		}
		g.Writable = g.WriteEpoch != ""
		grants = append(grants, g)
	}
	return enabled, grants, rows.Err()
}

// Grant a set selected locally in a single transaction. Validation of the
// file formats happens before the transaction in the native adapter.
func (s *Store) PutNativeSelection(ctx context.Context, grants []SharedGrant, current project.Identity) ([]SharedGrant, error) {
	tx, err := s.nativeSourceTx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for i, g := range grants {
		if err = verifyNativeOwner(ctx, tx, g.ProjectKey, current); err != nil {
			return nil, err
		}
		if err = saveGrant(ctx, tx, &grants[i]); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return grants, nil
}

// GuardNativeEdit serializes the final file replacement with revocation
// and project changes. Acquire this short reservation only after staging and
// backup. It never commits a database change or retries the file operation.
func (s *Store) GuardNativeEdit(ctx context.Context, g SharedGrant, current project.Identity, apply func() error) error {
	if !g.Writable || g.WriteEpoch == "" {
		return ErrSharedUnavailable
	}
	return s.guardNativeEdit(ctx, g, current, apply, true)
}

// GuardLocalNativeEdit is reserved for an explicitly confirmed local action.
// It never enables persistent write access for clients or future operations.
func (s *Store) GuardLocalNativeEdit(ctx context.Context, g SharedGrant, current project.Identity, apply func() error) error {
	return s.guardNativeEdit(ctx, g, current, apply, false)
}

func (s *Store) guardNativeEdit(ctx context.Context, g SharedGrant, current project.Identity, apply func() error, requireWrite bool) error {
	if apply == nil || g.ID == "" || (g.ProjectKey != "" && g.ProjectKey != current.Key) {
		return ErrSharedUnavailable
	}
	c, err := s.db.Conn(ctx)
	if err != nil {
		return ErrSharedUnavailable
	}
	defer c.Close()
	if _, err = c.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return ErrSharedUnavailable
	}
	defer c.ExecContext(context.Background(), "ROLLBACK")
	var root string
	query := `SELECT COALESCE(p.root,'') FROM shared_grants g
 LEFT JOIN projects p ON p.project_key=g.project_key AND p.status='active' AND p.role IN ('project','hub')
 WHERE g.id=? AND g.agent=? AND g.path=? AND g.project_key=?`
	args := []any{g.ID, g.Agent, g.Path, g.ProjectKey}
	if requireWrite {
		query += " AND EXISTS(SELECT 1 FROM native_write_access w WHERE w.grant_id=g.id AND w.epoch=?)"
		args = append(args, g.WriteEpoch)
	}
	err = c.QueryRowContext(ctx, query, args...).Scan(&root)
	if err != nil || g.ProjectKey != "" && (root == "" || project.RootID(root) != project.RootID(current.Root)) {
		return ErrSharedUnavailable
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return apply()
}
