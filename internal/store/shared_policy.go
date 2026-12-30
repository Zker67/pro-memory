package store

import (
	"context"
	"database/sql"
	"errors"
)

// Policy is local to the library. Neither opening the database (including
// hooks) nor a read-only query installs the optional review tables.
const sharedPolicySchema = `CREATE TABLE IF NOT EXISTS shared_policy (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1), enabled INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS shared_grants (
 id TEXT PRIMARY KEY, agent TEXT NOT NULL, path TEXT NOT NULL, project_key TEXT NOT NULL,
 UNIQUE(agent,path,project_key)
);`

type SharedGrant struct {
	WriteEpoch                  string
	Writable                    bool
	ID, Agent, Path, ProjectKey string
}

func (s *Store) SharedSettings(ctx context.Context, projectKey string) (bool, []SharedGrant, error) {
	return s.NativeSettings(ctx, projectKey, "project")
}

func (s *Store) SetSharedEnabled(ctx context.Context, enabled bool) error {
	if _, err := s.db.ExecContext(ctx, sharedPolicySchema); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO shared_policy VALUES(1,?) ON CONFLICT(singleton) DO UPDATE SET enabled=excluded.enabled`, enabled)
	return err
}

// A repeated grant keeps its original ID. Revocation followed by a fresh
// grant never revives an earlier reference, even for the same path.
func (s *Store) PutSharedGrant(ctx context.Context, g SharedGrant) (SharedGrant, error) {
	tx, err := s.nativeSourceTx(ctx)
	if err != nil {
		return SharedGrant{}, err
	}
	defer tx.Rollback()
	if err = saveGrant(ctx, tx, &g); err != nil {
		return SharedGrant{}, err
	}
	return g, tx.Commit()
}

func (s *Store) RemoveSharedGrant(ctx context.Context, id, projectKey string) error {
	tx, err := s.nativeSourceTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var g SharedGrant
	err = tx.QueryRowContext(ctx, `SELECT id, agent, path, project_key FROM shared_grants WHERE id=? AND project_key IN ('',?)`, id, projectKey).Scan(&g.ID, &g.Agent, &g.Path, &g.ProjectKey)
	if err != nil {
		return err
	}
	if err = hideNativeTx(ctx, tx, g); err != nil {
		return err
	}
	return tx.Commit()
}

// Approval compares the same row shape used by the authorized reader.
// A history -> pending transition must not invalidate an unchanged quote.
const sharedPromptSQL = `SELECT uid,host,root,session,` + historyProject + `,revision,body FROM native_messages WHERE id=? AND ` + historyVisible

func readSharedPrompt(row *sql.Row) (body, version string, err error) {
	var uid, host, root, session, dir string
	var revision int64
	if err = row.Scan(&uid, &host, &root, &session, &dir, &revision, &body); err != nil {
		return "", "", err
	}
	return body, sharedDigest(uid, host, root, session, dir, revision, body), nil
}

// AgentPrompt reads the authorized user's exact message and its version in
// one statement. Resolving the reference never grants any adjacent turns.
func (s *Store) AgentPrompt(ctx context.Context, roots map[string]string, t HistoryThread, id int64) (string, string, error) {
	if !isAgentProjection(roots, t) {
		return "", "", ErrHistoryUnavailable
	}
	return readSharedPrompt(s.db.QueryRowContext(ctx, sharedPromptSQL+" AND "+ownQuestion("")+
		" AND host=? AND root=? AND session=? AND "+historyProject+"=?", id, t.Host, t.root, t.Session, t.projectFilter))
}

func checkSharedPolicyTx(tx *sql.Tx, p SharedProposal) error {
	var ok bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM shared_policy WHERE singleton=1 AND enabled=1)
 AND (?='' OR EXISTS(SELECT 1 FROM shared_grants WHERE id=? AND agent=? AND project_key IN ('',?)))`,
		p.NativeGrant, p.NativeGrant, p.Agent, p.ProjectKey).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrSharedUnavailable
	}
	if p.MessageID != 0 {
		_, version, err := readSharedPrompt(tx.QueryRow(sharedPromptSQL+" AND "+ownQuestion(""), p.MessageID))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrSharedUnavailable
		}
		if err != nil {
			return err
		}
		if version != p.SourceVersion {
			return ErrSharedConflict
		}
	}
	return nil
}
