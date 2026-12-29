package recall

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

const routeTwoStageShortlistMax = 6

// RouteResult describes which external projects (if any) are relevant to the current prompt.
type RouteResult struct {
	Targets      []store.ProjectRecord `json:"targets,omitempty"`
	Source       string                `json:"source"` // none | local | jev
	CurrentIsHub bool                  `json:"current_is_hub"`
	RouteNoul    float64               `json:"route_noul,omitempty"`
	// Confident is true when Targets came from high-confidence local matches or Jev semantic routing,
	// and false when they are weak local term hits kept only as a fallback.
	Confident bool `json:"confident,omitempty"`
}

// RouteProjects determines whether the current prompt refers to one or more other registered projects.
// Fast path: high-confidence local key/name/alias match (0 extra network latency).
// Ambiguous short-term local hits in decision mode are passed as hints to Jev instead of blind short-circuiting.
// Semantic path: Jev decision-model routing over the active project registry (always enabled in hub dirs when decision mode is active).
func (e *Engine) RouteProjects(ctx context.Context, currentProjectKey, query, modeOverride string) RouteResult {
	return e.routeProjects(ctx, currentProjectKey, query, modeOverride, nil)
}

func (e *Engine) routeProjects(ctx context.Context, currentProjectKey, query, modeOverride string, batch *routeBatch) RouteResult {
	if !e.cfg.Recall.CrossProject {
		return RouteResult{Source: "none"}
	}
	limit := e.cfg.Recall.CrossProjectLimit
	if limit <= 0 {
		limit = config.DefaultCrossProjectLimit
	}
	if limit > 5 {
		limit = 5
	}

	var curRec store.ProjectRecord
	hasCur := false
	if currentProjectKey != "" && currentProjectKey != store.ScopeGlobal {
		if rec, err := e.store.GetProjectByKey(currentProjectKey); err == nil {
			curRec = rec
			hasCur = true
		}
	}
	isHub := hasCur && curRec.Role == project.RoleHub

	mode := e.cfg.Recall.Mode
	if modeOverride == "local" || modeOverride == "decision" {
		mode = modeOverride
	}

	// Step 1: Zero-latency local match on key / project name / aliases.
	var weakHintKeys map[string]bool
	all, listErr := e.store.ListProjectRecords("", project.StatusActive)
	if localScored := store.MatchActiveProjects(all, query, currentProjectKey, limit); len(localScored) > 0 {
		var highTargets []store.ProjectRecord
		var allTargets []store.ProjectRecord
		for _, m := range localScored {
			if !e.realmAllows(curRec.Realm, m.Record) {
				continue
			}
			allTargets = append(allTargets, m.Record)
			if m.HighConfidence {
				highTargets = append(highTargets, m.Record)
			} else {
				if weakHintKeys == nil {
					weakHintKeys = make(map[string]bool)
				}
				weakHintKeys[m.Record.Key] = true
			}
		}
		// High-confidence distinctive matches always take the 0ms fast path.
		if len(highTargets) > 0 {
			return RouteResult{
				Targets:      highTargets,
				Source:       "local",
				CurrentIsHub: isHub,
				Confident:    true,
			}
		}
		// In local mode (or when decision API key is absent), fall back to all local matches.
		if mode != "decision" {
			return RouteResult{
				Targets:      allTargets,
				Source:       "local",
				CurrentIsHub: isHub,
			}
		}
		apiKey, _ := e.cfg.ResolveRecallAPIKey(e.homeDir)
		if apiKey == "" {
			return RouteResult{
				Targets:      allTargets,
				Source:       "local",
				CurrentIsHub: isHub,
			}
		}
		// In decision mode with an API key, let Jev confirm ambiguous short-term local hits
		// (e.g., repo named "api" or "notion" appearing in an unrelated coding prompt).
	}

	// Step 2: Optional Jev semantic routing over registered projects.
	if mode != "decision" {
		return RouteResult{Source: "none", CurrentIsHub: isHub}
	}
	fullSemanticRoute := (isHub && e.cfg.Recall.HubRouteAll) || (!isHub && e.cfg.Recall.ProjectJevRoute)
	if !fullSemanticRoute && len(weakHintKeys) == 0 {
		return RouteResult{Source: "none", CurrentIsHub: isHub}
	}

	if listErr != nil {
		// Preserve the semantic path's second chance after a transient read error.
		all, _ = e.store.ListProjectRecords("", project.StatusActive)
	}
	candidates := e.buildRoutingProjectPool(all, curRec, hasCur, currentProjectKey, weakHintKeys, !fullSemanticRoute)
	targets, noul, err := e.routeProjectsWithJev(ctx, curRec, hasCur, currentProjectKey, query, limit, weakHintKeys, candidates, batch)
	targets = e.filterRealm(curRec.Realm, targets)
	if err != nil || len(targets) == 0 {
		return RouteResult{Source: "none", CurrentIsHub: isHub, RouteNoul: noul}
	}
	return RouteResult{
		Targets:      targets,
		Source:       "jev",
		CurrentIsHub: isHub,
		RouteNoul:    noul,
		Confident:    true,
	}
}

