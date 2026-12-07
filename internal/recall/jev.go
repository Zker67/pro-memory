package recall

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
)

// Result describes recalled facts along with which engine produced them.
type Result struct {
	Facts          []store.Fact          `json:"facts"`
	ModeUsed       string                `json:"mode_used"`                 // local | decision | local (fallback)
	DecisionNoul   float64               `json:"decision_noul,omitempty"`   // 0..1 when decision model evaluated
	FallbackErr    string                `json:"fallback_err,omitempty"`
	RoutedProjects []store.ProjectRecord `json:"routed_projects,omitempty"` // external projects routed for cross-project recall
	RouteSource    string                `json:"route_source,omitempty"`    // none | local | jev
	ProjectNames   map[string]string     `json:"project_names,omitempty"`   // project_key -> display name for cross-project labels
	ReferenceHints []store.ProjectRecord `json:"reference_hints,omitempty"` // routed projects without recalled facts (e.g. cold/reference repos)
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
// excluding any fact IDs in excludeIDs or verbatim lines already present in staticContext.
// modeOverride may be "", "auto", "local", or "decision".
func (e *Engine) Recall(ctx context.Context, projectKey, query string, limit int, excludeIDs map[string]bool, staticContext string, modeOverride string) (Result, error) {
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

	route := e.RouteProjects(ctx, projectKey, query, modeOverride)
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
			}
			err = nil
		}
	} else {
		facts, localErr := e.recallLocal(ctx, projectKey, extraKeys, query, limit, excludeIDs, staticContext)
		if localErr != nil {
			return Result{ModeUsed: "local"}, localErr
		}
		res = Result{Facts: facts, ModeUsed: "local"}
	}

	res.RoutedProjects = route.Targets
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
	var out []store.Fact
	for _, f := range raw {
		// Gate strictly on pure lexical relevance (excluding project locality & recency bonuses)
		// so generic words do not bypass min_score and pollute the prompt context.
		if e.cfg.Injection.MinScore > 0 && f.LexicalScore < e.cfg.Injection.MinScore {
			continue
		}
		if excludeIDs != nil && excludeIDs[f.ID] {
			continue
		}
		if staticContext != "" && strings.Contains(staticContext, f.Content) {
			continue
		}
		out = append(out, f)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// recallWithJev uses TypeSafe's POST /v1/systemone in a single round-trip:
//   - Noul ("needs_memory"): decides whether this prompt benefits from memory at all
//   - Choice ("rank"): listwise relative ranking across the candidate pool (no "none" trap)
//   - Score ("how_many"): ordered cut-point (0..limit) determining how many top cards to return
func (e *Engine) recallWithJev(ctx context.Context, projectKey string, extraKeys []string, projectNames map[string]string, query string, limit int, excludeIDs map[string]bool, staticContext string) (Result, error) {
	apiKey, _ := e.cfg.ResolveRecallAPIKey(e.homeDir)
	if apiKey == "" {
		return Result{}, fmt.Errorf("missing recall API key (set env %s or `pro-memory config set recall.api_key <key>`)", e.cfg.Recall.APIKeyEnv)
	}

	// Build candidate pool: fetch active facts for global + current project (+ routed external projects) up to max_candidates.
	// Using the full active pool (up to 80..255) bypasses keyword blind spots on synonyms.
	poolCap := e.cfg.Recall.MaxCandidates
	if poolCap <= 0 || poolCap > 255 {
		poolCap = config.DefaultMaxCandidates
	}
	var (
		allActive []store.Fact
		err       error
	)
	if len(extraKeys) > 0 {
		keys := append([]string{projectKey}, extraKeys...)
		allActive, err = e.store.ListActiveFactsForProjects(keys, true, poolCap+32)
	} else {
		allActive, err = e.store.ListFacts("", projectKey, store.StatusActive, poolCap+32)
	}
	if err != nil {
		return Result{}, err
	}

	candidates := make([]store.Fact, 0, len(allActive))
	for _, f := range allActive {
		if excludeIDs != nil && excludeIDs[f.ID] {
			continue
		}
		if staticContext != "" && strings.Contains(staticContext, f.Content) {
			continue
		}
		candidates = append(candidates, f)
		if len(candidates) >= poolCap {
			break
		}
	}
	if len(candidates) == 0 {
		return Result{ModeUsed: "decision"}, nil
	}

	// Build concise state and single-round-trip questions map.
	var stateBuf strings.Builder
	stateBuf.WriteString("User prompt:\n")
	stateBuf.WriteString(strings.TrimSpace(query))
	stateBuf.WriteString("\n\nCandidate memories:\n")
	byID := make(map[string]store.Fact, len(candidates))
	choiceCriteria := make(map[string]string, len(candidates))
	for _, f := range candidates {
		byID[f.ID] = f
		scopeTag := f.Scope
		if f.Scope == store.ScopeProject && f.ProjectKey != projectKey {
			name := projectNames[f.ProjectKey]
			if name == "" {
				name = f.ProjectKey
			}
			scopeTag = "ref:" + name
		}
		label := fmt.Sprintf("(%s/%s) %s", scopeTag, f.Category, f.Content)
		choiceCriteria[f.ID] = label
		fmt.Fprintf(&stateBuf, "- [%s] %s\n", f.ID, label)
	}

	questions := map[string]any{
		"needs_memory": map[string]any{
			"type":         "noul",
			"instructions": "Would recalling one or more of the candidate memories directly improve the assistant's answer to this user prompt? Answer false for small talk, pure general coding questions unrelated to any candidate, or when the user explicitly asks not to use memory.",
			"criteria": map[string]string{
				"true":  "At least one candidate memory is directly relevant and useful for answering this prompt.",
				"false": "No candidate memory is relevant, or the user opted out of memory.",
			},
		},
	}

	// Choice requires >=2 options; Score determines cut point cleanly (0..limit).
	if len(candidates) >= 2 {
		questions["rank"] = map[string]any{
			"type":         "choice",
			"instructions": "Which candidate memory is most relevant and directly helpful for answering the user prompt?",
			"criteria":     choiceCriteria,
		}
		cutLevels := buildCutLevels(limit, len(candidates))
		questions["how_many"] = map[string]any{
			"type":         "score",
			"instructions": "How many of the top candidate memories are genuinely relevant to this user prompt (excluding weakly related ones)?",
			"criteria":     cutLevels,
		}
	}

	payload := map[string]any{
		"model":     e.cfg.Recall.Model,
		"state":     stateBuf.String(),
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
	if needsAns.Noul < e.cfg.Recall.MinNoul {
		return Result{
			ModeUsed:     "decision",
			DecisionNoul: needsAns.Noul,
		}, nil
	}

	// Single-candidate fast path
	if len(candidates) == 1 {
		f := candidates[0]
		f.Score = needsAns.Noul
		return Result{
			Facts:        []store.Fact{f},
			ModeUsed:     "decision",
			DecisionNoul: needsAns.Noul,
		}, nil
	}

	// Rank candidates by Choice probabilities descending.
	rankAns := resp.Answers["rank"]
	type scored struct {
		fact store.Fact
		prob float64
	}
	ranked := make([]scored, 0, len(candidates))
	for _, f := range candidates {
		p := rankAns.Probabilities[f.ID]
		ranked = append(ranked, scored{fact: f, prob: p})
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].prob != ranked[j].prob {
			return ranked[i].prob > ranked[j].prob
		}
		return ranked[i].fact.UpdatedAt > ranked[j].fact.UpdatedAt
	})

	// Determine how many to keep from Score answer (0..limit).
	keep := limit
	if cutAns, hasCut := resp.Answers["how_many"]; hasCut {
		keep = int(math.Round(cutAns.Score))
		if keep < 0 {
			keep = 0
		}
		if keep > limit {
			keep = limit
		}
	}
	if keep > len(ranked) {
		keep = len(ranked)
	}
	if keep == 0 {
		return Result{
			ModeUsed:     "decision",
			DecisionNoul: needsAns.Noul,
		}, nil
	}

	selected := make([]store.Fact, 0, keep)
	for i := 0; i < keep; i++ {
		f := ranked[i].fact
		f.Score = ranked[i].prob
		selected = append(selected, f)
	}
	return Result{
		Facts:        selected,
		ModeUsed:     "decision",
		DecisionNoul: needsAns.Noul,
	}, nil
}

func buildCutLevels(limit, candidateCount int) []string {
	maxK := limit
	if candidateCount < maxK {
		maxK = candidateCount
	}
	if maxK < 1 {
		maxK = 1
	}
	levels := []string{"None (0 candidates are directly relevant)"}
	for k := 1; k <= maxK; k++ {
		if k == 1 {
			levels = append(levels, "Only the top 1 candidate is relevant")
		} else {
			levels = append(levels, fmt.Sprintf("The top %d candidates are relevant", k))
		}
	}
	return levels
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

func (e *Engine) callSystemOne(ctx context.Context, apiKey string, payload map[string]any) (systemOneResponse, error) {
	base := strings.TrimRight(e.cfg.Recall.BaseURL, "/")
	if base == "" {
		base = "https://api.typesafe.ai"
	}
	endpoint := base + "/v1/systemone"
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
