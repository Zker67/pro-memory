package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/Zker67/pro-memory/internal/project"
)

// Only an explicit change creates this table. Restoring visibility removes
// the path and ID but keeps the generation, so previous citations stay dead.
const nativeVisibilitySchema = `CREATE TABLE IF NOT EXISTS native_source_visibility (
 source_key TEXT PRIMARY KEY, generation TEXT NOT NULL,
 hidden_id TEXT UNIQUE, agent TEXT, path TEXT, project_key TEXT
);`

func NativeSourceKey(g SharedGrant) string {
	// Hiding a shared instruction in one client hides its aliases as well.
	return sharedDigest("native-source", project.RootID(g.Path), g.ProjectKey)
}

func NativeSourceID(g SharedGrant, epoch string) string {
	return "na1_" + g.Agent + "_" + sharedDigest(NativeSourceKey(g), g.Agent, epoch)[:32]
}

func (s *Store) nativeVisibilityRows(ctx context.Context, query string) (*sql.Rows, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='native_source_visibility')`).Scan(&exists)
	if err != nil || !exists {
		return nil, err
	}
	return s.db.QueryContext(ctx, query)
}

// NativeProjectSelections is a negative filter for automatic personal
// locations. A legacy entry explicitly limited to one project must never
// silently become global when browsing from another project.
func (s *Store) NativeProjectSelections(ctx context.Context) (map[string]bool, error) {
	paths := map[string]bool{}
	var exists bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='shared_grants')`).Scan(&exists); err != nil || !exists {
		return paths, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT path FROM shared_grants WHERE project_key<>'' AND substr(id,1,4)<>'na1_'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, err
		}
		paths[project.RootID(path)] = true
	}
	return paths, rows.Err()
}

// NativeVisibility returns both columns from the same SQLite snapshot. A hide
// must never combine the previous visibility with the new generation.
func (s *Store) NativeVisibility(ctx context.Context) ([]SharedGrant, map[string]string, error) {
	hidden := []SharedGrant{}
	epochs := map[string]string{}
	rows, err := s.nativeVisibilityRows(ctx, `SELECT source_key,generation,COALESCE(hidden_id,''),COALESCE(agent,''),COALESCE(path,''),COALESCE(project_key,'')
 FROM native_source_visibility ORDER BY agent,project_key,hidden_id`)
	if err != nil || rows == nil {
		return hidden, epochs, err
	}
	defer rows.Close()
	for rows.Next() {
		var g SharedGrant
		var key, epoch string
		if err := rows.Scan(&key, &epoch, &g.ID, &g.Agent, &g.Path, &g.ProjectKey); err != nil {
			return nil, nil, err
		}
		if g.ID != "" {
			hidden = append(hidden, g)
		}
		epochs[key] = epoch
	}
	return hidden, epochs, rows.Err()
}

func (s *Store) HiddenNativeSources(ctx context.Context) ([]SharedGrant, error) {
	hidden, _, err := s.NativeVisibility(ctx)
	return hidden, err
}

func (s *Store) NativeSourceGenerations(ctx context.Context) (map[string]string, error) {
	_, epochs, err := s.NativeVisibility(ctx)
	return epochs, err
}

// Reserve the writer before checking existing grants, generations and
// registry membership. This also serializes a hide against a pending pin.
func (s *Store) nativeSourceTx(ctx context.Context) (*sql.Tx, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, sharedPolicySchema+nativeVisibilitySchema+"UPDATE shared_grants SET id=id WHERE 0"); err != nil {
		tx.Rollback()
		return nil, err
	}
	return tx, nil
}

func verifyNativeOwner(ctx context.Context, tx *sql.Tx, key string, current project.Identity) error {
	if key == "" {
		return nil
	}
	if key != current.Key || current.Root == "" || key == ScopeGlobal {
		return ErrSharedUnavailable
	}
	var root string
	err := tx.QueryRowContext(ctx, `SELECT root FROM projects WHERE project_key=? AND status='active'
 AND role IN ('project','hub') AND root<>''`, key).Scan(&root)
	if errors.Is(err, sql.ErrNoRows) || err == nil && project.RootID(root) != project.RootID(current.Root) {
		return ErrSharedUnavailable
	}
	return err
}