// realmAllows applies the realm hard boundary unless recall.enforce_realm is disabled (or --cross-realm is used).
func (e *Engine) realmAllows(currentRealm string, target store.ProjectRecord) bool {
	return !e.cfg.Recall.EnforceRealm || store.AllowsCrossProjectRealm(currentRealm, target.Realm)
}

func (e *Engine) filterRealm(currentRealm string, recs []store.ProjectRecord) []store.ProjectRecord {
	out := recs[:0:0]
	for _, r := range recs {
		if e.realmAllows(currentRealm, r) {
			out = append(out, r)
		}
	}
	return out
}

type projectCandidateState struct {
	Name           string `json:"name"`
	Role           string `json:"role"`
	Aliases        string `json:"aliases,omitempty"`
	Summary        string `json:"summary,omitempty"`
	LocalMatchHint bool   `json:"local_match_hint,omitempty"`
}

type projectCandidateEntry struct {
	ShortID string
	Rec     store.ProjectRecord
	Hint    bool
}

func (e *Engine) routeProjectsWithJev(ctx context.Context, curRec store.ProjectRecord, hasCur bool, currentProjectKey, query string, limit int, weakHintKeys map[string]bool, candidates []store.ProjectRecord, batch *routeBatch) ([]store.ProjectRecord, float64, error) {
	if len(candidates) == 0 {
		return nil, 0, nil
	}
	apiKey, _ := e.cfg.ResolveRecallAPIKey(e.homeDir)
	if apiKey == "" {
		return nil, 0, errors.New("missing recall API key")
	}
	query, err := outboundQuery(query, 0)
	if err != nil {
		return nil, 0, err
	}

	entries := make([]projectCandidateEntry, 0, len(candidates))
	for i, p := range candidates {
		entries = append(entries, projectCandidateEntry{
			ShortID: formatShortID("P", i+1),
			Rec:     p,
			Hint:    weakHintKeys[p.Key],
		})
	}

	minNoul := e.cfg.Recall.MinNoul
	if minNoul <= 0 || minNoul >= 1 {
		minNoul = config.DefaultMinNoul
	}

	needsQ := buildNeedsProjectQuestion(curRec, hasCur)

	// Strategy A: Pool <= 24 -> single round-trip with `needs_project` + parallel `fit::Pxx` Noul per project.
	if len(entries) <= directNoulPoolCap {
		state := buildProjectRouteState(curRec, hasCur, query, entries)
		questions := map[string]any{
			"needs_project": needsQ,
		}
		for _, ent := range entries {
			questions["fit::"+ent.ShortID] = buildProjectFitNoulQuestion(ent.ShortID)
		}
		payload := map[string]any{
			"model":     e.cfg.Recall.Model,
			"state":     state,
			"questions": questions,
		}
		resp, err := e.callSystemOne(ctx, apiKey, stageRoute, payload)
		if err != nil {
			return nil, 0, err
		}
		needsAns, ok := resp.Answers["needs_project"]
		if !ok {
			return nil, 0, errors.New("jev route response missing needs_project")
		}
		if needsAns.Noul < minNoul {
			return nil, needsAns.Noul, nil
		}

		type scored struct {
			rec     store.ProjectRecord
			fitNoul float64
		}
		ranked := make([]scored, 0, len(entries))
		for _, ent := range entries {
			fit := lookupAnswerNoul(resp.Answers, "fit::"+ent.ShortID, ent.Rec.Key)
			ranked = append(ranked, scored{rec: ent.Rec, fitNoul: fit})
		}
		sort.Slice(ranked, func(i, j int) bool {
			if ranked[i].fitNoul != ranked[j].fitNoul {
				return ranked[i].fitNoul > ranked[j].fitNoul
			}
			return ranked[i].rec.UpdatedAt > ranked[j].rec.UpdatedAt
		})

		var out []store.ProjectRecord
		for _, item := range ranked {
			if item.fitNoul < minNoul {
				break
			}
			out = append(out, item.rec)
			if len(out) >= limit {
				break
			}
		}
		return out, needsAns.Noul, nil
	}

	// Strategy B: Large project registry (> 24) -> Pass 1 Choice with null criteria + Pass 2 parallel Noul verification.
	statePass1 := buildProjectRouteState(curRec, hasCur, query, entries)
	choiceCriteria := make(map[string]any, len(entries))
	for _, ent := range entries {
		choiceCriteria[ent.ShortID] = nil
	}
	payload1 := map[string]any{
		"model": e.cfg.Recall.Model,
		"state": statePass1,
		"questions": map[string]any{
			"needs_project": needsQ,
			"target_project": map[string]any{
				"type":         "choice",
				"instructions": "Which registered project in `projects` is most directly targeted or referenced by `user_prompt`?",
				"criteria":     choiceCriteria,
			},
		},
	}
	resp1, err := e.routeFirstPass(ctx, apiKey, currentProjectKey, query, payload1, batch)
	if err != nil {
		return nil, 0, err
	}
	needsAns, ok := resp1.Answers["needs_project"]
	if !ok {
		return nil, 0, errors.New("jev route response missing needs_project")
	}
	if needsAns.Noul < minNoul {
		return nil, needsAns.Noul, nil
	}

	rankAns := resp1.Answers["target_project"]
	type coarseProj struct {
		ent  projectCandidateEntry
		prob float64
	}
	coarse := make([]coarseProj, 0, len(entries))
	for _, ent := range entries {
		p := lookupChoiceProb(rankAns.Probabilities, ent.ShortID, ent.Rec.Key)
		coarse = append(coarse, coarseProj{ent: ent, prob: p})
	}
	sort.Slice(coarse, func(i, j int) bool {
		if coarse[i].prob != coarse[j].prob {
			return coarse[i].prob > coarse[j].prob
		}
		return coarse[i].ent.Rec.UpdatedAt > coarse[j].ent.Rec.UpdatedAt
	})

	shortlistK := limit * 3
	if shortlistK > routeTwoStageShortlistMax {
		shortlistK = routeTwoStageShortlistMax
	}
	if shortlistK > len(coarse) {
		shortlistK = len(coarse)
	}

	if shortlistK > 0 && hasRemainingBudget(ctx, pass2MinRemainingBudget) {
		shortEntries := make([]projectCandidateEntry, 0, shortlistK)
		for i := 0; i < shortlistK; i++ {
			if i >= limit && coarse[i].prob < 0.01 {
				break
			}
			shortEntries = append(shortEntries, coarse[i].ent)
		}
		statePass2 := buildProjectRouteState(curRec, hasCur, query, shortEntries)
		q2 := make(map[string]any, len(shortEntries))
		for _, ent := range shortEntries {
			q2["fit::"+ent.ShortID] = buildProjectFitNoulQuestion(ent.ShortID)
		}
		if resp2, err2 := e.callSystemOne(ctx, apiKey, stageRoute, map[string]any{
			"model":     e.cfg.Recall.Model,
			"state":     statePass2,
			"questions": q2,
		}); err2 == nil {
			type verified struct {
				rec     store.ProjectRecord
				fitNoul float64
			}
			ver := make([]verified, 0, len(shortEntries))
			for _, ent := range shortEntries {
				fit := lookupAnswerNoul(resp2.Answers, "fit::"+ent.ShortID, ent.Rec.Key)
				ver = append(ver, verified{rec: ent.Rec, fitNoul: fit})
			}
			sort.Slice(ver, func(i, j int) bool {
				if ver[i].fitNoul != ver[j].fitNoul {
					return ver[i].fitNoul > ver[j].fitNoul
				}
				return ver[i].rec.UpdatedAt > ver[j].rec.UpdatedAt
			})
			var out []store.ProjectRecord
			for _, v := range ver {
				if v.fitNoul < minNoul {
					break
				}
				out = append(out, v.rec)
				if len(out) >= limit {
					break
				}
			}
			return out, needsAns.Noul, nil
		}
	}

	// Pass 1 relative probability fallback when Pass 2 budget is tight.
	var out []store.ProjectRecord
	if len(coarse) > 0 {
		topProb := coarse[0].prob
		minProb := topProb * 0.35
		if minProb < 0.15 {
			minProb = 0.15
		}
		for i := 0; i < len(coarse) && len(out) < limit; i++ {
			if i > 0 && coarse[i].prob < minProb {
				break
			}
			if i == 0 && coarse[i].prob < 0.05 {
				break
			}
			out = append(out, coarse[i].ent.Rec)
		}
	}
	return out, needsAns.Noul, nil
}

