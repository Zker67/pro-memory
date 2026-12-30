package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Zker67/pro-memory/internal/historymatch"
)

// HistoryRequest narrows the desktop's visible library before loading text.
// Accept receives the source, native session ID and directory, never the body.
type HistoryRequest struct {
	MetadataOnly      bool // Do not read a fallback title from a message.
	clientCounts      map[string]HistoryClientCount
	Host, Archive     string
	Session, Role     string
	PromptsOnly       bool
	IncludeDuplicates bool
	IncludeMirrors    bool
	AllDirectories    bool // Scope has no directory restriction. Only for the unfiltered all-sources list.
	Since             int64
	FromTS, BeforeTS  int64 // Optional lower-inclusive and upper-exclusive message timestamps.
	Starred           bool
	Offset, Limit     int
	MessageID         int64
	Matcher           *historymatch.Matcher
	Within            bool // page individual matching turns of one exact reference
	Accept            func(host, session, dir string) bool
}

func (q HistoryRequest) dated() bool { return q.BeforeTS != 0 || q.FromTS != 0 }

func (q HistoryRequest) promptClause(prefix string) string {
	if !q.PromptsOnly {
		return ""
	}
	return " AND " + ownQuestion(prefix)
}

func (q HistoryRequest) allowsTime(ts int64) bool {
	return !q.dated() || ts != 0 && ts >= q.FromTS && ts < q.BeforeTS
}

type HistoryExcerpt struct {
	MatchRole  string
	RelatedID  int64
	Relaxed    bool
	ID         int64
	CharOffset int
	Snippet    string
}

type HistoryResult struct {
	MatchRole string
	Collapsed int
	RelatedID int64
	Relaxed   bool
	Matches   []HistoryExcerpt
	HistoryThread
	TitleMatch  bool
	MatchOffset int
}

