package recall

import (
	"context"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
)

// A request-local snapshot. Never cache model decisions across turns, projects
// or changes in the set of already delivered cards.
type routeBatch struct {
	query, static string
	exclude       map[string]bool
	pool          []store.Fact
	lexicalHits   int
	response      *systemOneResponse
}

func (e *Engine) poolCap() int {
	if n := e.cfg.Recall.MaxCandidates; n > 0 && n <= 255 {
		return n
	}
	return config.DefaultMaxCandidates
}

func factEntries(candidates []store.Fact, projectKey string, projectNames map[string]string) []candidateEntry {
	entries := make([]candidateEntry, 0, len(candidates))
	for i, f := range candidates {
		entries = append(entries, candidateEntry{
			ShortID: formatShortID("M", i+1),
			Scope:   formatFactScope(f, projectKey, projectNames),
			Fact:    f,
		})
	}

	return entries
}

func rankingQuestions(entries []candidateEntry) map[string]any {
	criteria := make(map[string]any, len(entries))
	for _, ent := range entries {
		criteria[ent.ShortID] = nil
	}
	return map[string]any{
		"needs_memory": buildNeedsMemoryQuestion(),
		"rank": map[string]any{
			"type":         "choice",
			"instructions": "Which candidate in `candidates` is most directly relevant and helpful for answering `user_prompt` in `workspace`?",
			"criteria":     criteria,
		},
	}
}

// Large registries and large pools both need a Choice pass. Ask both sets of
// questions together, with only global/current facts. The route is authoritative:
// any external target requires rebuilding and ranking its own eligible pool.
func (e *Engine) routeFirstPass(ctx context.Context, key, projectKey, outbound string, route map[string]any, b *routeBatch) (systemOneResponse, error) {
	if b == nil || e.poolCap() <= directNoulPoolCap || e.poolCap() > config.DefaultMaxCandidates {
		return e.callSystemOne(ctx, key, stageRoute, route)
	}
	pool, hits, err := e.buildCandidatePool(ctx, projectKey, nil, b.query, e.poolCap(), b.exclude, b.static)
	if err != nil || len(pool) <= directNoulPoolCap {
		return e.callSystemOne(ctx, key, stageRoute, route)
	}
	entries := factEntries(pool, projectKey, nil)
	state := buildFactRecallState(e.resolveWorkspaceContext(projectKey), outbound, entries, time.Now())
	questions := rankingQuestions(entries)
	projects, ok := route["state"].(map[string]any)
	routeQuestions, valid := route["questions"].(map[string]any)
	if !ok || !valid {
		return e.callSystemOne(ctx, key, stageRoute, route)
	}
	for k, v := range projects {
		state[k] = v
	}
	for k, v := range routeQuestions {
		questions[k] = v
	}
	combined, err := e.callSystemOne(ctx, key, stageShared, map[string]any{"model": e.cfg.Recall.Model, "state": state, "questions": questions})
	if err != nil {
		if status, ok := err.(*decisionHTTPError); ok && ctx.Err() == nil && (status.code == 400 || status.code == 413 || status.code == 422) {
			return e.callSystemOne(ctx, key, stageRoute, route)
		}
		return systemOneResponse{}, err
	}
	needsProject, ok := combined.Answers["needs_project"]
	if !ok || needsProject.Type == "choice" || (needsProject.Noul >= e.cfg.Recall.MinNoul && len(combined.Answers["target_project"].Probabilities) == 0) {
		return e.callSystemOne(ctx, key, stageRoute, route)
	}
	needs, ok := combined.Answers["needs_memory"]
	if ok && needs.Type != "choice" && (needs.Noul < e.cfg.Recall.MinNoul || len(combined.Answers["rank"].Probabilities) > 0) {
		b.pool, b.lexicalHits, b.response = pool, hits, &combined
	}
	return combined, nil
}