func (ent projectCandidateEntry) state() projectCandidateState {
	return projectCandidateState{
		Name:           ent.Rec.Name,
		Role:           ent.Rec.Role,
		Aliases:        strings.TrimSpace(ent.Rec.Aliases),
		Summary:        strings.TrimSpace(ent.Rec.Summary),
		LocalMatchHint: ent.Hint,
	}
}

func buildProjectRouteState(curRec store.ProjectRecord, hasCur bool, query string, entries []projectCandidateEntry) map[string]any {
	state := map[string]any{"user_prompt": strings.TrimSpace(query)}
	if len(entries) > directNoulPoolCap {
		rows := make(map[string][5]any, len(entries))
		for _, ent := range entries {
			s := ent.state()
			rows[ent.ShortID] = [5]any{s.Name, s.Role, s.Aliases, s.Summary, s.LocalMatchHint}
		}
		state["project_columns"] = []string{"name", "role", "aliases", "summary", "local_match_hint"}
		state["projects"] = rows
	} else {
		projMap := make(map[string]projectCandidateState, len(entries))
		for _, ent := range entries {
			projMap[ent.ShortID] = ent.state()
		}
		state["projects"] = projMap
	}
	if hasCur {
		state["current_workspace"] = workspaceContext{
			Project: curRec.Name,
			Role:    curRec.Role,
			Summary: strings.TrimSpace(curRec.Summary),
		}
	}
	return state
}

