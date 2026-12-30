package store

import (
	"context"
	"database/sql"
	"maps"
)

type HistoryClientCount struct {
	Sessions, Messages int
	LastTS             int64
}

// HistoryClientCounts uses precisely the list query's visibility and account
// checks. Stop before ranking, pagination, or reading any fallback titles.
func (s *Store) HistoryClientCounts(ctx context.Context, roots map[string]string, host string, accept func(string, string, string) bool, includeMirrors bool) (map[string]HistoryClientCount, error) {
	counts := make(map[string]HistoryClientCount)
	_, _, err := s.AgentHistory(ctx, roots, HistoryRequest{Host: host, Accept: accept, IncludeMirrors: includeMirrors, clientCounts: counts})
	if err != nil {
		return nil, err
	}
	return counts, nil
}

// Summarize by grant and directory before the workspace ACL. No previews,
// flags, origin scans or per-session Go objects are needed for this page.
func readClientCounts(ctx context.Context, tx *sql.Tx, roots map[string]string, q HistoryRequest, indexed bool) error {
	var query string
	var args []any
	if indexed {
		scope, bind := indexedScope(roots, q)
		query = `SELECT p.host,p.dir,count(*),sum(p.n),max(p.last_ts)
 FROM hist.parts p WHERE ` + scope + ` GROUP BY p.host,p.dir`
		args = bind
	} else {
		scope, bind := nativeScope(historyGrants(roots, q.Host))
		selection, slots := historySelection(roots, q.Host, q.IncludeMirrors)
		query = `SELECT host,` + historyProject + ` AS dir,count(DISTINCT session),count(*),max(ts)
 FROM native_messages WHERE ` + historyVisible + ` AND ` + scope + selection + ` GROUP BY host,dir`
		args = append(bind, slots...)
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	counts := make(map[string]HistoryClientCount)
	for rows.Next() {
		var host, dir string
		var row HistoryClientCount
		if err := rows.Scan(&host, &dir, &row.Sessions, &row.Messages, &row.LastTS); err != nil {
			return err
		}
		if !q.Accept(host, "", dir) {
			continue
		}
		c := counts[host]
		c.Sessions += row.Sessions
		c.Messages += row.Messages
		c.LastTS = max(c.LastTS, row.LastTS)
		counts[host] = c
	}
	if err := rows.Err(); err != nil {
		return err
	}
	// A failed cache read may retry via native_messages. Publish only a complete result.
	maps.Copy(q.clientCounts, counts)
	return nil
}
