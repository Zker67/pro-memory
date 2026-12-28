package recall

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/store"
)

// Only standalone qualified identifiers, optionally wrapped in a lookup
// request. Free-form instructions and ambiguous project names stay semantic.
var identifierLookup = regexp.MustCompile(`(?i)^(?:查一下|查下|回忆一下|查询|lookup |look up )?\s*([a-z][a-z0-9]*(?:[._-][a-z0-9]+)+)\s*(?:的记忆|的相关记忆|的记录|之前怎么定的)?[?？。]?$`)

func (e *Engine) lookupIdentifier(ctx context.Context, projectKey, query string, exclude map[string]bool, static string) (store.Fact, bool) {
	var none store.Fact
	match := identifierLookup.FindStringSubmatch(strings.TrimSpace(query))
	if len(match) == 0 || len(match[1]) < 8 || projectKey == "" || projectKey == store.ScopeGlobal {
		return none, false
	}
	term := match[1]
	if route := e.RouteProjects(ctx, projectKey, query, "local"); route.CurrentIsHub || len(route.Targets) > 0 {
		return none, false
	}
	exact, err := e.store.ExactSearch(ctx, store.ExactSearchOptions{Query: term, ProjectKeys: []string{projectKey}, IncludeGlobal: true, Limit: 2})
	if err != nil || exact.Total != 1 || len(exact.Hits) != 1 {
		return none, false
	}
	f := exact.Hits[0].Fact
	if f.Scope != store.ScopeProject || f.ProjectKey != projectKey || exclude[f.ID] || f.IsExpiredPlanned(time.Now().Unix()) {
		return none, false
	}
	if !regexp.MustCompile(`(?:^|[^a-zA-Z0-9_.-])` + regexp.QuoteMeta(term) + `(?:$|[^a-zA-Z0-9_.-])`).MatchString(f.Content) {
		return none, false
	}
	// Preserve the configured lexical threshold and static-context exclusion.
	facts, err := e.recallLocal(ctx, projectKey, nil, term, 1, exclude, static)
	if err != nil || len(facts) != 1 || facts[0].ID != f.ID {
		return none, false
	}
	return facts[0], true
}
