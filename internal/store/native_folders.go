package store

import (
	"encoding/json"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/nativeclaim"
)

// StatsForConfig keeps the displayed backlog in sync with directory filters.
func (s *Store) StatsForConfig(projectKey string, cfg config.Config) (Stats, error) {
	stats, err := s.Stats(projectKey)
	if err == nil && len(cfg.FolderRules) != 0 && stats.PendingQueue > 0 {
		stats.PendingQueue, err = s.NativePendingFor(cfg.Collector.ExtractRoots(), cfg.FolderRules...)
	}
	return stats, err
}

// Match distinct working directories before LIMIT so a restricted backlog
// cannot starve eligible messages. Use the same path matching as the Hooks.
func (s *Store) pendingScope(roots map[string]string, rules []config.FolderRule) (string, []any, error) {
	scope, args := nativeDispatchScope(roots)
	if len(rules) == 0 {
		return scope, args, nil
	}
	base, binds := nativeScope(roots)
	rows, err := s.db.Query("SELECT DISTINCT cwd FROM native_messages WHERE status='pending' AND "+base, binds...)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	cfg := config.Config{FolderRules: rules}
	var allowed []string
	for rows.Next() {
		var cwd string
		if err := rows.Scan(&cwd); err != nil {
			return "", nil, err
		}
		if cfg.FolderMode(cwd) == "normal" {
			allowed = append(allowed, cwd)
		}
	}
	if err := rows.Err(); err != nil {
		return "", nil, err
	}
	data, err := json.Marshal(allowed)
	if err != nil {
		return "", nil, err
	}
	return scope + " AND (status<>'pending' OR cwd IN (SELECT value FROM json_each(?)))", append(args, string(data)), nil
}

// RestrictedNativeGroups checks the original working directories of every
// merged turn. A job's Git root can be shared by allowed and excluded paths.
func (s *Store) RestrictedNativeGroups(groups [][]nativeclaim.Row, rules []config.FolderRule) (map[int]bool, error) {
	if len(rules) == 0 {
		return nil, nil
	}
	var refs [][2]int64
	for i, group := range groups {
		for _, row := range group {
			refs = append(refs, [2]int64{int64(i), row.ID})
		}
	}
	if len(refs) == 0 {
		return nil, nil
	}
	data, err := json.Marshal(refs)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT DISTINCT r.value->>0, coalesce(m.cwd,'')
 FROM json_each(?) r LEFT JOIN native_messages m ON m.id=r.value->>1`, string(data))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cfg := config.Config{FolderRules: rules}
	blocked := map[int]bool{}
	for rows.Next() {
		var i int
		var cwd string
		if err := rows.Scan(&i, &cwd); err != nil {
			return nil, err
		}
		if cwd == "" || cfg.FolderMode(cwd) != "normal" {
			blocked[i] = true
		}
	}
	return blocked, rows.Err()
}
