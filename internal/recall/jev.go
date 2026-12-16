package recall

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
)

const (
	// directNoulPoolCap is the pool size up to which we score every candidate in parallel
	// using independent Noul questions in a single round-trip (eliminating Choice zero-sum
	// competition and unreliable Score counting).
	directNoulPoolCap = 24

	// twoStageShortlistMax caps how many Choice top candidates enter Pass 2 Noul verification.
	twoStageShortlistMax = 8

	// pass2MinRemainingBudget ensures Pass 2 only runs when enough ctx budget remains
	// so it never pushes the overall hook over its hard deadline.
	pass2MinRemainingBudget = 250 * time.Millisecond
)

// CandidateTrace records per-candidate decision scoring for `--explain` diagnostics.
type CandidateTrace struct {
	ID         string  `json:"id"`
	ShortID    string  `json:"short_id"`
	Scope      string  `json:"scope"`
	Category   string  `json:"category"`
	FitNoul    float64 `json:"fit_noul,omitempty"`
	ChoiceProb float64 `json:"choice_prob,omitempty"`
	Selected   bool    `json:"selected"`
	Preview    string  `json:"preview"`
}

// DecisionTrace captures execution telemetry for `pro-memory search --explain` and evaluation.
type DecisionTrace struct {
	Strategy          string           `json:"strategy"` // direct_noul | two_stage_noul | choice_fallback | single_candidate | local
	PoolSize          int              `json:"pool_size"`
	HybridLexicalHits int              `json:"hybrid_lexical_hits,omitempty"`
	Passes            int              `json:"passes"`
	ElapsedMS         int64            `json:"elapsed_ms"`
	RouteElapsedMS    int64            `json:"route_elapsed_ms,omitempty"`
	RouteNoul         float64          `json:"route_noul,omitempty"`
	Candidates        []CandidateTrace `json:"candidates,omitempty"`
}

// Result describes recalled facts along with which engine produced them.
type Result struct {
	Facts          []store.Fact          `json:"facts"`
	ModeUsed       string                `json:"mode_used"`                 // local | decision | local (fallback)
	DecisionNoul   float64               `json:"decision_noul,omitempty"`   // 0..1 when decision model evaluated
	FallbackErr    string                `json:"fallback_err,omitempty"`
	RoutedProjects []store.ProjectRecord `json:"routed_projects,omitempty"` // external projects routed for cross-project recall
	RouteSource    string                `json:"route_source,omitempty"`    // none | local | jev
	RouteConfident bool                  `json:"route_confident,omitempty"` // routed targets are high-confidence (not weak term hits)
	ProjectNames   map[string]string     `json:"project_names,omitempty"`   // project_key -> display name for cross-project labels
	ReferenceHints []store.ProjectRecord `json:"reference_hints,omitempty"` // routed projects without recalled facts (e.g. cold/reference repos)
	Trace          *DecisionTrace        `json:"trace,omitempty"`
}

// Engine unifies programmatic local recall and decision-model (Jev) recall with graceful fallback.
type Engine struct {
	homeDir    string
	cfg        config.Config
	store      *store.Store
	httpClient *http.Client
}

func NewEngine(homeDir string, cfg config.Config, st *store.Store) *Engine {
	timeout := time.Duration(cfg.Recall.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = config.DefaultDecisionTimeoutMS * time.Millisecond
	}
	return &Engine{
		homeDir:    homeDir,
		cfg:        cfg,
		store:      st,
		httpClient: &http.Client{Timeout: timeout},
	}
}

