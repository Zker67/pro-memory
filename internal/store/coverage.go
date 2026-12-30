package store

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// OpenReadOnly lets diagnostics inspect an existing store without creating or
// migrating it. A file URI is required for SQLite to enforce mode=ro.
func OpenReadOnly(homeDir, dbPath string) (*Store, error) {
	s, err := openExistingReadOnly(homeDir, dbPath)
	if err != nil {
		return nil, err
	}
	// Diagnostics also require the memory FTS table. A history reader
	// checks its own tables in its first query, without opening facts_fts.
	rows, err := s.db.Query("SELECT rowid FROM facts_fts LIMIT 0")
	if err != nil {
		_ = s.Close()
		return nil, err
	}
	_ = rows.Close()
	return s, nil
}

func openExistingReadOnly(homeDir, dbPath string) (*Store, error) {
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
	return &Store{db: db, homeDir: homeDir}, nil
}

type HookActivity struct {
	SessionIDs map[string]bool
	Captures   map[string]int
}

// SessionAdoption counts retained (session, fact) pairs assessed by the
// consolidator. Pending injections and static headers have no attribution.
type SessionAdoption struct {
	Attributed int
	Used       int
}

// RecallAdoption reads only ledger columns for the requested sessions. Missing
// schema or a timeout must not invalidate the separate coverage diagnostic.
func (s *Store) RecallAdoption(ctx context.Context, sessionIDs []string) (SessionAdoption, error) {
	var counts SessionAdoption
	for ids := range slices.Chunk(mergeUniqueIDs(sessionIDs), 500) {
		args := make([]any, len(ids))
		for i, id := range ids {
			args[i] = id
		}
		rows, err := s.db.QueryContext(ctx, `SELECT attributed_fact_ids, used_fact_ids FROM inject_state
			WHERE session_id IN (`+placeholders(len(args))+`) AND attributed_fact_ids <> ''`, args...)
		if err != nil {
			return SessionAdoption{}, err
		}
		for rows.Next() {
			var attributedCSV, usedCSV string
			if err := rows.Scan(&attributedCSV, &usedCSV); err != nil {
				rows.Close()
				return SessionAdoption{}, err
			}
			used := splitIDSet(usedCSV)
			for id := range splitIDSet(attributedCSV) {
				counts.Attributed++
				if used[id] {
					counts.Used++
				}
			}
		}
		if err := rows.Err(); err != nil {
			return SessionAdoption{}, err
		}
	}
	return counts, nil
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
