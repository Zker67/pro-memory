package store

import (
	"context"
	"database/sql"
)

const (
	historyStateOpen = "history-state\x00"
	historyIndexOpen = "history-index\x00"
)

// OpenHistoryReader only opens an existing read-only library. Authorization
// and reference checks run against live tables on every request.
func OpenHistoryReader(home, path string) (*Store, error) {
	return openExistingReadOnly(home, path)
}

// Admission covers the first schema read, never row processing or ranking.
func (s *Store) historyProjectRows(ctx context.Context) (*sql.Rows, error) {
	if s.db.Stats().OpenConnections == 0 {
		if release := historyOpenSlot(ctx, historyStateOpen, s.homeDir); release != nil {
			defer release()
		}
	}
	return s.db.QueryContext(ctx, `SELECT project_key,root,role,status,realm
 FROM projects WHERE root<>'' ORDER BY updated_at DESC,name ASC,project_key ASC`)
}

// HistoryProjects needs only the fields used by the visibility checks.
// Do not aggregate facts, fetch aliases or decode summaries for each result.
// Preserve registry order for older databases with duplicate workspace roots.
func (s *Store) HistoryProjects(ctx context.Context) ([]ProjectRecord, error) {
	rows, err := s.historyProjectRows(ctx)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var projects []ProjectRecord
	for rows.Next() {
		var p ProjectRecord
		if err = rows.Scan(&p.Key, &p.Root, &p.Role, &p.Status, &p.Realm); err != nil {
			return nil, err
		}
		projects = append(projects, p)
	}
	return projects, rows.Err()
}
