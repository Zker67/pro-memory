package store

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// OpenReadOnly lets diagnostics inspect an existing store without creating or
// migrating it. A file URI is required for SQLite to enforce mode=ro.
func OpenReadOnly(homeDir, dbPath string) (*Store, error) {
	if _, err := os.Stat(dbPath); err != nil {
		return nil, err
	}
	path, err := filepath.Abs(dbPath)
	if err != nil {
		return nil, err
	}
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	uri := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=busy_timeout(25)"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	// A ping alone does not read the schema or check FTS availability.
	rows, err := db.Query("SELECT rowid FROM facts_fts LIMIT 0")
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	_ = rows.Close()
	return &Store{db: db, homeDir: homeDir}, nil
}

type HookActivity struct {
	SessionIDs map[string]bool
	Captures   map[string]int
}

// HookActivitySince reads both signals from one snapshot. A prompt dedup row
// is evidence of execution even when no fact was relevant. Keep processed
// captures, which remain evidence after the sync queue has drained.
func (s *Store) HookActivitySince(ctx context.Context, since time.Time) (HookActivity, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT session_id, '', 0 FROM inject_state WHERE session_id <> ''
		UNION ALL
		SELECT '', host, COUNT(*) FROM capture_queue WHERE created_at >= ? GROUP BY host`, since.Unix())
	if err != nil {
		return HookActivity{}, err
	}
	defer rows.Close()
	out := HookActivity{SessionIDs: make(map[string]bool), Captures: make(map[string]int)}
	for rows.Next() {
		var id, host string
		var count int
		if err := rows.Scan(&id, &host, &count); err != nil {
			return HookActivity{}, err
		}
		if id != "" {
			out.SessionIDs[id] = true
		} else if host != "" {
			out.Captures[host] = count
		}
	}
	return out, rows.Err()
}
