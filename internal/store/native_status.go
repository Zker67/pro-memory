package store

import "github.com/Zker67/pro-memory/internal/config"

// Only count rows eligible for this grant. The same partial-file guard is
// shared with NativeBatch so a job cannot be advertised before it is durable.
type SourceCounts struct{ Pending, Unassigned int64 }

func (s *Store) SourceCounts(roots map[string]string, rules ...config.FolderRule) (map[string]SourceCounts, error) {
	counts := make(map[string]SourceCounts)
	if len(roots) == 0 {
		return counts, nil
	}
	scope, args, err := s.pendingScope(roots, rules)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT host,count(*) FILTER (WHERE status='pending'),count(*) FILTER (WHERE status='unassigned')
 FROM native_messages WHERE status IN ('pending','unassigned') AND `+scope+` AND
 (status='unassigned' OR (`+nativeDispatchable+`)) GROUP BY host`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var host string
		var c SourceCounts
		if err := rows.Scan(&host, &c.Pending, &c.Unassigned); err != nil {
			return nil, err
		}
		counts[host] = c
	}
	return counts, rows.Err()
}

// HasSourceHistory distinguishes a valid empty store from a grant whose
// messages predate source health tracking. No transcript bodies are loaded.
func (s *Store) HasSourceHistory(host, root string) (bool, error) {
	var found bool
	err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM native_messages WHERE host=? AND root=? AND "+historyVisible+")", host, root).Scan(&found)
	return found, err
}

func (s *Store) JobCounts() (pending, paused, review int64, err error) {
	err = s.db.QueryRow(`SELECT count(*) FILTER (WHERE retry_at>=0), count(*) FILTER (WHERE retry_at<0),
 count(*) FILTER (WHERE retry_at=?) FROM sync_jobs`, SyncJobNeedsReview).Scan(&pending, &paused, &review)
	return
}
