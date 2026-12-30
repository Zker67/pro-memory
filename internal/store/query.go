package store

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// LowAdoptionMinRecalls is how many injections a fact needs before "never used" counts as a signal.
const LowAdoptionMinRecalls = 5

// MaxFactRunes is the longest an atomic fact may be when written by hand (the consolidator targets <= 120).
const MaxFactRunes = 240

// FactCategories are the fact categories the engine writes, in display order.
var FactCategories = []string{"decision", "pitfall", "workflow", "preference", "planned", "fact"}

// IsFactCategory reports whether c is one of FactCategories.
func IsFactCategory(c string) bool {
	for _, k := range FactCategories {
		if k == c {
			return true
		}
	}
	return false
}

// Fact query views.
const (
	ViewAll    = "all"
	ViewRecall = "recall"
	ViewTrash  = "trash"
)

// Fact query flags (combined with AND).
const (
	FlagExpired          = "expired"
	FlagLowAdoption      = "low_adoption"
	FlagNeverRecalled    = "never_recalled"
	FlagVerifiedRecently = "verified_recently"
)

// Fact query sort keys.
const (
	SortUpdated   = "updated"
	SortCreated   = "created"
	SortRecalled  = "recalled"
	SortUsed      = "used"
	SortAdoption  = "adoption"
	SortLength    = "length"
	SortDeleted   = "deleted"
	SortRelevance = "relevance"
)

const (
	defaultQueryLimit      = 200
	maxQueryLimit          = 1000
	verifiedRecentlyWindow = 30 * 86400
)

// sortColumns maps each sort key to a fixed SQL expression; user input never reaches the ORDER BY.
var sortColumns = map[string]string{
	SortUpdated:  "updated_at",
	SortCreated:  "created_at",
	SortRecalled: "last_recalled_at",
	SortUsed:     "used_count",
	SortAdoption: "(CASE WHEN recalled_count > 0 THEN CAST(used_count AS REAL) / recalled_count ELSE -1 END)",
	SortLength:   "length(content)",
	SortDeleted:  "deleted_at",
}

// FactQuery selects facts across scopes for list views. Projects holds project keys, with ScopeGlobal
// standing for the global profile; empty means every scope. Realm keeps only project facts whose
// project is in that realm (global facts belong to no realm and are kept only when Projects names
// ScopeGlobal). Text is a literal, case-insensitive substring of the id, tags or content.
type FactQuery struct {
	// ExactID and EffectiveOnly narrow the result before counting and paging.
	ExactID       string
	EffectiveOnly bool
	View          string
	Projects      []string
	Realm         string
	Categories    []string
	Flags         []string
	Text          string
	Sort          string
	Asc           bool
	Offset        int
	Limit         int
	// TombstoneDays bounds the trash view to recent deletions (<= 0: every deleted fact).
	TombstoneDays int
	// Now is the clock for expiry and windows (0: time.Now()).
	Now int64
}

// FactPage is one page of a FactQuery.
type FactPage struct {
	Facts   []Fact `json:"facts"`
	Total   int    `json:"total"`
	HasMore bool   `json:"has_more"`
}

// NavCounts are the counts a navigation rail shows. All, Recall, Trash, ByCategory, Expired and
// LowAdoption honor Projects and Realm; ByProject honors Realm and the query's View but ignores
// Projects, so every project can show its count. Categories, Flags and Text never apply.
type NavCounts struct {
	All         int            `json:"all"`
	Recall      int            `json:"recall"`
	Trash       int            `json:"trash"`
	ByProject   map[string]int `json:"by_project"`
	ByCategory  map[string]int `json:"by_category"`
	Expired     int            `json:"expired"`
	LowAdoption int            `json:"low_adoption"`
}