func buildNeedsProjectQuestion(curRec store.ProjectRecord, hasCur bool) map[string]any {
	noulInstr := "Is `user_prompt` explicitly targeting, dispatching work for, or asking to reference one or more projects in `projects` (rather than only talking about `current_workspace` or general tools)?"
	if hasCur && curRec.Role == project.RoleHub {
		noulInstr = "The user is working inside multi-project workspace hub `current_workspace`. Does `user_prompt` refer to or target one or more specific subprojects or reference repositories in `projects`?"
	}
	return map[string]any{
		"type":         "noul",
		"instructions": noulInstr,
		"criteria": map[string]string{
			"true":  "The prompt clearly refers to, targets, or asks to reference at least one specific listed project.",
			"false": "The prompt is general, refers only to current_workspace, or merely uses a generic tech word (e.g. 'api', 'notion', 'sync') that happens to resemble a repo name.",
		},
	}
}

func buildProjectFitNoulQuestion(shortID string) map[string]any {
	return map[string]any{
		"type":         "noul",
		"instructions": fmt.Sprintf("Does `user_prompt` target, ask about or reference `projects.%s`?", shortID),
		"criteria": map[string]string{
			"true":  "Specifically refers to or needs this project.",
			"false": "Unrelated or incidental keyword overlap.",
		},
	}
}

func (e *Engine) buildRoutingProjectPool(all []store.ProjectRecord, curRec store.ProjectRecord, hasCur bool, currentProjectKey string, weakHintKeys map[string]bool, hintsOnly bool) []store.ProjectRecord {
	const capN = 120

	seen := make(map[string]bool)
	var hinted []store.ProjectRecord
	var prioritized []store.ProjectRecord
	var others []store.ProjectRecord

	for _, p := range all {
		if p.Key == currentProjectKey || p.Key == "" || p.Key == store.ScopeGlobal {
			continue
		}
		// Projects outside the current realm are never even shown to the routing model.
		if !e.realmAllows(curRec.Realm, p) {
			continue
		}
		if seen[p.Key] {
			continue
		}
		seen[p.Key] = true
		if weakHintKeys[p.Key] {
			hinted = append(hinted, p)
		} else if hintsOnly {
			continue
		} else if hasCur && curRec.Role == project.RoleHub && (p.ParentKey == curRec.Key || (curRec.Root != "" && project.IsSubPath(curRec.Root, p.Root))) {
			prioritized = append(prioritized, p)
		} else {
			others = append(others, p)
		}
	}

	pool := append(hinted, prioritized...)
	pool = append(pool, others...)
	if len(pool) > capN {
		pool = pool[:capN]
	}
	return pool
}

const (
	writeRouteMaxCandidates = 12
	writeRouteMinThreshold  = 0.65
	writeRouteTimeout       = 3 * time.Second
)