// The original grants table uses binary path comparison. Detect existing
// Windows aliases as well before accepting a discovery result.
func matchingNativeGrant(ctx context.Context, tx *sql.Tx, g SharedGrant) (SharedGrant, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id,path FROM shared_grants WHERE agent=? AND project_key=?", g.Agent, g.ProjectKey)
	if err != nil {
		return SharedGrant{}, err
	}
	defer rows.Close()
	var match SharedGrant
	path := project.RootID(g.Path)
	for rows.Next() {
		var id, candidate string
		if err := rows.Scan(&id, &candidate); err != nil {
			return SharedGrant{}, err
		}
		if project.RootID(candidate) == path {
			if match.ID != "" {
				return SharedGrant{}, ErrSharedConflict
			}
			match = SharedGrant{ID: id, Agent: g.Agent, ProjectKey: g.ProjectKey, Path: candidate}
		}
	}
	return match, rows.Err()
}

func checkNativeGeneration(ctx context.Context, tx *sql.Tx, g SharedGrant) error {
	if g.Path == "" || g.Agent == "" || g.ID == "" {
		return ErrSharedUnavailable
	}
	var epoch string
	var hidden bool
	err := tx.QueryRowContext(ctx, "SELECT generation, hidden_id IS NOT NULL FROM native_source_visibility WHERE source_key=?", NativeSourceKey(g)).Scan(&epoch, &hidden)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if hidden || g.ID != NativeSourceID(g, epoch) {
		return ErrSharedUnavailable
	}
	return nil
}

func (s *Store) HideNativeSource(ctx context.Context, g SharedGrant, current project.Identity) error {
	tx, err := s.nativeSourceTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := verifyNativeOwner(ctx, tx, g.ProjectKey, current); err != nil {
		return err
	}
	saved, err := matchingNativeGrant(ctx, tx, g)
	if err != nil {
		return err
	}
	if saved.ID != "" {
		if saved.ID != g.ID {
			return ErrSharedUnavailable
		}
	} else if err := checkNativeGeneration(ctx, tx, g); err != nil {
		return err
	}
	if err = hideNativeTx(ctx, tx, g); err != nil {
		return err
	}
	return tx.Commit()
}

func hideNativeTx(ctx context.Context, tx *sql.Tx, g SharedGrant) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM shared_grants WHERE id=? AND agent=? AND project_key=?", g.ID, g.Agent, g.ProjectKey); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO native_source_visibility(source_key,generation,hidden_id,agent,path,project_key)
 VALUES(?,hex(randomblob(16)),?,?,?,?)
 ON CONFLICT(source_key) DO UPDATE SET generation=excluded.generation,hidden_id=excluded.hidden_id,
 agent=excluded.agent,path=excluded.path,project_key=excluded.project_key`, NativeSourceKey(g), g.ID, g.Agent, g.Path, g.ProjectKey)
	return err
}

func (s *Store) RestoreNativeSource(ctx context.Context, id string, current project.Identity) error {
	tx, err := s.nativeSourceTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var key string
	err = tx.QueryRowContext(ctx, "SELECT project_key FROM native_source_visibility WHERE hidden_id=?", id).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrSharedUnavailable
	}
	if err != nil {
		return err
	}
	if err = verifyNativeOwner(ctx, tx, key, current); err != nil {
		return err
	}
	if err = clearNativeHidden(ctx, tx, id); err != nil {
		return err
	}
	return tx.Commit()
}

func clearNativeHidden(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `UPDATE native_source_visibility SET hidden_id=NULL,agent=NULL,path=NULL,project_key=NULL WHERE hidden_id=?`, id)
	return err
}

func (s *Store) PinNativeSource(ctx context.Context, g SharedGrant, current project.Identity) (SharedGrant, error) {
	tx, err := s.nativeSourceTx(ctx)
	if err != nil {
		return SharedGrant{}, err
	}
	defer tx.Rollback()
	if err = verifyNativeOwner(ctx, tx, g.ProjectKey, current); err != nil {
		return SharedGrant{}, err
	}
	saved, err := matchingNativeGrant(ctx, tx, g)
	if err != nil {
		return SharedGrant{}, err
	}
	if saved.ID != "" && saved.ID != g.ID {
		return SharedGrant{}, ErrSharedUnavailable
	}
	if saved.ID == "" || strings.HasPrefix(g.ID, "na1_") {
		if err = checkNativeGeneration(ctx, tx, g); err != nil {
			return SharedGrant{}, err
		}
	}
	if saved.ID == "" {
		saved = SharedGrant{ID: g.ID, Agent: g.Agent, Path: g.Path, ProjectKey: g.ProjectKey}
		if _, err = tx.ExecContext(ctx, "INSERT INTO shared_grants(id,agent,path,project_key) VALUES(?,?,?,?)", g.ID, g.Agent, g.Path, g.ProjectKey); err != nil {
			return SharedGrant{}, err
		}
	} else if err = nativeWriteState(ctx, tx, &saved); err != nil {
		return SharedGrant{}, err
	}
	if err := tx.Commit(); err != nil {
		return SharedGrant{}, err
	}
	return saved, nil
}