// Recall selects up to limit relevant active facts for (projectKey, query),
// excluding any fact IDs in excludeIDs or facts already covered by staticContext.
// modeOverride may be "", "auto", "local", or "decision".
func (e *Engine) Recall(ctx context.Context, projectKey, query string, limit int, excludeIDs map[string]bool, staticContext string, modeOverride string) (Result, error) {
	started := time.Now()
	if limit <= 0 {
		limit = e.cfg.Injection.RecallLimit
		if limit <= 0 {
			limit = config.DefaultRecallLimit
		}
	}

	mode := e.cfg.Recall.Mode
	if modeOverride == "local" || modeOverride == "decision" {
		mode = modeOverride
	}

	routeStarted := time.Now()
	route := e.RouteProjects(ctx, projectKey, query, modeOverride)
	routeElapsedMS := time.Since(routeStarted).Milliseconds()

	var extraKeys []string
	projectNames := make(map[string]string)
	for _, tp := range route.Targets {
		if tp.Key != "" && tp.Key != projectKey {
			extraKeys = append(extraKeys, tp.Key)
			projectNames[tp.Key] = tp.Name
		}
	}

	var res Result
	var err error
	if mode == "decision" {
		res, err = e.recallWithJev(ctx, projectKey, extraKeys, projectNames, query, limit, excludeIDs, staticContext)
		if err != nil {
			if !e.cfg.Recall.FallbackLocal {
				return Result{
					ModeUsed:       "decision",
					FallbackErr:    err.Error(),
					RoutedProjects: route.Targets,
					RouteSource:    route.Source,
					ProjectNames:   projectNames,
					Trace: &DecisionTrace{
						Strategy:       "error",
						ElapsedMS:      time.Since(started).Milliseconds(),
						RouteElapsedMS: routeElapsedMS,
						RouteNoul:      route.RouteNoul,
					},
				}, err
			}
			// Graceful fail-over to programmatic local recall when Jev is unconfigured, offline, or slow.
			localFacts, localErr := e.recallLocal(ctx, projectKey, extraKeys, query, limit, excludeIDs, staticContext)
			if localErr != nil {
				return Result{
					ModeUsed:       "local (fallback)",
					FallbackErr:    err.Error(),
					RoutedProjects: route.Targets,
					RouteSource:    route.Source,
					ProjectNames:   projectNames,
				}, localErr
			}
			res = Result{
				Facts:       localFacts,
				ModeUsed:    "local (fallback)",
				FallbackErr: err.Error(),
				Trace: &DecisionTrace{
					Strategy:       "local",
					ElapsedMS:      time.Since(started).Milliseconds(),
					RouteElapsedMS: routeElapsedMS,
					RouteNoul:      route.RouteNoul,
				},
			}
			err = nil
		}
	} else {
		facts, localErr := e.recallLocal(ctx, projectKey, extraKeys, query, limit, excludeIDs, staticContext)
		if localErr != nil {
			return Result{ModeUsed: "local"}, localErr
		}
		res = Result{
			Facts:    facts,
			ModeUsed: "local",
			Trace: &DecisionTrace{
				Strategy:       "local",
				ElapsedMS:      time.Since(started).Milliseconds(),
				RouteElapsedMS: routeElapsedMS,
				RouteNoul:      route.RouteNoul,
			},
		}
	}

	res.Facts = collapseNearDuplicates(res.Facts)
	if res.Trace != nil {
		res.Trace.ElapsedMS = time.Since(started).Milliseconds()
		res.Trace.RouteElapsedMS = routeElapsedMS
		res.Trace.RouteNoul = route.RouteNoul
	}
	res.RoutedProjects = route.Targets
	res.RouteConfident = route.Confident && len(route.Targets) > 0
	if route.Source != "" && route.Source != "none" {
		res.RouteSource = route.Source
	}
	if len(projectNames) > 0 {
		res.ProjectNames = projectNames
	}
	if len(route.Targets) > 0 {
		res.ReferenceHints = collectMissingTargetHints(route.Targets, res.Facts, excludeIDs)
	}
	return res, err
}

func collectMissingTargetHints(targets []store.ProjectRecord, recalled []store.Fact, excludeIDs map[string]bool) []store.ProjectRecord {
	covered := make(map[string]bool, len(recalled))
	for _, f := range recalled {
		if f.Scope == store.ScopeProject && f.ProjectKey != "" {
			covered[f.ProjectKey] = true
		}
	}
	var hints []store.ProjectRecord
	for _, tp := range targets {
		if covered[tp.Key] {
			continue
		}
		if excludeIDs != nil && excludeIDs["refproj:"+tp.Key] {
			continue
		}
		if strings.TrimSpace(tp.Root) == "" && strings.TrimSpace(tp.Summary) == "" {
			continue
		}
		hints = append(hints, tp)
	}
	return hints
}

