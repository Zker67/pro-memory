package store

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/Zker67/pro-memory/internal/redact"
)

// A supplemental, rebuildable index. An existing read-only library may not
// have it. Leave its schema and the prompt hook's fast path untouched.
const relationSchema = `CREATE TABLE IF NOT EXISTS history_parents (
 host TEXT NOT NULL,root TEXT NOT NULL,session TEXT NOT NULL,parent TEXT NOT NULL,kind TEXT NOT NULL,
 PRIMARY KEY(host,root,session)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS history_children ON history_parents(host,root,parent);`

func (s *Store) saveHistoryRelations(ctx context.Context, host, root string, rows []SessionMetadata, captured string, binds []any) error {
	var args []any
	for _, r := range rows {
		if r.Relation != "ambiguous" && (r.ParentSession == "" || r.ParentSession == r.Session || r.Relation != "fork" && r.Relation != "subagent") {
			continue
		}
		if r.Session == "" || len(r.Session) > 8192 || len(r.ParentSession) > 8192 || strings.ContainsAny(r.ParentSession+r.Session, "\x00\r\n") ||
			redact.Sanitize(r.ParentSession) != r.ParentSession || redact.Sanitize(r.Session) != r.Session {
			continue
		}
		args = append(args, r.Session, r.ParentSession, r.Relation)
	}
	if len(args) == 0 {
		return nil
	}
	if _, err := s.db.ExecContext(ctx, relationSchema); err != nil {
		return err
	}
	slots := strings.TrimSuffix(strings.Repeat("(?,?,?),", len(args)/3), ",")
	args = append(args, host, root)
	args = append(args, binds...)
	// Conflicting identities must never silently route to the last writer.
	_, err := s.db.ExecContext(ctx, `WITH input(sid,pid,kind) AS (VALUES `+slots+`)
 INSERT INTO history_parents(host,root,session,parent,kind)
 SELECT ?,?,sid,pid,kind FROM input
 WHERE `+captured+`
 ON CONFLICT(host,root,session) DO UPDATE SET parent='',kind='ambiguous'
 WHERE kind<>excluded.kind OR parent<>excluded.parent`, args...)
	return err
}

// HistoryRelation is a navigation hint, not a grant. Anchor is a message
// within the current conversation only. Other sessions are resolved afresh.
type HistoryRelation struct {
	Session, Kind, Branch string
	Anchor                int64
	Parent                bool
}

func (s *Store) HistoryRelations(ctx context.Context, roots map[string]string, t HistoryThread) ([]HistoryRelation, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return historyRelations(ctx, tx, roots, t)
}

func historyRelations(ctx context.Context, tx *sql.Tx, roots map[string]string, t HistoryThread) ([]HistoryRelation, error) {
	links, _, err := historyRelationPage(ctx, tx, roots, t, 0, -1)
	return links, err
}