// AgentHistory retains the exact directory on every key. A native session
// can move between workspaces, so a session-level title, count or snippet
// from the workbench is not necessarily safe to pass to a project client.
func (s *Store) AgentHistory(ctx context.Context, roots map[string]string, q HistoryRequest) ([]HistoryResult, int, error) {
	if len(roots) == 0 || !hasHistoryGrant(roots, q.Host) || q.Accept == nil {
		return nil, 0, nil
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer conn.Close()
	if attachHistory(ctx, conn, s.homeDir) {
		rows, n, hit, err := readAgentSnapshot(ctx, conn, roots, q, true)
		_, detach := conn.ExecContext(context.Background(), "DETACH DATABASE hist")
		if detach != nil {
			return nil, 0, detach
		}
		if hit && (err == nil || errors.Is(err, ErrHistoryUnavailable)) {
			return rows, n, err
		}
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
	}
	rows, n, _, err := readAgentSnapshot(ctx, conn, roots, q, false)
	return rows, n, err
}

func readAgentSnapshot(ctx context.Context, conn *sql.Conn, roots map[string]string, q HistoryRequest, indexed bool) ([]HistoryResult, int, bool, error) {
	// A role-constrained request cannot match a title or expand across
	// adjacent turns. The ownership predicate additionally excludes copies.
	if q.PromptsOnly {
		if q.Role != "" && q.Role != "user" {
			return nil, 0, false, ErrHistoryUnavailable
		}
		q.Role = "user"
	}
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, 0, false, err
	}
	defer tx.Rollback()
	var list []historySummary
	pageTotal := -1
	if indexed {
		var ready bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM main.history_clock JOIN hist.manifest USING(singleton,generation,rev)) AND (`+historyChangeCheck+`)`).Scan(&ready); err != nil || !ready {
			return nil, 0, false, err
		}
	}
	if q.clientCounts != nil {
		return nil, 0, true, readClientCounts(ctx, tx, roots, q, indexed)
	}
	if indexed {
		list, err = indexedSummaries(ctx, tx, roots, q, &pageTotal)
		if pageTotal >= 0 {
			q.Offset = 0
		}
	} else {
		list, err = scanSummaries(ctx, tx, roots, q)
	}
	if err != nil {
		return nil, 0, false, err
	}
	rows, n, err := finishAgentHistory(ctx, tx, list, q, indexed, roots)
	for i := range rows {
		rows[i].IncludeMirrors = q.IncludeMirrors
	}
	if pageTotal >= 0 {
		n = pageTotal
	}
	return rows, n, true, err
}

func scanSummaries(ctx context.Context, tx *sql.Tx, roots map[string]string, q HistoryRequest) ([]historySummary, error) {
	evidence, err := historyEvidence(ctx, tx, roots, HistoryFilter{Host: q.Host}, true)
	if err != nil {
		return nil, err
	}
	scope, args := nativeScope(historyGrants(roots, q.Host))
	selection, slots := historySelection(roots, q.Host, q.IncludeMirrors)
	if q.MessageID > 0 {
		scope += " AND (host,root,session)=(SELECT host,root,session FROM native_messages WHERE id=?)"
		args = append(args, q.MessageID)
	}
	args = append(args, slots...)
	// Do not carry a native title across project boundaries. Count parts
	// before narrowing to the target message, including for a context call.
	rows, err := tx.QueryContext(ctx, `WITH parts AS (
 SELECT host,root,session,`+historyProject+` dir, min(ts) first_ts,max(ts) last_ts,
 count(*) n,max(id) latest,max(id=?) target,
 count(*) OVER (PARTITION BY host,root,session) part_count
 FROM native_messages WHERE `+historyVisible+` AND `+scope+selection+`
 GROUP BY host,root,session,dir)
 SELECT host,session,dir,first_ts,last_ts,n,latest,
 CASE WHEN part_count=1 THEN coalesce(m.title,'') ELSE '' END,
 part_count=1 AND coalesce(f.favorite,0)
 FROM parts LEFT JOIN history_metadata m USING(host,root,session)
 LEFT JOIN history_flags f USING(host,root,session)
 WHERE (?=0 OR target=1)`, append(append([]any{q.MessageID}, args...), q.MessageID)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []historySummary
	for rows.Next() {
		var row historySummary
		if err = rows.Scan(&row.Host, &row.Session, &row.Project, &row.FirstTS, &row.LastTS, &row.Count, &row.latest, &row.Title, &row.Favorite); err != nil {
			return nil, err
		}
		if q.Since != 0 && row.LastTS < q.Since || q.Starred && !row.Favorite || !q.Accept(row.Host, row.Session, row.Project) {
			continue
		}
		row.root, row.projectFilter = roots[row.Host], row.Project
		ev := evidence[historyKey{row.Host, row.Session, row.Project}]
		row.Incomplete = ev.incomplete
		row.Archived = ev.archived || strings.EqualFold(filepath.Base(row.root), "archived_sessions")
		if q.Archive == "active" && row.Archived || q.Archive == "archived" && !row.Archived {
			continue
		}
		if q.Matcher != nil && q.Role == "" && !q.dated() {
			row.rank, _ = q.Matcher.Match(row.Title)
			row.titleMatch = row.rank > 0
		}
		list = append(list, row)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return list, nil
}

func finishAgentHistory(ctx context.Context, tx *sql.Tx, list []historySummary, q HistoryRequest, indexed bool, roots map[string]string) ([]HistoryResult, int, error) {
	if q.Within {
		if len(list) != 1 || q.Matcher == nil {
			return nil, 0, ErrHistoryUnavailable
		}
		if err := fillHistoryTitles(ctx, tx, list, q); err != nil {
			return nil, 0, err
		}
		return matchingTurns(ctx, tx, list[0], q)
	}
	if q.Matcher != nil && (len(list) > 0 || indexed && q.Matcher.Question()) {
		var err error
		list, err = rankMessages(ctx, tx, q, list, indexed, roots)
		if err != nil {
			return nil, 0, err
		}
	}
	page, total := historyResultPage(list, q)
	if len(page) == 0 {
		return nil, total, nil
	}
	// Select only a fallback title for rows without a native title. Never
	// fetch a latest-answer preview when listing or opening a conversation.
	if err := fillHistoryTitles(ctx, tx, page, q); err != nil {
		return nil, 0, err
	}
	if q.Matcher != nil {
		if err := fillHistoryExcerpts(ctx, tx, page, q.Matcher); err != nil {
			return nil, 0, err
		}
	}
	out := make([]HistoryResult, len(page))
	for i, row := range page {
		out[i] = HistoryResult{HistoryThread: row.HistoryThread, TitleMatch: row.titleMatch, MatchOffset: row.matchOffset, MatchRole: row.evidence.MatchRole, Collapsed: row.collapsed, RelatedID: row.evidence.RelatedID, Relaxed: row.evidence.Relaxed}
	}
	return out, total, nil
}

func historyResultPage(list []historySummary, q HistoryRequest) ([]historySummary, int) {
	// A broad search may rank thousands of sessions. Sort indices so each
	// comparison and swap does not copy the entire summary and evidence.
	order := make([]int, 0, len(list))
	for i := range list {
		if q.Matcher == nil || list[i].rank != 0 {
			order = append(order, i)
		}
	}
	slices.SortFunc(order, func(i, j int) int {
		a, b := &list[i], &list[j]
		if d := cmp.Compare(b.rank, a.rank); d != 0 {
			return d
		}
		if d := cmp.Compare(b.LastTS, a.LastTS); d != 0 {
			return d
		}
		return cmp.Compare(b.latest, a.latest)
	})
	start := min(max(q.Offset, 0), len(order))
	visible := order[start:min(len(order), start+historyLimit(q.Limit))]
	page := make([]historySummary, len(visible))
	for i, index := range visible {
		page[i] = list[index]
	}
	return page, len(order)
}

// The winning IDs were already validated against the granted directory
// and visibility rules inside this same snapshot. Avoid formatting excerpts
// for the thousands of hits discarded by pagination on common terms.
func fillHistoryExcerpts(ctx context.Context, tx *sql.Tx, page []historySummary, m *historymatch.Matcher) error {
	stmt, err := tx.PrepareContext(ctx, "SELECT body FROM main.native_messages WHERE id=?")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for i := range page {
		r := &page[i]
		if r.HitID == 0 || r.evidence.RelatedID != 0 {
			continue
		}
		var text string
		if err := stmt.QueryRowContext(ctx, r.HitID).Scan(&text); err != nil {
			return err
		}
		h := excerpt(m, r.HitID, text, r.evidence.start)
		r.Snippet, r.matchOffset = h.Snippet, h.CharOffset
	}
	return nil
}

func fillHistoryTitles(ctx context.Context, tx *sql.Tx, page []historySummary, q HistoryRequest) error {
	if q.MetadataOnly {
		return nil
	}
	missing := make([]historySummary, 0, len(page))
	var original []int
	for i, row := range page {
		if row.Title == "" {
			missing = append(missing, row)
			original = append(original, i)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	keys, err := historyKeys(missing)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, historyKeyTable+`
 SELECT k.ord,coalesce((SELECT substr(body,1,120) FROM native_messages
 WHERE host=k.host_id AND root=k.grant_root AND session=k.session_id
 AND `+historyProject+`=k.project_dir AND `+historyVisible+q.promptClause("")+`
 ORDER BY role<>'user',ts,id LIMIT 1),'') FROM keys k`, keys)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var i int
		var title string
		if err := rows.Scan(&i, &title); err != nil {
			return err
		}
		page[original[i]].Title = strings.Join(strings.Fields(title), " ")
	}
	return rows.Err()
}

func excerpt(m *historymatch.Matcher, id int64, body string, start int) HistoryExcerpt {
	h := HistoryExcerpt{ID: id, Snippet: m.Snippet(body, start)}
	// Even the smallest target budget leaves room for the matched text.
	if start > 64 {
		h.CharOffset = max(0, utf8.RuneCountInString(body[:start])-32)
	}
	return h
}
