package shared

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Zker67/pro-memory/internal/history"
	"github.com/Zker67/pro-memory/internal/historymatch"
	"github.com/Zker67/pro-memory/internal/redact"
	"github.com/Zker67/pro-memory/internal/store"
)

// WithHistoryScope is called by a trusted launcher only. Do not mutate the
// service used for ordinary project reads or proposals.
func (s *Service) WithHistoryScope(maxScope string) *Service {
	copy := *s
	copy.historyScope = maxScope
	return &copy
}

var (
	errFind         = errors.New("请提供有效的查询条件，每页不超过 20 条")
	errHistoryScope = errors.New("历史查询范围无效或超出当前授权")
)

// FindSources is shared with the tool schema. Omitting source searches all readers.
func FindSources() []string {
	return []string{"memory", "profile", "fact", "native", "history"}
}

func (s *Service) validateFind(in *FindInput) error {
	in.Query = strings.TrimSpace(in.Query)
	if in.Query == "" || !utf8.ValidString(in.Query) || strings.IndexByte(in.Query, 0) >= 0 || utf8.RuneCountInString(in.Query) > 256 ||
		in.Limit < 0 || in.Limit > 20 || in.Offset < 0 || in.Source != "" && !slices.Contains(FindSources(), in.Source) {
		return errFind
	}
	if in.Limit == 0 {
		in.Limit = 8
	}
	if err := checkAgent(in.Agent); err != nil {
		return err
	}
	if in.Kind != "" || in.Sort != "" || in.Days != 0 {
		if in.Source != "native" || !in.nativeInput().query().ValidFilters() {
			return errFind
		}
	}
	if in.PromptsOnly {
		if in.Source != "" && in.Source != "history" {
			return errFind
		}
		in.Source = "history"
	}
	if in.Agent != "" && (in.Source == "memory" || in.Source == "profile" || in.Source == "fact") {
		return errFind
	}
	scopes := []string{"project", "realm", "all"}
	ceiling := s.historyScope
	if ceiling == "" {
		ceiling = "project"
	}
	if in.Scope == "" {
		in.Scope = ceiling
	}
	if n := slices.Index(scopes, in.Scope); n < 0 || n > slices.Index(scopes, ceiling) {
		return errHistoryScope
	}
	if in.Source == "" || in.Source == "history" {
		if in.Source == "history" && s.current.Key == "" && in.Scope != "all" {
			return errProject
		}
		if _, err := historymatch.New(in.Query, in.Exact); err != nil {
			return err
		}
	}
	return nil
}

// The memory filter combines two existing readers. Keep their original
// hit types for exact reads and let the same interleaver handle pagination.
func (in FindInput) includes(source string) bool {
	if in.Source == "memory" {
		return source == "profile" || source == "fact"
	}
	return in.Source == "" || in.Source == source
}

// Each source keeps its own ranking. The first page interleaves the top
// results so a long transcript cannot crowd every memory out of the response.
func (s *Service) Find(ctx context.Context, in FindInput) (FindPage, error) {
	out := FindPage{Items: []FindHit{}}
	if err := s.validateFind(&in); err != nil {
		return out, err
	}
	if _, err := s.config(); err != nil {
		return out, err
	}
	out.Scope = in.Scope
	// A launcher's history ceiling alone never widens native access.
	if s.nativeScope != "" {
		scope, err := s.nativeRange(in.Scope)
		if err != nil {
			return out, err
		}
		s = s.WithNativeScope(scope)
	}
	q := findQuery{ctx: ctx, s: s, in: in}
	// History runs last so its final registry and active-root checks also
	// cover time spent scanning authorized documents.
	groups := make([]findGroup, 0, 4)
	for _, source := range []struct {
		key     string
		enabled bool
		load    findLoader
	}{
		{"fact", in.Agent == "", q.facts},
		{"profile", in.Agent == "", q.profile},
		{"native", true, q.native},
		{"history", s.current.Key != "" || in.Scope == "all", q.history},
	} {
		if !source.enabled || !in.includes(source.key) {
			continue
		}
		items, total, err := source.load(0, in.Limit)
		if ctx.Err() != nil {
			return FindPage{}, ctx.Err()
		}
		if err != nil {
			if in.Source == source.key || errors.Is(err, errSource) || errors.Is(err, errDisabled) {
				return FindPage{}, err
			}
			q.unavailable = append(q.unavailable, source.key)
		} else if total > 0 {
			groups = append(groups, findGroup{total: total, items: items, load: source.load})
		}
	}
	if err := out.merge(groups, in.Offset, in.Limit); err != nil {
		return FindPage{}, err
	}
	out.Unavailable, out.NativeGaps = q.unavailable, q.gaps
	out.CodexStatus, out.GrokStatus = q.snapshot.CodexStatus, q.snapshot.GrokStatus
	out.DiscoveryIncomplete = q.snapshot.DiscoveryIncomplete
	if err := q.snapshot.verify(ctx, s); err != nil {
		return FindPage{}, err
	}
	return out, nil
}

