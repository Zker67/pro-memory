package store

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// ATTACH is local to the request's dedicated connection. Neither reading a
// new library nor a missing, stale or incompatible cache can create files.
func attachHistory(ctx context.Context, conn *sql.Conn, home string) bool {
	path, err := filepath.Abs(filepath.Join(home, historyCacheName))
	if err != nil {
		return false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}
	if release := historyOpenSlot(ctx, historyIndexOpen, home); release != nil {
		defer release()
	}
	_, err = conn.ExecContext(ctx, "ATTACH DATABASE ? AS hist", u.String())
	if err != nil {
		return false
	}
	// Map a bounded window of read-only pages. Broad keywords otherwise make
	// one Windows file read per matching row, even on a warm filesystem cache.
	_, _ = conn.ExecContext(ctx, "PRAGMA main.mmap_size=536870912; PRAGMA hist.mmap_size=268435456")
	return true
}

func indexedScope(roots map[string]string, q HistoryRequest) (string, []any) {
	scopeRoots := historyGrants(roots, q.Host)
	// A compound IN key lets SQLite probe the covering (host,root,session,dir)
	// index once per grant, without a duplicate-eliminating OR plan.
	if len(scopeRoots) == 0 {
		return "0", nil
	}
	placeholders := make([]string, 0, len(scopeRoots))
	var args []any
	for host, root := range scopeRoots {
		placeholders = append(placeholders, "(?,?)")
		args = append(args, host, root)
	}
	scope := "(p.host,p.root) IN (VALUES " + strings.Join(placeholders, ",") + ")"
	if q.MessageID != 0 {
		scope += " AND p.id=(SELECT part FROM hist.turns WHERE mid=?)"
		args = append(args, q.MessageID)
	}
	if q.Session != "" {
		if strings.HasPrefix(q.Session, "h1_") {
			scope += " AND p.ref=?"
		} else {
			scope += " AND p.session=?"
		}
		args = append(args, q.Session)
	}
	if q.Matcher != nil && !q.Within {
		// Do not load every conversation containing just one common word.
		// A weak question can still request adjacent-turn candidates later.
		if candidates, bind := candidateParts(q); candidates != "" {
			scope += " AND p.id IN (" + candidates + ")"
			args = append(args, bind...)
		}
	}
	if q.dated() && !q.Within {
		scope += " AND p.last_ts>=? AND p.first_ts<?"
		args = append(args, q.FromTS, q.BeforeTS)
	}
	if q.Since != 0 {
		scope += " AND p.last_ts>=?"
		args = append(args, q.Since)
	}
	for _, slot := range nativeSlots {
		if !q.IncludeMirrors && scopeRoots[slot.fallback] != "" && roots[slot.primary] != "" {
			scope += ` AND (p.host<>? OR NOT EXISTS (SELECT 1 FROM hist.parts x WHERE x.host=? AND x.root=? AND x.session=p.session AND x.nonempty))`
			args = append(args, slot.fallback, slot.primary, roots[slot.primary])
		}
	}
	return scope, args
}

func recentPageWorthwhile(total, visible, end int) bool {
	return visible/4 > end && total-visible <= max(64, visible/16)
}