// distinct trims items and drops empty and repeated ones, keeping the first occurrence's order.
func distinct(items []string) []string {
	seen := make(map[string]bool, len(items))
	var out []string
	for _, it := range items {
		t := strings.TrimSpace(it)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

type sqlFilter struct {
	where []string
	args  []any
}

func (f *sqlFilter) add(clause string, args ...any) {
	f.where = append(f.where, clause)
	f.args = append(f.args, args...)
}

func (f *sqlFilter) sql() string {
	if len(f.where) == 0 {
		return "1 = 1"
	}
	return strings.Join(f.where, " AND ")
}

func (q FactQuery) now() int64 {
	if q.Now > 0 {
		return q.Now
	}
	return time.Now().Unix()
}

func (q FactQuery) view() (string, error) {
	switch q.View {
	case "", ViewAll:
		return ViewAll, nil
	case ViewRecall, ViewTrash:
		return q.View, nil
	}
	return "", fmt.Errorf("unknown fact view %q", q.View)
}

func (f *sqlFilter) addView(view string, tombstoneDays int, now int64) {
	if view == ViewTrash {
		if tombstoneDays > 0 {
			f.add("status = 'deleted' AND deleted_at >= ?", now-int64(tombstoneDays)*86400)
		} else {
			f.add("status = 'deleted'")
		}
		return
	}
	f.add("status = 'active'")
}

func (f *sqlFilter) addProjects(projects []string) {
	var keys []any
	global := false
	for _, p := range distinct(projects) {
		if p == ScopeGlobal {
			global = true
			continue
		}
		keys = append(keys, p)
	}
	switch {
	case len(keys) == 0 && !global:
		return
	case len(keys) == 0:
		f.add("scope = 'global'")
	case global:
		f.add("(scope = 'global' OR (scope = 'project' AND project_key IN ("+placeholders(len(keys))+")))", keys...)
	default:
		f.add("scope = 'project' AND project_key IN ("+placeholders(len(keys))+")", keys...)
	}
}

func (f *sqlFilter) addRealm(realm string, projects []string) {
	realm = NormalizeRealm(realm)
	if realm == "" {
		return
	}
	inRealm := "(scope = 'project' AND project_key IN (SELECT project_key FROM projects WHERE realm = ?))"
	for _, p := range projects {
		if p == ScopeGlobal {
			f.add("(scope = 'global' OR "+inRealm+")", realm)
			return
		}
	}
	f.add(inRealm, realm)
}

func (f *sqlFilter) addFlags(flags []string, now int64) error {
	for _, fl := range distinct(flags) {
		switch fl {
		case FlagExpired:
			f.add("category = 'planned' AND expires_at > 0 AND expires_at <= ?", now)
		case FlagLowAdoption:
			f.add("recalled_count >= ? AND used_count = 0", LowAdoptionMinRecalls)
		case FlagNeverRecalled:
			f.add("recalled_count = 0")
		case FlagVerifiedRecently:
			f.add("verified_at >= ?", now-verifiedRecentlyWindow)
		default:
			return fmt.Errorf("unknown fact flag %q", fl)
		}
	}
	return nil
}

func (f *sqlFilter) addListFilters(q FactQuery, now int64) (string, error) {
	if q.ExactID != "" {
		f.add("id = ?", q.ExactID)
	}
	if q.EffectiveOnly {
		f.add("NOT (category = 'planned' AND expires_at > 0 AND expires_at <= ?)", now)
	}
	if cats := distinct(q.Categories); len(cats) > 0 {
		args := make([]any, len(cats))
		for i, c := range cats {
			args[i] = c
		}
		f.add("category IN ("+placeholders(len(cats))+")", args...)
	}
	if err := f.addFlags(q.Flags, now); err != nil {
		return "", err
	}
	text := strings.TrimSpace(q.Text)
	if text == "" {
		return "", nil
	}
	if IsExactQueryTooShort(text) {
		return "", ErrExactQueryTooShort
	}
	pattern := "%" + EscapeLike(text) + "%"
	f.add(`(id LIKE ? `+exactSearchLikeEscapeSQL+` OR tags LIKE ? `+exactSearchLikeEscapeSQL+` OR content LIKE ? `+exactSearchLikeEscapeSQL+`)`, pattern, pattern, pattern)
	return text, nil
}

// QueryFacts returns one page of facts matching q.
func (s *Store) QueryFacts(ctx context.Context, q FactQuery) (FactPage, error) {
	return s.queryFacts(ctx, q, sqlFilter{})
}

func (s *Store) queryFacts(ctx context.Context, q FactQuery, f sqlFilter) (FactPage, error) {
	view, err := q.view()
	if err != nil {
		return FactPage{}, err
	}
	now := q.now()
	f.addView(view, q.TombstoneDays, now)
	f.addProjects(q.Projects)
	f.addRealm(q.Realm, q.Projects)
	text, err := f.addListFilters(q, now)
	if err != nil {
		return FactPage{}, err
	}

	sortKey := q.Sort
	if sortKey == "" {
		switch {
		case text != "":
			sortKey = SortRelevance
		case view == ViewTrash:
			sortKey = SortDeleted
		default:
			sortKey = SortUpdated
		}
	}
	dir, tie := "DESC", "id DESC"
	if q.Asc {
		dir, tie = "ASC", "id ASC"
	}
	var order string
	var orderArgs []any
	if sortKey == SortRelevance {
		if text == "" {
			return FactPage{}, fmt.Errorf("sort %q needs a text query", SortRelevance)
		}
		pattern := "%" + EscapeLike(text) + "%"
		// Same tiers as ExactSearch: exact id > id/tags substring > content, then newest first.
		order = `CASE
			WHEN lower(id) = lower(?) THEN 0
			WHEN id LIKE ? ` + exactSearchLikeEscapeSQL + ` OR tags LIKE ? ` + exactSearchLikeEscapeSQL + ` THEN 1
			ELSE 2
		END ASC, updated_at DESC, id DESC`
		orderArgs = []any{text, pattern, pattern}
	} else {
		col, ok := sortColumns[sortKey]
		if !ok {
			return FactPage{}, fmt.Errorf("unknown fact sort %q", sortKey)
		}
		order = col + " " + dir + ", " + tie
	}

	limit := q.Limit
	if limit <= 0 {
		limit = defaultQueryLimit
	}
	if limit > maxQueryLimit {
		limit = maxQueryLimit
	}
	offset := q.Offset
	if offset < 0 {
		offset = 0
	}

	where := f.sql()
	var page FactPage
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM facts WHERE `+where, f.args...).Scan(&page.Total); err != nil {
		return FactPage{}, err
	}
	if page.Total == 0 || offset >= page.Total {
		return page, nil
	}
	args := append(append(append([]any{}, f.args...), orderArgs...), limit, offset)
	rows, err := s.db.QueryContext(ctx, `SELECT `+factColumns+` FROM facts WHERE `+where+` ORDER BY `+order+` LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return FactPage{}, err
	}
	defer rows.Close()
	if page.Facts, err = scanFacts(rows); err != nil {
		return FactPage{}, err
	}
	page.HasMore = offset+len(page.Facts) < page.Total
	return page, nil
}

// CountFacts returns the navigation counts for q (see NavCounts for which filters apply).
func (s *Store) CountFacts(ctx context.Context, q FactQuery) (NavCounts, error) {
	view, err := q.view()
	if err != nil {
		return NavCounts{}, err
	}
	now := q.now()
	out := NavCounts{ByProject: map[string]int{}, ByCategory: map[string]int{}}

	base := func(v string, withProjects bool) sqlFilter {
		var f sqlFilter
		f.addView(v, q.TombstoneDays, now)
		if withProjects {
			f.addProjects(q.Projects)
			f.addRealm(q.Realm, q.Projects)
		} else {
			f.addRealm(q.Realm, []string{ScopeGlobal})
		}
		return f
	}
	count := func(f sqlFilter, extra string, extraArgs ...any) (int, error) {
		where := f.sql()
		if extra != "" {
			where += " AND " + extra
		}
		var n int
		err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM facts WHERE `+where, append(append([]any{}, f.args...), extraArgs...)...).Scan(&n)
		return n, err
	}

	active := base(ViewAll, true)
	if out.All, err = count(active, ""); err != nil {
		return NavCounts{}, err
	}
	out.Recall = out.All
	if out.Trash, err = count(base(ViewTrash, true), ""); err != nil {
		return NavCounts{}, err
	}
	if out.Expired, err = count(active, "category = 'planned' AND expires_at > 0 AND expires_at <= ?", now); err != nil {
		return NavCounts{}, err
	}
	if out.LowAdoption, err = count(active, "recalled_count >= ? AND used_count = 0", LowAdoptionMinRecalls); err != nil {
		return NavCounts{}, err
	}

	cur := base(view, true)
	rows, err := s.db.QueryContext(ctx, `SELECT category, COUNT(*) FROM facts WHERE `+cur.sql()+` GROUP BY category`, cur.args...)
	if err != nil {
		return NavCounts{}, err
	}
	for rows.Next() {
		var c string
		var n int
		if err := rows.Scan(&c, &n); err != nil {
			rows.Close()
			return NavCounts{}, err
		}
		out.ByCategory[c] = n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return NavCounts{}, err
	}

	all := base(view, false)
	rows, err = s.db.QueryContext(ctx, `SELECT scope, project_key, COUNT(*) FROM facts WHERE `+all.sql()+` GROUP BY scope, project_key`, all.args...)
	if err != nil {
		return NavCounts{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var scope, key string
		var n int
		if err := rows.Scan(&scope, &key, &n); err != nil {
			return NavCounts{}, err
		}
		if scope == ScopeGlobal {
			key = ScopeGlobal
		}
		out.ByProject[key] += n
	}
	return out, rows.Err()
}