func (e *Engine) recallLocal(ctx context.Context, projectKey string, extraKeys []string, query string, limit int, excludeIDs map[string]bool, staticContext string) ([]store.Fact, error) {
	var (
		raw []store.Fact
		err error
	)
	if len(extraKeys) > 0 {
		raw, err = e.store.SearchMultiProject(ctx, projectKey, extraKeys, true, query, limit*3)
	} else {
		raw, err = e.store.Search(ctx, projectKey, query, limit*3)
	}
	if err != nil || len(raw) == 0 {
		return nil, err
	}
	staticLines := tokenizeStaticLines(staticContext)
	var out []store.Fact
	var keptTokens []map[string]bool
	for _, f := range raw {
		// Gate strictly on pure lexical relevance (excluding project locality & recency bonuses)
		// so generic words do not bypass min_score and pollute the prompt context.
		if e.cfg.Injection.MinScore > 0 && f.LexicalScore < e.cfg.Injection.MinScore {
			continue
		}
		if excludeIDs != nil && excludeIDs[f.ID] {
			continue
		}
		if isCoveredByStaticContext(staticContext, staticLines, f.Content) {
			continue
		}
		// A paraphrase of an already selected card adds no information; leave the slot for a distinct fact.
		toks := store.DedupTokens(f.Content)
		nearDup := false
		for _, k := range keptTokens {
			if store.IsNearDuplicate(toks, k) {
				nearDup = true
				break
			}
		}
		if nearDup {
			continue
		}
		keptTokens = append(keptTokens, toks)
		out = append(out, f)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

type workspaceContext struct {
	Project string `json:"project,omitempty"`
	Role    string `json:"role,omitempty"`
	Summary string `json:"summary,omitempty"`
}

type factCandidateState struct {
	Scope    string `json:"scope"`
	Category string `json:"category"`
	Tags     string `json:"tags,omitempty"`
	Age      string `json:"age,omitempty"`
	Content  string `json:"content"`
}

type candidateEntry struct {
	ShortID string
	Scope   string
	Fact    store.Fact
}

// buildCandidatePool constructs a hybrid candidate pool combining:
//  1. Fast local lexical recall (rescues older relevant facts beyond the recency cap),
//  2. Guaranteed per-project slots for routed external projects (prevents crowding out),
//  3. Recent active facts up to poolCap.
func (e *Engine) buildCandidatePool(ctx context.Context, projectKey string, extraKeys []string, query string, poolCap int, excludeIDs map[string]bool, staticContext string) ([]store.Fact, int, error) {
	staticLines := tokenizeStaticLines(staticContext)
	seen := make(map[string]bool, poolCap)
	pool := make([]store.Fact, 0, poolCap)

	tryAdd := func(f store.Fact) bool {
		if len(pool) >= poolCap || f.ID == "" || seen[f.ID] {
			return false
		}
		if excludeIDs != nil && excludeIDs[f.ID] {
			return false
		}
		if isCoveredByStaticContext(staticContext, staticLines, f.Content) {
			return false
		}
		seen[f.ID] = true
		pool = append(pool, f)
		return true
	}

	// Layer 1: Fast local lexical pre-recall (no min_score threshold) to surface older relevant facts.
	lexBudget := poolCap / 3
	if lexBudget > 24 {
		lexBudget = 24
	}
	if lexBudget < 8 {
		lexBudget = 8
	}
	if lexBudget > poolCap {
		lexBudget = poolCap
	}
	var lexRaw []store.Fact
	var err error
	if len(extraKeys) > 0 {
		lexRaw, err = e.store.SearchMultiProject(ctx, projectKey, extraKeys, true, query, lexBudget)
	} else {
		lexRaw, err = e.store.Search(ctx, projectKey, query, lexBudget)
	}
	lexicalHits := 0
	if err == nil {
		for _, f := range lexRaw {
			if tryAdd(f) {
				lexicalHits++
			}
			if lexicalHits >= lexBudget {
				break
			}
		}
	}

	// Layer 2: Guaranteed quota for each routed external project so high-churn global/local facts cannot crowd them out.
	if len(extraKeys) > 0 && len(pool) < poolCap {
		perExtQuota := poolCap / (len(extraKeys) + 2)
		if perExtQuota > 12 {
			perExtQuota = 12
		}
		if perExtQuota < 4 {
			perExtQuota = 4
		}
		for _, ek := range extraKeys {
			if len(pool) >= poolCap {
				break
			}
			extFacts, extErr := e.store.ListFacts(store.ScopeProject, ek, store.StatusActive, perExtQuota+8)
			if extErr != nil {
				continue
			}
			added := 0
			for _, f := range extFacts {
				if tryAdd(f) {
					added++
				}
				if added >= perExtQuota || len(pool) >= poolCap {
					break
				}
			}
		}
	}

	// Layer 3: Fill remaining slots with most recently updated active facts across current project + global (+ routed projects).
	if len(pool) < poolCap {
		var recent []store.Fact
		if len(extraKeys) > 0 {
			keys := append([]string{projectKey}, extraKeys...)
			recent, err = e.store.ListActiveFactsForProjects(keys, true, poolCap+32)
		} else {
			recent, err = e.store.ListFacts("", projectKey, store.StatusActive, poolCap+32)
		}
		if err != nil {
			return nil, lexicalHits, err
		}
		for _, f := range recent {
			tryAdd(f)
			if len(pool) >= poolCap {
				break
			}
		}
	}

	return pool, lexicalHits, nil
}

// recallWithJev uses TypeSafe's POST /v1/systemone with structured JSON state, short IDs,
// and calibrated per-candidate Noul scoring:
//   - Pool <= 24: single round-trip with `needs_memory` + parallel `fit::Mxx` Noul per candidate.
//   - Pool > 24:  Pass 1 `needs_memory` + `rank` (Choice with null criteria) -> Pass 2 parallel
//                 `fit::Mxx` Noul over Top-K shortlist (gracefully falls back to Pass 1 probability
//                 cutoff if remaining ctx budget is tight).
func (e *Engine) recallWithJev(ctx context.Context, projectKey string, extraKeys []string, projectNames map[string]string, query string, limit int, excludeIDs map[string]bool, staticContext string) (Result, error) {
	apiKey, _ := e.cfg.ResolveRecallAPIKey(e.homeDir)
	if apiKey == "" {
		return Result{}, fmt.Errorf("missing recall API key (set env %s or `pro-memory config set recall.api_key <key>`)", e.cfg.Recall.APIKeyEnv)
	}
	// Local lexical pool still sees the original query; only the outbound user_prompt is scrubbed.
	outbound, err := outboundQuery(query, 0)
	if err != nil {
		return Result{}, err
	}

	poolCap := e.cfg.Recall.MaxCandidates
	if poolCap <= 0 || poolCap > 255 {
		poolCap = config.DefaultMaxCandidates
	}

	candidates, lexicalHits, err := e.buildCandidatePool(ctx, projectKey, extraKeys, query, poolCap, excludeIDs, staticContext)
	if err != nil {
		return Result{}, err
	}
	if len(candidates) == 0 {
		return Result{
			ModeUsed: "decision",
			Trace: &DecisionTrace{
				Strategy:          "empty_pool",
				PoolSize:          0,
				HybridLexicalHits: lexicalHits,
			},
		}, nil
	}

	ws := e.resolveWorkspaceContext(projectKey)
	now := time.Now()
	entries := make([]candidateEntry, 0, len(candidates))
	for i, f := range candidates {
		entries = append(entries, candidateEntry{
			ShortID: formatShortID("M", i+1),
			Scope:   formatFactScope(f, projectKey, projectNames),
			Fact:    f,
		})
	}

	minNoul := e.cfg.Recall.MinNoul
	if minNoul <= 0 || minNoul >= 1 {
		minNoul = config.DefaultMinNoul
	}

	// Strategy A: Single-candidate or direct parallel Noul (pool <= 24) -> 1 round-trip, independent calibrated 0..1 per card.
	if len(entries) <= directNoulPoolCap {
		state := buildFactRecallState(ws, outbound, entries, now)
		questions := map[string]any{
			"needs_memory": buildNeedsMemoryQuestion(),
		}
		for _, ent := range entries {
			questions["fit::"+ent.ShortID] = buildFactFitNoulQuestion(ent.ShortID)
		}
		payload := map[string]any{
			"model":     e.cfg.Recall.Model,
			"state":     state,
			"questions": questions,
		}
		resp, err := e.callSystemOne(ctx, apiKey, payload)
		if err != nil {
			return Result{}, err
		}
		needsAns, ok := resp.Answers["needs_memory"]
		if !ok {
			return Result{}, errors.New("jev response missing needs_memory answer")
		}

		strategy := "direct_noul"
		if len(entries) == 1 {
			strategy = "single_candidate"
		}

		type scored struct {
			ent     candidateEntry
			fitNoul float64
		}
		ranked := make([]scored, 0, len(entries))
		for _, ent := range entries {
			score := lookupAnswerNoul(resp.Answers, "fit::"+ent.ShortID, ent.Fact.ID)
			ranked = append(ranked, scored{ent: ent, fitNoul: score})
		}
		sort.Slice(ranked, func(i, j int) bool {
			if ranked[i].fitNoul != ranked[j].fitNoul {
				return ranked[i].fitNoul > ranked[j].fitNoul
			}
			return ranked[i].ent.Fact.UpdatedAt > ranked[j].ent.Fact.UpdatedAt
		})

		selectedIDs := make(map[string]bool)
		var selected []store.Fact
		if needsAns.Noul >= minNoul {
			for _, item := range ranked {
				if item.fitNoul < minNoul {
					break
				}
				f := item.ent.Fact
				f.Score = item.fitNoul
				selected = append(selected, f)
				selectedIDs[f.ID] = true
				if len(selected) >= limit {
					break
				}
			}
		}

		traces := make([]CandidateTrace, 0, minInt(len(ranked), 8))
		for i := 0; i < len(ranked) && i < 8; i++ {
			r := ranked[i]
			traces = append(traces, CandidateTrace{
				ID:       r.ent.Fact.ID,
				ShortID:  r.ent.ShortID,
				Scope:    r.ent.Scope,
				Category: r.ent.Fact.Category,
				FitNoul:  r.fitNoul,
				Selected: selectedIDs[r.ent.Fact.ID],
				Preview:  truncatePreview(r.ent.Fact.Content, 80),
			})
		}
		return Result{
			Facts:        selected,
			ModeUsed:     "decision",
			DecisionNoul: needsAns.Noul,
			Trace: &DecisionTrace{
				Strategy:          strategy,
				PoolSize:          len(entries),
				HybridLexicalHits: lexicalHits,
				Passes:            1,
				Candidates:        traces,
			},
		}, nil
	}

	// Strategy B: Large pool (> 24) -> Pass 1 Choice coarse ranking (null criteria, zero text duplication)
	// followed by Pass 2 parallel Noul verification on the Top-K shortlist.
	statePass1 := buildFactRecallState(ws, outbound, entries, now)
	choiceCriteria := make(map[string]any, len(entries))
	for _, ent := range entries {
		choiceCriteria[ent.ShortID] = nil
	}
	payload1 := map[string]any{
		"model": e.cfg.Recall.Model,
		"state": statePass1,
		"questions": map[string]any{
			"needs_memory": buildNeedsMemoryQuestion(),
			"rank": map[string]any{
				"type":         "choice",
				"instructions": "Which candidate in `candidates` is most directly relevant and helpful for answering `user_prompt` in `workspace`?",
				"criteria":     choiceCriteria,
			},
		},
	}
	resp1, err := e.callSystemOne(ctx, apiKey, payload1)
	if err != nil {
		return Result{}, err
	}
	needsAns, ok := resp1.Answers["needs_memory"]
	if !ok {
		return Result{}, errors.New("jev response missing needs_memory answer")
	}
	if needsAns.Noul < minNoul {
		return Result{
			ModeUsed:     "decision",
			DecisionNoul: needsAns.Noul,
			Trace: &DecisionTrace{
				Strategy:          "two_stage_noul",
				PoolSize:          len(entries),
				HybridLexicalHits: lexicalHits,
				Passes:            1,
			},
		}, nil
	}

	rankAns := resp1.Answers["rank"]
	type coarseItem struct {
		ent  candidateEntry
		prob float64
	}
	coarse := make([]coarseItem, 0, len(entries))
	for _, ent := range entries {
		p := lookupChoiceProb(rankAns.Probabilities, ent.ShortID, ent.Fact.ID)
		coarse = append(coarse, coarseItem{ent: ent, prob: p})
	}
	sort.Slice(coarse, func(i, j int) bool {
		if coarse[i].prob != coarse[j].prob {
			return coarse[i].prob > coarse[j].prob
		}
		return coarse[i].ent.Fact.UpdatedAt > coarse[j].ent.Fact.UpdatedAt
	})

	shortlistK := limit * 3
	if shortlistK < 6 {
		shortlistK = 6
	}
	if shortlistK > twoStageShortlistMax {
		shortlistK = twoStageShortlistMax
	}
	if shortlistK > len(coarse) {
		shortlistK = len(coarse)
	}

	shortlist := make([]coarseItem, 0, shortlistK)
	for i := 0; i < shortlistK; i++ {
		// Drop extreme noise tail while guaranteeing at least `limit` top candidates get verified.
		if i >= limit && coarse[i].prob < 0.003 {
			break
		}
		shortlist = append(shortlist, coarse[i])
	}

	// Pass 2: Verify shortlist with independent Noul questions if remaining deadline allows.
	if len(shortlist) > 0 && hasRemainingBudget(ctx, pass2MinRemainingBudget) {
		shortEntries := make([]candidateEntry, 0, len(shortlist))
		probByID := make(map[string]float64, len(shortlist))
		for _, item := range shortlist {
			shortEntries = append(shortEntries, item.ent)
			probByID[item.ent.Fact.ID] = item.prob
		}
		statePass2 := buildFactRecallState(ws, outbound, shortEntries, now)
		q2 := make(map[string]any, len(shortEntries))
		for _, ent := range shortEntries {
			q2["fit::"+ent.ShortID] = buildFactFitNoulQuestion(ent.ShortID)
		}
		payload2 := map[string]any{
			"model":     e.cfg.Recall.Model,
			"state":     statePass2,
			"questions": q2,
		}
		if resp2, err2 := e.callSystemOne(ctx, apiKey, payload2); err2 == nil {
			type verified struct {
				ent        candidateEntry
				fitNoul    float64
				choiceProb float64
			}
			ver := make([]verified, 0, len(shortEntries))
			for _, ent := range shortEntries {
				fit := lookupAnswerNoul(resp2.Answers, "fit::"+ent.ShortID, ent.Fact.ID)
				ver = append(ver, verified{
					ent:        ent,
					fitNoul:    fit,
					choiceProb: probByID[ent.Fact.ID],
				})
			}
			sort.Slice(ver, func(i, j int) bool {
				if ver[i].fitNoul != ver[j].fitNoul {
					return ver[i].fitNoul > ver[j].fitNoul
				}
				if ver[i].choiceProb != ver[j].choiceProb {
					return ver[i].choiceProb > ver[j].choiceProb
				}
				return ver[i].ent.Fact.UpdatedAt > ver[j].ent.Fact.UpdatedAt
			})

			selectedIDs := make(map[string]bool)
			var selected []store.Fact
			for _, v := range ver {
				if v.fitNoul < minNoul {
					break
				}
				f := v.ent.Fact
				f.Score = v.fitNoul
				selected = append(selected, f)
				selectedIDs[f.ID] = true
				if len(selected) >= limit {
					break
				}
			}

			traces := make([]CandidateTrace, 0, len(ver))
			for _, v := range ver {
				traces = append(traces, CandidateTrace{
					ID:         v.ent.Fact.ID,
					ShortID:    v.ent.ShortID,
					Scope:      v.ent.Scope,
					Category:   v.ent.Fact.Category,
					FitNoul:    v.fitNoul,
					ChoiceProb: v.choiceProb,
					Selected:   selectedIDs[v.ent.Fact.ID],
					Preview:    truncatePreview(v.ent.Fact.Content, 80),
				})
			}
			return Result{
				Facts:        selected,
				ModeUsed:     "decision",
				DecisionNoul: needsAns.Noul,
				Trace: &DecisionTrace{
					Strategy:          "two_stage_noul",
					PoolSize:          len(entries),
					HybridLexicalHits: lexicalHits,
					Passes:            2,
					Candidates:        traces,
				},
			}, nil
		}
	}

	// Graceful Pass-1 fallback when Pass 2 budget is tight or Pass 2 fails:
	// use calibrated relative Choice probability cutoff instead of blind top-K fill.
	selectedIDs := make(map[string]bool)
	var selected []store.Fact
	if len(coarse) > 0 {
		topProb := coarse[0].prob
		minProb := topProb * 0.25
		if minProb < 0.08 {
			minProb = 0.08
		}
		uniformFloor := 1.5 / float64(len(coarse))
		if topProb > 0 && topProb < minProb && topProb >= uniformFloor {
			minProb = uniformFloor
		}
		for i := 0; i < len(coarse) && len(selected) < limit; i++ {
			if i == 0 && coarse[i].prob >= uniformFloor {
				// Always keep clear #1 when needs_memory passed and #1 beats uniform baseline.
			} else if coarse[i].prob < minProb {
				break
			}
			f := coarse[i].ent.Fact
			f.Score = coarse[i].prob
			selected = append(selected, f)
			selectedIDs[f.ID] = true
		}
	}
	traces := make([]CandidateTrace, 0, minInt(len(coarse), 8))
	for i := 0; i < len(coarse) && i < 8; i++ {
		c := coarse[i]
		traces = append(traces, CandidateTrace{
			ID:         c.ent.Fact.ID,
			ShortID:    c.ent.ShortID,
			Scope:      c.ent.Scope,
			Category:   c.ent.Fact.Category,
			ChoiceProb: c.prob,
			Selected:   selectedIDs[c.ent.Fact.ID],
			Preview:    truncatePreview(c.ent.Fact.Content, 80),
		})
	}
	return Result{
		Facts:        selected,
		ModeUsed:     "decision",
		DecisionNoul: needsAns.Noul,
		Trace: &DecisionTrace{
			Strategy:          "choice_fallback",
			PoolSize:          len(entries),
			HybridLexicalHits: lexicalHits,
			Passes:            1,
			Candidates:        traces,
		},
	}, nil
}

func (e *Engine) resolveWorkspaceContext(projectKey string) workspaceContext {
	if projectKey == "" || projectKey == store.ScopeGlobal {
		return workspaceContext{Project: "global", Role: "global"}
	}
	if rec, err := e.store.GetProjectByKey(projectKey); err == nil {
		return workspaceContext{
			Project: rec.Name,
			Role:    rec.Role,
			Summary: strings.TrimSpace(rec.Summary),
		}
	}
	return workspaceContext{Project: projectKey}
}

func buildFactRecallState(ws workspaceContext, query string, entries []candidateEntry, now time.Time) map[string]any {
	candMap := make(map[string]factCandidateState, len(entries))
	for _, ent := range entries {
		candMap[ent.ShortID] = factCandidateState{
			Scope:    ent.Scope,
			Category: ent.Fact.Category,
			Tags:     strings.TrimSpace(ent.Fact.Tags),
			Age:      formatFactAge(now, ent.Fact.UpdatedAt),
			Content:  strings.TrimSpace(ent.Fact.Content),
		}
	}
	return map[string]any{
		"workspace":   ws,
		"user_prompt": strings.TrimSpace(query),
		"candidates":  candMap,
	}
}

func buildNeedsMemoryQuestion() map[string]any {
	return map[string]any{
		"type":         "noul",
		"instructions": "Does `user_prompt` require task-specific historical memory from `candidates` (ignoring generic reply-style preferences, small talk, or prompts where the user explicitly asks NOT to use memory)?",
		"criteria": map[string]string{
			"true":  "At least one candidate provides a task-specific project constraint, architecture decision, known pitfall, workflow requirement, or referenced repo fact directly needed for this prompt, AND the user did not opt out of memory.",
			"false": "The user explicitly asks to ignore/skip memory, OR the prompt is small talk / a pure general coding question, OR the only vaguely matching entries are generic tone/language style preferences unrelated to the task topic.",
		},
	}
}

func buildFactFitNoulQuestion(shortID string) map[string]any {
	return map[string]any{
		"type":         "noul",
		"instructions": fmt.Sprintf("Is candidate memory `candidates.%s` specifically relevant and necessary for the task in `user_prompt` (assuming the user did not opt out of memory)?", shortID),
		"criteria": map[string]string{
			"true":  "This specific memory directly informs, constrains, or prevents mistakes for the concrete task in user_prompt, and the user did not ask to skip memory.",
			"false": "The user asked not to use memory, OR this memory is unrelated, only loosely on a broad topic, OR it is merely a generic reply-style/language preference not specifically triggered by this prompt.",
		},
	}
}

func formatFactScope(f store.Fact, currentProjectKey string, projectNames map[string]string) string {
	if f.Scope == store.ScopeGlobal {
		return "global"
	}
	if f.ProjectKey != "" && f.ProjectKey != currentProjectKey {
		name := projectNames[f.ProjectKey]
		if name == "" {
			name = f.ProjectKey
		}
		return "ref:" + name
	}
	return "project"
}

func formatShortID(prefix string, idx int) string {
	return fmt.Sprintf("%s%02d", prefix, idx)
}

func formatFactAge(now time.Time, updatedAt int64) string {
	if updatedAt <= 0 {
		return ""
	}
	t := time.Unix(updatedAt, 0)
	days := int(now.Sub(t).Hours() / 24)
	if days <= 0 {
		return "today"
	}
	if days < 14 {
		return fmt.Sprintf("%dd", days)
	}
	if days < 60 {
		return fmt.Sprintf("%dw", days/7)
	}
	if days < 365 {
		return fmt.Sprintf("%dmo", days/30)
	}
	return fmt.Sprintf("%dy", days/365)
}

func lookupAnswerNoul(answers map[string]systemOneAnswer, primaryKey, fallbackID string) float64 {
	if ans, ok := answers[primaryKey]; ok {
		return ans.Noul
	}
	if fallbackID != "" {
		if ans, ok := answers["fit::"+fallbackID]; ok {
			return ans.Noul
		}
	}
	return 0
}

func lookupChoiceProb(probs map[string]float64, primaryKey, fallbackKey string) float64 {
	if p, ok := probs[primaryKey]; ok {
		return p
	}
	if fallbackKey != "" {
		if p, ok := probs[fallbackKey]; ok {
			return p
		}
	}
	return 0
}

func hasRemainingBudget(ctx context.Context, minBudget time.Duration) bool {
	if ctx == nil {
		return true
	}
	if ctx.Err() != nil {
		return false
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		return true
	}
	return time.Until(deadline) >= minBudget
}

func truncatePreview(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "…"
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// tokenizeStaticLines prepares per-line token sets for fuzzy static-context deduplication
// so paraphrased facts already present in global/profile.md or project notes.md are not re-injected.
func tokenizeStaticLines(staticContext string) []map[string]bool {
	if strings.TrimSpace(staticContext) == "" {
		return nil
	}
	rawLines := strings.Split(staticContext, "\n")
	out := make([]map[string]bool, 0, len(rawLines))
	for _, line := range rawLines {
		toks := extractDedupTokens(line)
		if len(toks) >= 3 {
			out = append(out, toks)
		}
	}
	return out
}

func isCoveredByStaticContext(staticContext string, staticLines []map[string]bool, content string) bool {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" || strings.TrimSpace(staticContext) == "" {
		return false
	}
	if strings.Contains(staticContext, trimmed) {
		return true
	}
	factTokens := extractDedupTokens(trimmed)
	if len(factTokens) < 4 {
		return false
	}
	for _, lineToks := range staticLines {
		matched := 0
		for tok := range factTokens {
			if lineToks[tok] {
				matched++
			}
		}
		if float64(matched)/float64(len(factTokens)) >= 0.85 {
			return true
		}
	}
	return false
}

func extractDedupTokens(s string) map[string]bool {
	return store.DedupTokens(s)
}

// collapseNearDuplicates keeps the first (highest-ranked) fact of every paraphrase cluster so
// near-identical memories cannot occupy several of the few injection slots.
func collapseNearDuplicates(facts []store.Fact) []store.Fact {
	if len(facts) < 2 {
		return facts
	}
	out := make([]store.Fact, 0, len(facts))
	var kept []map[string]bool
	for _, f := range facts {
		toks := store.DedupTokens(f.Content)
		dup := false
		for _, k := range kept {
			if store.IsNearDuplicate(toks, k) {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		kept = append(kept, toks)
		out = append(out, f)
	}
	return out
}

type systemOneResponse struct {
	Model   string                     `json:"model"`
	Answers map[string]systemOneAnswer `json:"answers"`
}

type systemOneAnswer struct {
	Type          string             `json:"type"`
	Noul          float64            `json:"noul"`
	Choice        string             `json:"choice"`
	Score         float64            `json:"score"`
	Confidence    float64            `json:"confidence"`
	Probabilities map[string]float64 `json:"probabilities"`
}

func resolveSystemOneEndpoint(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = "https://api.typesafe.ai"
	}
	if strings.HasSuffix(base, "/v1/systemone") {
		return base
	}
	if strings.HasSuffix(base, "/v1") {
		return base + "/systemone"
	}
	return base + "/v1/systemone"
}

func (e *Engine) callSystemOne(ctx context.Context, apiKey string, payload map[string]any) (systemOneResponse, error) {
	endpoint := resolveSystemOneEndpoint(e.cfg.Recall.BaseURL)
	raw, err := json.Marshal(payload)
	if err != nil {
		return systemOneResponse{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return systemOneResponse{}, err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := e.httpClient.Do(req)
	if err != nil {
		return systemOneResponse{}, fmt.Errorf("jev http error: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return systemOneResponse{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(body))
		if len(msg) > 300 {
			msg = msg[:300] + "…"
		}
		return systemOneResponse{}, fmt.Errorf("jev HTTP %d: %s", resp.StatusCode, msg)
	}
	var out systemOneResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return systemOneResponse{}, fmt.Errorf("decode jev response: %w", err)
	}
	return out, nil
}
