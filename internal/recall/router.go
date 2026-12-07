package recall

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

// RouteResult describes which external projects (if any) are relevant to the current prompt.
type RouteResult struct {
	Targets      []store.ProjectRecord `json:"targets,omitempty"`
	Source       string                `json:"source"` // none | local | jev
	CurrentIsHub bool                  `json:"current_is_hub"`
	RouteNoul    float64               `json:"route_noul,omitempty"`
}

// RouteProjects determines whether the current prompt refers to one or more other registered projects.
// Fast path: local project name/alias match (0 extra network latency).
// Semantic path: Jev decision-model routing over the active project registry (always enabled in hub dirs when decision mode is active).
func (e *Engine) RouteProjects(ctx context.Context, currentProjectKey, query, modeOverride string) RouteResult {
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

	// Step 1: Zero-latency local match on exact key / project name / aliases.
	if localMatches, err := e.store.MatchProjectsInText(query, currentProjectKey, limit); err == nil && len(localMatches) > 0 {
		return RouteResult{
			Targets:      localMatches,
			Source:       "local",
			CurrentIsHub: isHub,
		}
	}

	// Step 2: Optional Jev semantic routing over registered projects.
	mode := e.cfg.Recall.Mode
	if modeOverride == "local" || modeOverride == "decision" {
		mode = modeOverride
	}
	if mode != "decision" {
		return RouteResult{Source: "none", CurrentIsHub: isHub}
	}
	allowJevRoute := (isHub && e.cfg.Recall.HubRouteAll) || (!isHub && e.cfg.Recall.ProjectJevRoute)
	if !allowJevRoute {
		return RouteResult{Source: "none", CurrentIsHub: isHub}
	}

	targets, noul, err := e.routeProjectsWithJev(ctx, curRec, hasCur, currentProjectKey, query, limit)
	if err != nil || len(targets) == 0 {
		return RouteResult{Source: "none", CurrentIsHub: isHub, RouteNoul: noul}
	}
	return RouteResult{
		Targets:      targets,
		Source:       "jev",
		CurrentIsHub: isHub,
		RouteNoul:    noul,
	}
}

func (e *Engine) routeProjectsWithJev(ctx context.Context, curRec store.ProjectRecord, hasCur bool, currentProjectKey, query string, limit int) ([]store.ProjectRecord, float64, error) {
	apiKey, _ := e.cfg.ResolveRecallAPIKey(e.homeDir)
	if apiKey == "" {
		return nil, 0, errors.New("missing recall API key")
	}

	candidates, err := e.buildRoutingProjectPool(curRec, hasCur, currentProjectKey, 120)
	if err != nil || len(candidates) == 0 {
		return nil, 0, err
	}

	var stateBuf strings.Builder
	if hasCur {
		fmt.Fprintf(&stateBuf, "Current workspace directory: %s (role=%s)\n", curRec.Name, curRec.Role)
	}
	stateBuf.WriteString("User prompt:\n")
	stateBuf.WriteString(strings.TrimSpace(query))
	stateBuf.WriteString("\n\nRegistered projects:\n")

	byKey := make(map[string]store.ProjectRecord, len(candidates))
	choiceCriteria := make(map[string]string, len(candidates))
	for _, p := range candidates {
		byKey[p.Key] = p
		desc := formatProjectChoiceLabel(p)
		choiceCriteria[p.Key] = desc
		fmt.Fprintf(&stateBuf, "- [%s] %s\n", p.Key, desc)
	}

	noulInstr := "Is the user's prompt targeting, dispatching work for, or asking to reference one or more of the listed registered projects?"
	if hasCur && curRec.Role == project.RoleHub {
		noulInstr = "The user is working inside a multi-project workspace hub. Does this prompt refer to or target one or more specific subprojects or reference repositories listed below?"
	}

	questions := map[string]any{
		"needs_project": map[string]any{
			"type":         "noul",
			"instructions": noulInstr,
			"criteria": map[string]string{
				"true":  "The prompt clearly refers to, targets, or asks to reference at least one listed project.",
				"false": "The prompt is general or only about the current workspace itself, not any listed project.",
			},
		},
	}

	if len(candidates) >= 2 {
		questions["target_project"] = map[string]any{
			"type":         "choice",
			"instructions": "Which registered project is most directly targeted or referenced by the user prompt?",
			"criteria":     choiceCriteria,
		}
		questions["how_many"] = map[string]any{
			"type":         "score",
			"instructions": "How many of the top ranked projects are directly relevant to this prompt?",
			"criteria":     buildCutLevels(limit, len(candidates)),
		}
	}

	payload := map[string]any{
		"model":     e.cfg.Recall.Model,
		"state":     stateBuf.String(),
		"questions": questions,
	}
	resp, err := e.callSystemOne(ctx, apiKey, payload)
	if err != nil {
		return nil, 0, err
	}

	needsAns, ok := resp.Answers["needs_project"]
	if !ok {
		return nil, 0, errors.New("jev route response missing needs_project")
	}
	if needsAns.Noul < e.cfg.Recall.MinNoul {
		return nil, needsAns.Noul, nil
	}

	if len(candidates) == 1 {
		return []store.ProjectRecord{candidates[0]}, needsAns.Noul, nil
	}

	rankAns := resp.Answers["target_project"]
	type scored struct {
		rec  store.ProjectRecord
		prob float64
	}
	ranked := make([]scored, 0, len(candidates))
	for _, p := range candidates {
		ranked = append(ranked, scored{rec: p, prob: rankAns.Probabilities[p.Key]})
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].prob != ranked[j].prob {
			return ranked[i].prob > ranked[j].prob
		}
		return ranked[i].rec.UpdatedAt > ranked[j].rec.UpdatedAt
	})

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
		return nil, needsAns.Noul, nil
	}

	out := make([]store.ProjectRecord, 0, keep)
	for i := 0; i < keep; i++ {
		out = append(out, ranked[i].rec)
	}
	return out, needsAns.Noul, nil
}

func (e *Engine) buildRoutingProjectPool(curRec store.ProjectRecord, hasCur bool, currentProjectKey string, capN int) ([]store.ProjectRecord, error) {
	all, err := e.store.ListProjectRecords("", project.StatusActive)
	if err != nil || len(all) == 0 {
		return nil, err
	}
	if capN <= 0 || capN > 255 {
		capN = 120
	}

	seen := make(map[string]bool)
	var prioritized []store.ProjectRecord
	var others []store.ProjectRecord

	for _, p := range all {
		if p.Key == currentProjectKey || p.Key == "" || p.Key == store.ScopeGlobal {
			continue
		}
		if seen[p.Key] {
			continue
		}
		seen[p.Key] = true
		if hasCur && curRec.Role == project.RoleHub && (p.ParentKey == curRec.Key || (curRec.Root != "" && project.IsSubPath(curRec.Root, p.Root))) {
			prioritized = append(prioritized, p)
		} else {
			others = append(others, p)
		}
	}

	pool := append(prioritized, others...)
	if len(pool) > capN {
		pool = pool[:capN]
	}
	return pool, nil
}

func formatProjectChoiceLabel(p store.ProjectRecord) string {
	var parts []string
	parts = append(parts, fmt.Sprintf("(%s) %s", p.Role, p.Name))
	if strings.TrimSpace(p.Aliases) != "" {
		parts = append(parts, "aliases="+p.Aliases)
	}
	if strings.TrimSpace(p.Summary) != "" {
		parts = append(parts, p.Summary)
	}
	return strings.Join(parts, " | ")
}
