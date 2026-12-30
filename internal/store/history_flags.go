package store

import (
	"context"
	"database/sql"
	"fmt"
)

// Presentation state belongs to a granted session, never to its delivery
// receipts. The scanner may refresh metadata without overwriting user flags.
const historySchema = `
CREATE TABLE IF NOT EXISTS history_flags (
 host TEXT NOT NULL DEFAULT '', root TEXT NOT NULL DEFAULT '', session TEXT NOT NULL DEFAULT '',
 favorite INTEGER NOT NULL DEFAULT 0, pinned INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(host,root,session)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS history_metadata (
 host TEXT NOT NULL DEFAULT '', root TEXT NOT NULL DEFAULT '', session TEXT NOT NULL DEFAULT '',
 title TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '', git_branch TEXT NOT NULL DEFAULT '',
 tokens INTEGER NOT NULL DEFAULT 0, source TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(host,root,session)
) WITHOUT ROWID;
`

func finishHistoryMigration(tx *sql.Tx) error {
	if _, err := tx.Exec(historySchema); err != nil {
		return err
	}
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version=%d", currentSchemaVersion)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) SetHistoryFlags(ctx context.Context, roots map[string]string, t HistoryThread, favorite, pinned bool) error {
	if t.root == "" || t.Session == "" || roots[t.Host] != t.root {
		return ErrHistoryUnavailable
	}
	selection, slots := historySelection(roots, t.Host, t.IncludeMirrors)
	args := []any{t.Host, t.root, t.Session, favorite, pinned, t.Host, t.root, t.Session}
	args = append(args, slots...)
	if t.projectFilter != "" {
		selection += " AND " + historyProject + "=?"
		args = append(args, t.projectFilter)
	}
	// Check mirror priority, visibility and the original grant in the same
	// statement as the upsert, even for selections from an older snapshot.
	res, err := s.db.ExecContext(ctx, `INSERT INTO history_flags(host,root,session,favorite,pinned)
 SELECT ?,?,?,?,? WHERE EXISTS(
 SELECT 1 FROM native_messages WHERE host=? AND root=? AND session=? AND `+historyVisible+selection+`)
 ON CONFLICT(host,root,session) DO UPDATE SET favorite=excluded.favorite,pinned=excluded.pinned`, args...)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrHistoryUnavailable
	}
	return err
}