type findQuery struct {
	ctx         context.Context
	s           *Service
	in          FindInput
	unavailable []string
	gaps        []NativeGap
	snapshot    nativeSnapshot
}

// Trace pages may combine references from different clients.
func (s *Service) checkVisibility(ctx context.Context, grants []string) error {
	if len(grants) > 0 {
		state, err := s.Settings(ctx)
		if err != nil {
			return err
		}
		for _, id := range grants {
			if !slices.ContainsFunc(state.Grants, func(g Grant) bool { return g.ID == id }) {
				// An agent-specific alias may have been folded into a single
				// shared instruction in the unfiltered overview.
				if _, err := s.grant(ctx, id); err != nil {
					return errSource
				}
			}
		}
	}
	if _, err := s.config(); err != nil {
		return err
	}
	return ctx.Err()
}

func (q *findQuery) profile(_, _ int) ([]FindHit, int, error) {
	s, in := q.s, q.in

	text, err := store.ReadOpeningProfile(s.home)
	if err != nil {
		return nil, 0, errStore
	}
	text = redact.Sanitize(text)
	if !strings.Contains(strings.ToLower(text), strings.ToLower(in.Query)) {
		return nil, 0, nil
	}
	excerpt, offset := shortMatch(text, in.Query)
	return []FindHit{{Source: "profile", Title: "开场全局档案", Snippet: excerpt, CharOffset: offset}}, 1, nil
}

func (q *findQuery) facts(offset, limit int) ([]FindHit, int, error) {
	ctx, s, in := q.ctx, q.s, q.in

	page, err := s.Search(ctx, SearchInput{Query: in.Query, Limit: limit, Offset: offset})
	if err != nil {
		return nil, 0, err
	}
	facts := make([]FindHit, 0, len(page.Items))
	for _, f := range page.Items {
		text, _ := shortMatch(f.Content, in.Query)
		title := "项目记忆"
		if f.Scope == store.ScopeGlobal {
			title = "全局记忆"
		}
		facts = append(facts, FindHit{Source: "fact", Title: title, ID: f.ID, Kind: f.Category, Version: f.Version, ProjectKey: f.ProjectKey, Snippet: text, UpdatedAt: f.UpdatedAt})
	}
	return facts, page.Total, nil
}

func (in FindInput) nativeInput() NativeInput {
	return NativeInput{Query: in.Query, Kind: in.Kind, Sort: in.Sort, Days: in.Days}
}

func (q *findQuery) native(_, _ int) ([]FindHit, int, error) {
	ctx, s, in := q.ctx, q.s, q.in

	matches, err := s.nativeMatches(ctx, in.Agent, in.nativeInput().query())
	if err != nil {
		return nil, 0, err
	}
	q.snapshot = matches
	if matches.Unavailable > 0 || matches.Skipped > 0 {
		q.gaps = matches.NativeGaps
		q.unavailable = append(q.unavailable, "native")
	}
	native := make([]FindHit, 0, len(matches.Items))
	for _, m := range matches.Items {
		native = append(native, FindHit{Source: "native", Reference: m.Reference, Kind: m.Kind, HasMemory: m.HasMemory, MemoryOffset: m.MemoryOffset, Agent: m.Agent, ProjectKey: m.ProjectKey, Grant: m.Grant, Ref: m.Ref, Title: m.Title, Snippet: m.Snippet, CharOffset: m.CharOffset, UpdatedAt: m.UpdatedAt, Version: m.Version})
	}
	return native, len(native), nil
}

func (q *findQuery) history(offset, limit int) ([]FindHit, int, error) {
	ctx, s, in := q.ctx, q.s, q.in

	r, err := history.NewPinned(s.home, s.current, in.Scope)
	if err != nil {
		return nil, 0, err
	}
	hits, err := r.Search(ctx, history.SearchInput{ListInput: history.ListInput{Limit: limit, Offset: offset, Filter: history.Filter{Agent: in.Agent}, IncludeDuplicates: in.IncludeDuplicates}, Query: in.Query, PromptsOnly: in.PromptsOnly, Exact: in.Exact})
	if err != nil {
		return nil, 0, err
	}
	rows := make([]FindHit, 0, len(hits.Sessions))
	for _, h := range hits.Sessions {
		rows = append(rows, FindHit{Source: "history", Kind: h.MatchRole, Title: h.Title, Agent: h.Agent, Snippet: h.Snippet, Session: h.Ref, MessageID: h.MessageID, CharOffset: h.CharOffset, ProjectKey: h.Project, UpdatedAt: h.LastTS, Relaxed: h.Relaxed})
	}
	return rows, hits.Total, nil
}

func shortMatch(body, query string) (string, int) {
	lower := strings.ToLower(body)
	start := 0
	if i := strings.Index(lower, strings.ToLower(query)); i > 0 {
		start = max(0, utf8.RuneCountInString(lower[:i])-42)
	}
	text := []rune(body)
	return string(text[start:min(start+160, len(text))]), start
}
