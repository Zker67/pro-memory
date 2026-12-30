package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/Zker67/pro-memory/internal/config"
	"path/filepath"
	"slices"
	"strings"
)

const HistoryUnassigned = "未归属"

var ErrHistoryUnavailable = errors.New("history is no longer available for this source")

type HistoryFilter struct {
	IncludeMirrors                bool
	Favorites                     bool
	KeepHost, KeepSession         string
	Host, Project, Query, Archive string
	Since                         int64
	Offset, Limit                 int
	Sort                          string // last activity (default), created, messages
	Asc                           bool
}

type HistoryPage struct {
	MirrorSources bool
	// Host and favorite totals cover the visible library. Project counts
	// respect the active host. These facets stay stable while searching.
	HostCounts, ProjectCounts map[string]int
	FavoriteCount, Offset     int
	Threads                   []HistoryThread
	Projects                  []string
	Total                     int
}

type HistoryThread struct {
	IncludeMirrors                         bool
	Favorite, Pinned, Incomplete           bool
	Model, GitBranch, Source               string
	Tokens                                 int64
	Host, Session, Project, Title, Snippet string
	FirstTS, LastTS, HitID                 int64
	Count, Hits                            int
	Archived                               bool

	// Never reopen a stale selection against a different directory that
	// happens to contain the same host and session ID.
	root, projectFilter string
	// Changed turns in the middle must refresh an open transcript even
	// if neither the title, the snippet nor the visible count changed.
	revisionTotal int64
}

type HistoryMessage struct {
	Owner                              string
	Subagent                           bool
	ID, TS                             int64
	Role, Body, Branch, Parent, Status string
	Match                              bool
	ParentID                           int64 // A non-adjacent, unambiguous parent in this view.
}

type Transcript struct {
	AfterHit                      int64 // first hit beyond the loaded window
	PreviousPrompt                int64 `json:"-"` // user's preceding question if the reader page starts mid-answer
	Messages                      []HistoryMessage
	Total, Offset, Hits, HitIndex int
	PrevHit, NextHit              int64
}

func historyLimit(n int) int {
	if n <= 0 {
		return 40
	}
	return min(n, 200)
}

// instr treats %, _, filename delimiters and FTS operators literally. SQLite
// folds ASCII identifiers without modifying CJK text or its character offsets.
func historyMatch(q string) (string, []any) {
	if q == "" {
		return "0", nil
	}
	if strings.ContainsFunc(q, func(r rune) bool { return 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' }) {
		return "instr(lower(body),lower(?))", []any{q}
	}
	return "instr(body,?)", []any{q}
}

const historyVisible = "session<>'' AND role IN ('user','assistant') AND status<>'withdrawn' AND id NOT IN (" + hiddenNativeRows + ")"
const historyProject = "CASE WHEN status='unassigned' OR cwd='' THEN '" + HistoryUnassigned + "' ELSE cwd END"

type historySummary struct {
	part      int64
	evidence  historyHit
	collapsed int
	userHits  int
	noiseHits int
	userTimes [4]int64
	HistoryThread
	latest                int64
	rank, matchOffset     int
	titleMatch, answerHit bool
}

func (s *Store) History(ctx context.Context, roots map[string]string, f HistoryFilter) (HistoryPage, error) {
	if err := ctx.Err(); err != nil {
		return HistoryPage{}, err
	}
	if len(roots) == 0 || !hasHistoryGrant(roots, f.Host) {
		return HistoryPage{}, nil
	}
	f.Query = strings.TrimSpace(f.Query)
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return HistoryPage{}, err
	}
	defer tx.Rollback()
	mirrorSelection, _ := nativeSelection(roots, f.Host)
	page := HistoryPage{MirrorSources: mirrorSelection != "", HostCounts: map[string]int{}, ProjectCounts: map[string]int{}}
	summaries, err := historySummaries(ctx, tx, roots, f, &page, "")
	if err != nil {
		return HistoryPage{}, err
	}
	slices.SortFunc(summaries, func(a, b historySummary) int {
		if a.Pinned != b.Pinned {
			if a.Pinned {
				return -1
			}
			return 1
		}
		var d int
		switch f.Sort {
		case "created":
			d = cmp.Compare(a.FirstTS, b.FirstTS)
		case "messages":
			d = cmp.Compare(a.Count, b.Count)
		}
		if d == 0 {
			d = cmp.Compare(a.LastTS, b.LastTS)
		}
		if d == 0 {
			d = cmp.Compare(a.latest, b.latest)
		}
		if !f.Asc {
			return -d
		}
		return d
	})

	page.Total = len(summaries)
	page.Offset = min(max(0, f.Offset), page.Total)
	limit := historyLimit(f.Limit)
	if f.KeepHost != "" && f.KeepSession != "" {
		for i, row := range summaries {
			if row.Host == f.KeepHost && row.Session == f.KeepSession {
				page.Offset = i / limit * limit
				break
			}
		}
	}
	visible := summaries[page.Offset:min(page.Offset+limit, page.Total)]
	if len(visible) != 0 {
		if err := historyPreviews(ctx, tx, f, visible); err != nil {
			return HistoryPage{}, err
		}
		page.Threads = make([]HistoryThread, len(visible))
		for i := range visible {
			page.Threads[i] = visible[i].HistoryThread
		}
	}
	return page, nil
}