func historyRelationPage(ctx context.Context, tx *sql.Tx, roots map[string]string, t HistoryThread, offset, limit int) ([]HistoryRelation, int, error) {
	if t.root == "" || roots[t.Host] != t.root || t.Session == "" {
		return nil, 0, ErrHistoryUnavailable
	}
	var metadata bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='history_parents')`).Scan(&metadata); err != nil {
		return nil, 0, err
	}
	// Look up immediate neighbors only. The session and owner indexes keep
	// this independent of the number of unrelated messages in the library.
	candidates := `SELECT ? AS session UNION SELECT session FROM native_messages
 WHERE host=? AND root=? AND owner<>'' AND owner=?`
	args := []any{t.Session, t.Host, t.root, t.Session}
	if metadata {
		candidates += ` UNION SELECT session FROM history_parents WHERE host=? AND root=? AND parent=?`
		args = append(args, t.Host, t.root, t.Session)
	}
	scope := "host=? AND root=? AND " + historyVisible
	selection, slots := historySelection(roots, t.Host, t.IncludeMirrors)
	scope += selection
	binds := append([]any{t.Host, t.root}, slots...)
	if t.projectFilter != "" {
		scope += " AND " + historyProject + "=?"
		binds = append(binds, t.projectFilter)
	}
	edges := `SELECT session,owner AS parent,CASE WHEN subagent THEN 'subagent' ELSE 'fork' END AS kind
 FROM native_messages INDEXED BY native_sessions WHERE session IN (SELECT session FROM candidates) AND owner<>'' AND owner<>session
 AND NOT(host='codex' AND substr(owner,1,5)='alma:') AND ` + scope
	args = append(args, binds...)
	if metadata {
		edges += ` UNION ALL SELECT session,parent,kind FROM history_parents
 WHERE host=? AND root=? AND session IN (SELECT session FROM candidates)`
		args = append(args, t.Host, t.root)
		if t.projectFilter != "" {
			// A session-wide edge for a child that moved between projects
			// cannot be attributed to this directory. A scoped owner row
			// can still independently establish the same relationship.
			edges += ` AND NOT EXISTS (
 SELECT 1 FROM native_messages WHERE host=? AND root=? AND session=history_parents.session
 AND ` + historyVisible + ` AND ` + historyProject + `<>?)`
			args = append(args, t.Host, t.root, t.projectFilter)
		}
	}
	// Both endpoints must still be visible. A branch inside the selected
	// transcript uses its first visible turn, never its raw key as a session.
	// Count before paging, including for an offset beyond the last result.
	const order = "is_parent DESC,kind,session,anchor"
	stmt := `WITH candidates AS MATERIALIZED (` + candidates + `),
 edges AS (` + edges + `), unique_edges AS (
 SELECT session,min(parent) AS parent,min(kind) AS kind FROM edges GROUP BY session
 HAVING min(parent)=max(parent) AND min(kind)=max(kind) AND min(kind) IN ('subagent','fork')
), neighbors AS MATERIALIZED (
 SELECT session,parent,kind FROM unique_edges e
 WHERE (session=? OR parent=?) AND parent<>session
 AND EXISTS (SELECT 1 FROM native_messages WHERE session=e.session AND ` + scope + `)
 AND EXISTS (SELECT 1 FROM native_messages WHERE session=e.parent AND ` + scope + `)
), current_turns AS MATERIALIZED (
 SELECT id,ts,branch,subagent FROM native_messages WHERE session=? AND ` + scope + `
), lanes AS (
 SELECT id,branch,subagent,row_number() OVER (PARTITION BY branch ORDER BY ts,id) AS seq
 FROM current_turns WHERE branch<>? AND (branch<>'' OR subagent)
), links(session,kind,branch,anchor,is_parent) AS MATERIALIZED (
 SELECT CASE WHEN e.session=? THEN e.parent ELSE e.session END,e.kind,'',0,e.session=?
 FROM neighbors e WHERE NOT EXISTS (
   SELECT 1 FROM neighbors r WHERE r.session=e.parent AND r.parent=e.session)
 UNION ALL
 SELECT ?,CASE WHEN subagent THEN 'subagent' ELSE 'branch' END,branch,id,0 FROM lanes
 WHERE seq=1 AND EXISTS(SELECT 1 FROM current_turns WHERE NOT subagent)
), page AS (
 SELECT * FROM links ORDER BY ` + order + ` LIMIT ? OFFSET ?
)
SELECT stats.n,coalesce(session,''),coalesce(kind,''),coalesce(branch,''),coalesce(anchor,0),coalesce(is_parent,0)
 FROM (SELECT count(*) AS n FROM links) stats LEFT JOIN page ON 1
 WHERE EXISTS(SELECT 1 FROM current_turns)
 ORDER BY ` + order
	args = append(args, t.Session, t.Session)
	args = append(args, binds...)
	args = append(args, binds...)
	args = append(args, t.Session)
	args = append(args, binds...)
	args = append(args, t.Session, t.Session, t.Session, t.Session, limit, offset)
	rows, err := tx.QueryContext(ctx, stmt, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	total := -1
	var result []HistoryRelation
	for rows.Next() {
		var r HistoryRelation
		if err := rows.Scan(&total, &r.Session, &r.Kind, &r.Branch, &r.Anchor, &r.Parent); err != nil {
			return nil, 0, err
		}
		if r.Session != "" {
			result = append(result, r)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if total < 0 {
		return nil, 0, ErrHistoryUnavailable
	}
	return result, total, nil
}

// ResolveHistoryRelation rejects stale actions before the UI changes the
// active session. A filtered-out or deleted target never falls back to row 0.
func (s *Store) ResolveHistoryRelation(ctx context.Context, roots map[string]string, from HistoryThread, link HistoryRelation) (HistoryThread, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return HistoryThread{}, err
	}
	defer tx.Rollback()
	links, err := historyRelations(ctx, tx, roots, from)
	if err != nil {
		return HistoryThread{}, err
	}
	if !slices.Contains(links, link) {
		return HistoryThread{}, ErrHistoryUnavailable
	}
	if link.Anchor != 0 {
		return from, nil
	}
	filter := HistoryFilter{IncludeMirrors: from.IncludeMirrors, Host: from.Host, Project: from.projectFilter}
	target, err := historySummaries(ctx, tx, roots, filter, nil, link.Session)
	if err != nil {
		return HistoryThread{}, err
	}
	if len(target) != 1 || target[0].Host != from.Host || target[0].root != from.root || target[0].Session != link.Session {
		return HistoryThread{}, ErrHistoryUnavailable
	}
	if err := historyPreviews(ctx, tx, filter, target); err != nil {
		return HistoryThread{}, err
	}
	return target[0].HistoryThread, nil
}