// ConfirmWriteTargetsWithJev uses the configured decision model (Jev) to verify whether a
// conversation transcript (without direct modified-file proof) genuinely establishes durable
// changes, plans, or decisions belonging to any of the candidate writable projects — filtering
// out reference-only mentions and comparisons.
func (e *Engine) ConfirmWriteTargetsWithJev(ctx context.Context, curRec store.ProjectRecord, hasCur bool, transcript string, candidates []store.ProjectRecord) ([]store.ProjectRecord, error) {
	if e.cfg.Recall.Mode != "decision" {
		return nil, errors.New("decision recall mode disabled")
	}
	apiKey, _ := e.cfg.ResolveRecallAPIKey(e.homeDir)
	if apiKey == "" {
		return nil, errors.New("missing recall API key")
	}
	if len(candidates) == 0 {
		return nil, nil
	}

	if len(candidates) > writeRouteMaxCandidates {
		candidates = candidates[:writeRouteMaxCandidates]
	}
	entries := make([]projectCandidateEntry, 0, len(candidates))
	projMap := make(map[string]projectCandidateState, len(candidates))
	for i, p := range candidates {
		sid := formatShortID("P", i+1)
		entry := projectCandidateEntry{ShortID: sid, Rec: p}
		entries = append(entries, entry)
		projMap[sid] = entry.state()
	}

	excerpt, err := outboundQuery(compactTranscriptForJev(transcript, 3000), 0)
	if err != nil {
		return nil, err
	}
	state := map[string]any{
		"transcript": excerpt,
		"projects":   projMap,
	}
	if hasCur {
		state["current_workspace"] = workspaceContext{
			Project: curRec.Name,
			Role:    curRec.Role,
			Summary: strings.TrimSpace(curRec.Summary),
		}
	}

	questions := map[string]any{
		"has_cross_project_write": map[string]any{
			"type":         "noul",
			"instructions": "Does `transcript` establish durable decisions, modifications, bugfixes/pitfalls, conventions, or agreed plans that BELONG TO one or more projects in `projects` (rather than only working on `current_workspace` or merely citing another project as a reference/comparison)?",
			"criteria": map[string]string{
				"true":  "The conversation is directly modifying, planning, debugging, or making durable decisions for at least one listed project in `projects` (including assistant summaries stating what was changed or decided for that project).",
				"false": "The conversation is only about `current_workspace`, or only cites a listed project as inspiration, comparison, or upstream reference while modifying `current_workspace`.",
			},
		},
	}
	for _, ent := range entries {
		questions["write::"+ent.ShortID] = map[string]any{
			"type":         "noul",
			"instructions": fmt.Sprintf("Should durable memory from `transcript` be WRITTEN into project `projects.%s`?", ent.ShortID),
			"criteria": map[string]string{
				"true":  "The transcript directly modifies, configures, debugs, plans, or establishes durable rules/decisions specifically for this project.",
				"false": "This project is unrelated, only incidentally mentioned, or only used as a reference/comparison while working on another project.",
			},
		}
	}

	reqCtx := ctx
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	reqCtx, cancel := context.WithTimeout(reqCtx, writeRouteTimeout)
	defer cancel()

	resp, err := e.callSystemOne(reqCtx, apiKey, stageWrite, map[string]any{
		"model":     e.cfg.Recall.Model,
		"state":     state,
		"questions": questions,
	})
	if err != nil {
		return nil, err
	}

	threshold := e.cfg.Recall.MinNoul
	if threshold < writeRouteMinThreshold || threshold >= 1 {
		threshold = writeRouteMinThreshold
	}
	gateAns, ok := resp.Answers["has_cross_project_write"]
	if !ok {
		return nil, errors.New("jev write-route response missing has_cross_project_write")
	}
	if gateAns.Noul < threshold {
		return nil, nil
	}

	type scored struct {
		rec  store.ProjectRecord
		noul float64
	}
	var ranked []scored
	for _, ent := range entries {
		score := lookupAnswerNoul(resp.Answers, "write::"+ent.ShortID, ent.Rec.Key)
		if score >= threshold {
			ranked = append(ranked, scored{rec: ent.Rec, noul: score})
		}
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].noul != ranked[j].noul {
			return ranked[i].noul > ranked[j].noul
		}
		return ranked[i].rec.UpdatedAt > ranked[j].rec.UpdatedAt
	})
	out := make([]store.ProjectRecord, 0, len(ranked))
	for _, item := range ranked {
		out = append(out, item.rec)
	}
	return out, nil
}

func compactTranscriptForJev(text string, maxRunes int) string {
	s := strings.TrimSpace(text)
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	headLen := maxRunes / 3
	tailLen := maxRunes - headLen
	return string(runes[:headLen]) + "\n...\n" + string(runes[len(runes)-tailLen:])
}