// Both the GUI and Agent queries use the same ordered keys to fetch
// previews for authorized sessions without one query per row.
func historyKeys(visible []historySummary) (string, error) {
	keys := make([][4]string, len(visible))
	for i, row := range visible {
		keys[i] = [4]string{row.Host, row.root, row.Session, row.projectFilter}
	}
	data, err := json.Marshal(keys)
	return string(data), err
}

const historyKeyTable = `WITH keys AS MATERIALIZED (
 SELECT key AS ord,value->>0 AS host_id,value->>1 AS grant_root,value->>2 AS session_id,value->>3 AS project_dir FROM json_each(?)
)`

func historyPreviews(ctx context.Context, tx *sql.Tx, f HistoryFilter, visible []historySummary) error {
	data, err := historyKeys(visible)
	if err != nil {
		return err
	}
	match, matchArgs := historyMatch(f.Query)
	where := `host=k.host_id AND root=k.grant_root AND session=k.session_id AND ` + historyVisible
	args := []any{data}
	// A client page may contain one authorized directory per session.
	if len(visible) > 0 && visible[0].projectFilter != "" {
		where += " AND " + historyProject + "=k.project_dir"
	}
	pick := " ORDER BY ts DESC,id DESC"
	if f.Query != "" {
		pick = " AND " + match + ">0 ORDER BY ts,id"
		args = append(args, matchArgs...)
	}
	args = append(args, matchArgs...)
	rows, err := tx.QueryContext(ctx, historyKeyTable+`, chosen AS MATERIALIZED (
 SELECT k.ord,
 (SELECT substr(body,1,120) FROM native_messages WHERE `+where+` ORDER BY role<>'user',ts,id LIMIT 1) AS fallback,
 (SELECT id FROM native_messages WHERE `+where+pick+` LIMIT 1) AS snippet_id FROM keys k
), hit AS (
 SELECT ord,fallback,coalesce(m.id,0) AS hit_id,coalesce(`+match+`,0) AS pos,m.body
 FROM chosen LEFT JOIN native_messages m ON m.id=snippet_id
)
SELECT ord,fallback,hit_id,pos,coalesce(substr(body,max(1,pos-40),180),fallback) FROM hit`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var i, pos int
		var id int64
		var fallback, snippet string
		if err := rows.Scan(&i, &fallback, &id, &pos, &snippet); err != nil {
			return err
		}
		row := &visible[i]
		if strings.TrimSpace(row.Title) == "" {
			row.Title = fallback
		}
		row.Title = strings.Join(strings.Fields(row.Title), " ")
		row.Snippet = strings.Join(strings.Fields(snippet), " ")
		if pos > 0 {
			row.HitID = id
		}
		if pos > 41 {
			row.Snippet = "…" + row.Snippet
		}
	}
	return rows.Err()
}

