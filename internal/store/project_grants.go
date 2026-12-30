package store

import (
	"context"
	"database/sql"
	"strings"

	"github.com/Zker67/pro-memory/internal/project"
)

// A repeated local grant must report its existing write permission. Never
// copy caller-provided flags, nor return the internal confirmation epoch.
func saveGrant(ctx context.Context, tx *sql.Tx, g *SharedGrant) error {
	if g.ID == "" || g.Agent == "" || g.Path == "" || strings.HasPrefix(g.ID, "na1_") {
		return ErrSharedUnavailable
	}
	old, err := matchingNativeGrant(ctx, tx, *g)
	if err != nil {
		return err
	}
	if old.ID != "" {
		*g = old
		if err := nativeWriteState(ctx, tx, g); err != nil {
			return err
		}
		g.WriteEpoch = ""
		return nil
	}
	g.Writable, g.WriteEpoch = false, ""
	var hidden string
	err = tx.QueryRowContext(ctx, "SELECT hidden_id FROM native_source_visibility WHERE source_key=? AND hidden_id IS NOT NULL", NativeSourceKey(*g)).Scan(&hidden)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if hidden != "" {
		if hidden == g.ID {
			return ErrSharedUnavailable
		}
		if err := clearNativeHidden(ctx, tx, hidden); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO shared_grants(id,agent,path,project_key) VALUES(?,?,?,?)", g.ID, g.Agent, g.Path, g.ProjectKey)
	return err
}

func nativeWriteState(ctx context.Context, tx *sql.Tx, g *SharedGrant) error {
	var exists bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='native_write_access')").Scan(&exists); err != nil || !exists {
		return err
	}
	if err := tx.QueryRowContext(ctx, "SELECT COALESCE((SELECT epoch FROM native_write_access WHERE grant_id=?),'')", g.ID).Scan(&g.WriteEpoch); err != nil {
		return err
	}
	g.Writable = g.WriteEpoch != ""
	return nil
}

// Validate the registry inside the same transaction as the grants. A project
// moved to a different realm, archived or made read-only aborts the group.
func (s *Store) PutProjectGrants(ctx context.Context, grants []SharedGrant, roots map[string]string) ([]SharedGrant, error) {
	tx, err := s.nativeSourceTx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var realm string
	result := make([]SharedGrant, 0, len(grants))
	for i, g := range grants {
		var role, status, root, r string
		if err = tx.QueryRowContext(ctx, "SELECT role,status,root,realm FROM projects WHERE project_key=?", g.ProjectKey).Scan(&role, &status, &root, &r); err != nil {
			return nil, err
		}
		if i == 0 {
			realm = r
		}
		if root == "" || g.ProjectKey == "" || project.RootID(root) != project.RootID(roots[g.ProjectKey]) || status != project.StatusActive ||
			(role != project.RoleProject && role != project.RoleHub) || !AllowsCrossProjectRealm(realm, r) {
			return nil, ErrSharedUnavailable
		}
		if err = saveGrant(ctx, tx, &g); err != nil {
			return nil, err
		}
		result = append(result, g)
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return result, nil
}
