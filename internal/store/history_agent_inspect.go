package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
)

// AgentHistory binds both an exact directory and the original grant to each
// result. A desktop row with a representative directory cannot substitute for
// that projection, even when its current display path happens to match.
func isAgentProjection(roots map[string]string, t HistoryThread) bool {
	return t.Host != "" && t.Session != "" && t.root != "" && roots[t.Host] == t.root &&
		t.projectFilter != "" && t.Project == t.projectFilter
}

// InspectHistory reads only the selected session's live control fields. The
// projection, its siblings and the current flags are checked in one snapshot.
// Never load a turn body to reconstruct a missing title or a search excerpt.
func (s *Store) InspectHistory(ctx context.Context, roots map[string]string, t HistoryThread) (HistoryThread, error) {
	if !isAgentProjection(roots, t) {
		return HistoryThread{}, ErrHistoryUnavailable
	}
	selection, slots := historySelection(roots, t.Host, t.IncludeMirrors)
	args := append([]any{t.Host, t.root, t.Session}, slots...)
	args = append(args, t.projectFilter, t.projectFilter, t.Host, t.root, t.Session, t.Host, t.root, t.Session)
	row := s.db.QueryRowContext(ctx, `WITH visible AS MATERIALIZED (
 SELECT id,ts,`+historyProject+` AS dir FROM native_messages
 WHERE host=? AND root=? AND session=? AND `+historyVisible+selection+`
), selected(ts,archived,incomplete) AS (
 SELECT m.ts,`+historyFileState+` FROM visible m WHERE m.dir=?
), summary AS (
 SELECT min(ts) AS first_ts,max(ts) AS last_ts,count(*) AS n,
 max(archived) AS archived,max(incomplete) AS incomplete,
 EXISTS(SELECT 1 FROM visible WHERE dir<>?) AS split
 FROM selected HAVING count(*)>0
)
SELECT first_ts,last_ts,n,archived,incomplete,
 coalesce(m.title,''),coalesce(m.model,''),coalesce(m.git_branch,''),coalesce(m.source,''),coalesce(m.tokens,0),
 coalesce(f.favorite,0),coalesce(f.pinned,0)
 FROM summary
 LEFT JOIN history_metadata m ON NOT split AND m.host=? AND m.root=? AND m.session=?
 LEFT JOIN history_flags f ON NOT split AND f.host=? AND f.root=? AND f.session=?`, args...)
	out := HistoryThread{IncludeMirrors: t.IncludeMirrors, Host: t.Host, Session: t.Session, Project: t.Project, root: t.root, projectFilter: t.projectFilter}
	err := row.Scan(&out.FirstTS, &out.LastTS, &out.Count, &out.Archived, &out.Incomplete,
		&out.Title, &out.Model, &out.GitBranch, &out.Source, &out.Tokens, &out.Favorite, &out.Pinned)
	if errors.Is(err, sql.ErrNoRows) {
		return HistoryThread{}, ErrHistoryUnavailable
	}
	if err != nil {
		return HistoryThread{}, err
	}
	out.Archived = out.Archived || strings.EqualFold(filepath.Base(t.root), "archived_sessions")
	return out, nil
}

// AgentRelations uses the desktop relation graph, with the exact authorized
// project applied to both ends before counting, ordering or slicing links.
func (s *Store) AgentRelations(ctx context.Context, roots map[string]string, t HistoryThread, offset, limit int) ([]HistoryRelation, int, error) {
	if !isAgentProjection(roots, t) {
		return nil, 0, ErrHistoryUnavailable
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	return historyRelationPage(ctx, tx, roots, t, max(offset, 0), historyLimit(limit))
}