// Aggregate first so each metadata and flag lookup runs once per session,
// never once per message. Scope the title to the same grant as the text.
func historySummaries(ctx context.Context, tx *sql.Tx, roots map[string]string, f HistoryFilter, page *HistoryPage, exactSession string) ([]historySummary, error) {
	evidence, err := historyEvidence(ctx, tx, roots, f, false)
	if err != nil {
		return nil, err
	}
	match, args := historyMatch(f.Query)
	if f.Query != "" {
		match = "sum((" + match + ")>0)"
	}
	query := strings.ToLower(f.Query)
	selection, slots := historySelection(roots, f.Host, f.IncludeMirrors)
	where := historyVisible + selection
	args = append(args, slots...)
	if f.Project != "" {
		where += " AND " + historyProject + "=?"
		args = append(args, f.Project)
	}
	if exactSession != "" {
		// A relationship jump needs one exact row, never a full library
		// search or sidebar facets for unrelated clients.
		where += " AND session=?"
		args = append(args, exactSession)
	}
	stmt, err := tx.PrepareContext(ctx, `WITH threads AS (
 SELECT host,root,session,min(ts) first_ts,max(ts) last_ts,max(id) latest,count(*) n,sum(revision) revisions,
 `+match+` hits,
 json_group_array(DISTINCT `+historyProject+`) dirs
 FROM native_messages WHERE `+where+` AND host=? AND root=? GROUP BY session
)
SELECT t.session,first_ts,last_ts,latest,n,revisions,hits,dirs,
 coalesce(f.favorite,0),coalesce(f.pinned,0),coalesce(m.title,''),coalesce(m.model,''),
 coalesce(m.git_branch,''),coalesce(m.tokens,0),coalesce(m.source,'')
 FROM threads t
 LEFT JOIN history_flags f USING(host,root,session)
 LEFT JOIN history_metadata m USING(host,root,session)`)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()

	var list []historySummary
	for host, root := range roots {
		// Counts stay stable while searching. For a narrowed result, obtain
		// only the missing navigation data without looking up message bodies.
		selected := matchesHistoryHost(host, f.Host)
		if exactSession != "" {
			if host != f.Host {
				continue
			}
		} else if !selected || f.Project != "" {
			if err := historyCounts(ctx, tx, roots, host, selected, f.IncludeMirrors, page); err != nil {
				return nil, err
			}
			if !selected {
				continue
			}
		}
		rows, err := stmt.QueryContext(ctx, append(args, host, root)...)
		if err != nil {
			return nil, err
		}
		archived := strings.EqualFold(filepath.Base(root), "archived_sessions")
		for rows.Next() {
			cur := historySummary{HistoryThread: HistoryThread{Host: host, root: root, projectFilter: f.Project, IncludeMirrors: f.IncludeMirrors}}
			var raw []byte
			if err := rows.Scan(&cur.Session, &cur.FirstTS, &cur.LastTS, &cur.latest, &cur.Count, &cur.revisionTotal, &cur.Hits, &raw,
				&cur.Favorite, &cur.Pinned, &cur.Title, &cur.Model, &cur.GitBranch, &cur.Tokens, &cur.Source); err != nil {
				rows.Close()
				return nil, err
			}
			cur.Project = f.Project
			if f.Project == "" {
				var dirs []string
				if err := json.Unmarshal(raw, &dirs); err != nil {
					rows.Close()
					return nil, err
				}
				if page != nil {
					page.addCounts(host, cur.Favorite, dirs)
				}
				for _, dir := range dirs {
					if cur.Project == "" || cur.Project == HistoryUnassigned {
						cur.Project = dir
					}
				}
			}
			file := evidence[historyKey{host: host, session: cur.Session}]
			cur.Archived = file.archived || archived
			cur.Incomplete = file.incomplete
			if cur.LastTS < f.Since || f.Favorites && !cur.Favorite ||
				f.Archive == "active" && cur.Archived || f.Archive == "archived" && !cur.Archived {
				continue
			}
			if f.Query != "" && cur.Hits == 0 && !strings.Contains(strings.ToLower(cur.Title), query) {
				continue
			}
			list = append(list, cur)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	if page != nil {
		slices.Sort(page.Projects)
	}
	return list, nil
}

func (p *HistoryPage) addCounts(host string, favorite bool, dirs []string) {
	p.HostCounts[config.SourceBase(host)]++
	if favorite {
		p.FavoriteCount++
	}
	for _, dir := range dirs {
		if p.ProjectCounts[dir] == 0 {
			p.Projects = append(p.Projects, dir)
		}
		p.ProjectCounts[dir]++
	}
}

// For non-selected clients only the number of sessions and stars is needed.
// When a project is selected, also keep sibling projects within reach.
func historyCounts(ctx context.Context, tx *sql.Tx, roots map[string]string, host string, projects, includeMirrors bool, page *HistoryPage) error {
	selection, slots := historySelection(roots, host, includeMirrors)
	args := append([]any{host, roots[host]}, slots...)
	scope := " WHERE host=? AND root=? AND " + historyVisible + selection + " GROUP BY session"
	if !projects {
		var sessions, favorites int
		err := tx.QueryRowContext(ctx, `WITH threads AS (
 SELECT host,root,session FROM native_messages`+scope+`)
 SELECT count(*),coalesce(sum(f.favorite),0)
 FROM threads LEFT JOIN history_flags f USING(host,root,session)`, args...).Scan(&sessions, &favorites)
		if err != nil {
			return err
		}
		page.HostCounts[config.SourceBase(host)] += sessions
		page.FavoriteCount += favorites
		return nil
	}
	rows, err := tx.QueryContext(ctx, `WITH threads AS (
 SELECT host,root,session,json_group_array(DISTINCT `+historyProject+`) AS dirs FROM native_messages`+scope+`)
 SELECT dirs,coalesce(f.favorite,0) FROM threads LEFT JOIN history_flags f USING(host,root,session)`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		var favorite bool
		if err := rows.Scan(&raw, &favorite); err != nil {
			return err
		}
		var paths []string
		if err := json.Unmarshal(raw, &paths); err != nil {
			return err
		}
		page.addCounts(host, favorite, paths)
	}
	return rows.Err()
}