func indexedSummaries(ctx context.Context, tx *sql.Tx, roots map[string]string, q HistoryRequest, pageTotal *int) ([]historySummary, error) {
	scope, args := indexedScope(roots, q)
	// An unrestricted list can page before loading titles, flags or workspace
	// identities. Restricted lists must first apply the caller's directory ACL.
	if pageTotal != nil && q.AllDirectories && q.Matcher == nil && q.Archive == "" && !q.Starred && q.Session == "" && q.MessageID == 0 {
		var ordered bool
		var allParts int
		err := tx.QueryRowContext(ctx, `SELECT count(*), (SELECT count(*) FROM hist.parts), EXISTS(
 SELECT 1 FROM hist.sqlite_schema WHERE type='index' AND name='by_activity' AND tbl_name='parts')
 FROM hist.parts p WHERE `+scope, args...).Scan(pageTotal, &allParts, &ordered)
		if err != nil {
			return nil, err
		}
		limit, offset := historyLimit(q.Limit), max(0, q.Offset)
		if offset >= *pageTotal {
			return nil, nil
		}
		// With many grants SQLite otherwise retrieves every matching part
		// and builds a temporary sort just to find the first few rows. Keep
		// grant-first lookup for targeted clients, older caches and deep pages.
		index := ""
		// A large library may have hundreds of suppressed mirrors (e.g.
		// Cursor and its IDE) even when all sources are granted. Bound
		// skipped rows relative to the cost of sorting the visible set.
		if ordered && q.Host == "" && q.Since == 0 && recentPageWorthwhile(allParts, *pageTotal, offset+limit) {
			index = " INDEXED BY by_activity"
		}
		scope = "p.id IN (SELECT p.id FROM hist.parts p" + index + " WHERE " + scope + " ORDER BY last_ts DESC,latest DESC LIMIT ? OFFSET ?)"
		args = append(args, limit, offset)
	}
	rows, err := tx.QueryContext(ctx, `SELECT p.id,p.host,p.session,p.dir,p.first_ts,p.last_ts,p.n,p.latest,p.archived,p.incomplete,
 coalesce(m.title,''),coalesce(f.favorite,0),
 CASE WHEN m.title IS NOT NULL OR f.favorite THEN EXISTS(
    SELECT 1 FROM hist.parts sibling WHERE sibling.host=p.host AND sibling.root=p.root
      AND sibling.session=p.session AND sibling.id<>p.id) ELSE 0 END
 FROM hist.parts p LEFT JOIN history_metadata m USING(host,root,session)
 LEFT JOIN history_flags f USING(host,root,session) WHERE `+scope, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []historySummary
	for rows.Next() {
		var row historySummary
		var split bool
		if err = rows.Scan(&row.part, &row.Host, &row.Session, &row.Project, &row.FirstTS, &row.LastTS, &row.Count, &row.latest, &row.Archived, &row.Incomplete, &row.Title, &row.Favorite, &split); err != nil {
			return nil, err
		}
		if split {
			row.Title = ""
			row.Favorite = false
		}
		if q.Starred && !row.Favorite || !q.Accept(row.Host, row.Session, row.Project) {
			continue
		}
		row.root, row.projectFilter = roots[row.Host], row.Project
		row.Archived = row.Archived || strings.EqualFold(filepath.Base(row.root), "archived_sessions")
		if q.Archive == "active" && row.Archived || q.Archive == "archived" && !row.Archived {
			continue
		}
		if q.Matcher != nil && q.Role == "" && !q.dated() {
			row.rank, _ = q.Matcher.Match(row.Title)
			row.titleMatch = row.rank > 0
		}
		list = append(list, row)
	}
	return list, rows.Err()
}

// Each query alternative contributes one required literal for the small live
// title table. The matcher rechecks both titles and messages before ranking.
func candidateParts(q HistoryRequest) (string, []any) {
	groups := q.Matcher.Candidates()
	if q.Matcher.Question() && q.Role == "" {
		if alt := q.Matcher.Relaxed(); alt != nil {
			groups = append(groups, alt.Candidates()...)
		}
	}
	expr := historyExpression(groups)
	if expr == "" {
		return "", nil
	}
	query := `SELECT t.part FROM hist.grams g CROSS JOIN hist.turns t ON t.mid=g.rowid WHERE grams MATCH ?`
	args := []any{expr}
	if q.dated() {
		return query + " AND t.ts<>0 AND t.ts>=? AND t.ts<?", append(args, q.FromTS, q.BeforeTS)
	}
	if q.Role != "" {
		return query, args
	}
	var titles []string
	seen := map[string]bool{}
	for _, group := range q.Matcher.Candidates() {
		var seed string
		for _, word := range group {
			if len(word) > len(seed) {
				seed = word
			}
		}
		if seed == "" {
			return "", nil
		}
		if !seen[seed] {
			condition, bind := historyMatch(seed)
			titles = append(titles, strings.ReplaceAll(condition, "body", "m.title"))
			args = append(args, bind...)
			seen[seed] = true
		}
	}
	query += ` UNION ALL SELECT p.id FROM history_metadata m CROSS JOIN hist.parts p
 ON p.host=m.host AND p.root=m.root AND p.session=m.session WHERE ` + strings.Join(titles, " OR ")
	return query, args
}
