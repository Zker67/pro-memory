package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

type ConsolidationOutput struct {
	AddFacts             []FactProposal      `json:"add_facts"`
	Supersede            []SupersedeProposal `json:"supersede"`
	GlobalProfileMD      string              `json:"global_profile_md"`
	ProjectNotesMD       string              `json:"project_notes_md"`
	ProjectSummary       string              `json:"project_summary,omitempty"`
	ProjectAliases       string              `json:"project_aliases,omitempty"`
	RoutedProjectNotesMD map[string]string   `json:"routed_project_notes_md,omitempty"`
}

type FactProposal struct {
	Scope            string `json:"scope"`                        // global | project
	Category         string `json:"category"`                     // preference | decision | pitfall | workflow | planned | fact
	Content          string `json:"content"`
	Tags             string `json:"tags"`
	TargetProjectKey string `json:"target_project_key,omitempty"` // optional allow-listed target when routing from hub
}

type SupersedeProposal struct {
	OldID            string `json:"old_id"`
	Replacement      string `json:"replacement"`
	Scope            string `json:"scope"`
	Category         string `json:"category"`
	Tags             string `json:"tags"`
	TargetProjectKey string `json:"target_project_key,omitempty"`
}

type ApplySummary struct {
	ProjectKey       string         `json:"project_key"`
	AddedFacts       int            `json:"added_facts"`
	SupersededFacts  int            `json:"superseded_facts"`
	GlobalMDUpdated  bool           `json:"global_md_updated"`
	ProjectMDUpdated bool           `json:"project_md_updated"`
	RoutedTargets    map[string]int `json:"routed_targets,omitempty"`
}

type Consolidator struct {
	client *Client
	cfg    config.Config
	store  *store.Store
}

func NewConsolidator(cfg config.Config, st *store.Store) *Consolidator {
	return &Consolidator{
		client: NewClient(st.HomeDir(), cfg),
		cfg:    cfg,
		store:  st,
	}
}

func (c *Consolidator) ClientReady() error {
	return c.client.Ready()
}

// ConsolidateMessages distills a single project's new messages into atomic facts,
// supersedes contradicted memories, routes hub messages to allow-listed child projects when applicable,
// and compacts bounded Markdown notes.
func (c *Consolidator) ConsolidateMessages(ctx context.Context, proj project.Identity, msgs []collector.Message, dryRun bool) (ConsolidationOutput, ApplySummary, error) {
	if len(msgs) == 0 {
		return ConsolidationOutput{}, ApplySummary{ProjectKey: proj.Key}, nil
	}
	var transcript strings.Builder
	for _, m := range msgs {
		transcript.WriteString(fmt.Sprintf("[%s/%s] %s\n", m.AgentID, m.Role, m.Text))
	}
	return c.consolidateRawText(ctx, proj, "incremental_transcript", transcript.String(), dryRun)
}

// ConsolidateLegacy distills legacy .ai_memory/ Markdown files into the project's new memory space.
func (c *Consolidator) ConsolidateLegacy(ctx context.Context, bundle collector.LegacyBundle, dryRun bool) (ConsolidationOutput, ApplySummary, error) {
	return c.consolidateRawText(ctx, bundle.Project, "legacy_ai_memory", bundle.CombinedText, dryRun)
}

// BootstrapProjectFromDocs explicitly distills a project's generic cold-start metadata (README/manifests/git)
// into an initial summary, aliases, and bounded notes.md.
func (c *Consolidator) BootstrapProjectFromDocs(ctx context.Context, proj project.Identity, dryRun bool) (ConsolidationOutput, ApplySummary, error) {
	hints := project.Inspect(proj.Root)
	if strings.TrimSpace(hints.ContextSnippet) == "" && strings.TrimSpace(hints.Summary) == "" {
		return ConsolidationOutput{}, ApplySummary{ProjectKey: proj.Key}, nil
	}
	raw := hints.ContextSnippet
	if raw == "" {
		raw = hints.Summary
	}
	return c.consolidateRawText(ctx, proj, "bootstrap_docs", raw, dryRun)
}

func (c *Consolidator) consolidateRawText(ctx context.Context, proj project.Identity, sourceTag, rawInput string, dryRun bool) (ConsolidationOutput, ApplySummary, error) {
	summary := ApplySummary{ProjectKey: proj.Key}
	if store.IsRepoSynced(proj) {
		_, _ = c.store.PullRepoIntoStore(proj)
	}

	// Ensure current project record is visible for hub detection (read-only lookup during dryRun).
	curRec, hasCurRec := store.ProjectRecord{}, false
	if proj.Key != "" && proj.Key != store.ScopeGlobal {
		if rec, err := c.store.GetProjectByKey(proj.Key); err == nil {
			curRec = rec
			hasCurRec = true
		} else if !dryRun {
			if upErr := c.store.UpsertProject(proj); upErr == nil {
				if rec2, err2 := c.store.GetProjectByKey(proj.Key); err2 == nil {
					curRec = rec2
					hasCurRec = true
				}
			}
		}
	}

	existingGlobal, _ := c.store.ListFacts(store.ScopeGlobal, "", store.StatusActive, 40)
	existingProj, _ := c.store.ListFacts(store.ScopeProject, proj.Key, store.StatusActive, 60)
	searchQuery := rawInput
	if runes := []rune(searchQuery); len(runes) > 4000 {
		searchQuery = string(runes[:4000])
	}
	if related, err := c.store.Search(ctx, proj.Key, searchQuery, 20); err == nil && len(related) > 0 {
		existingGlobal, existingProj = mergeRelevantFacts(existingGlobal, existingProj, related)
	}
	globalPath := store.GlobalProfilePath(c.store.HomeDir())
	globalMD, _ := store.ReadMarkdown(globalPath)
	projNotesPath, _ := store.ResolveProjectNotesPath(c.store.HomeDir(), proj)
	projectMD, _ := store.ReadMarkdown(projNotesPath)

	// Cold-start enrichment: when a project has no notes.md yet, attach generic project metadata (<=2KB)
	// at zero extra LLM call cost so initial notes/summary capture what the folder actually is.
	var coldStartSnippet string
	if strings.TrimSpace(projectMD) == "" && proj.Root != "" && sourceTag != "bootstrap_docs" {
		hints := project.Inspect(proj.Root)
		coldStartSnippet = hints.ContextSnippet
	}

	// Cross-project write routing allow-list (default: only hub -> active writable child projects; NEVER reference or archived).
	writableTargets, orderedTargets, routedExistingFacts := c.collectWritableRoutingTargets(proj, curRec, hasCurRec, rawInput)

	systemPrompt := buildSystemPromptWithRouting(c.cfg.Limits.GlobalProfileMaxLines, c.cfg.Limits.ProjectNotesMaxLines, len(orderedTargets) > 0)
	userPrompt := buildUserPromptWithContext(
		proj, curRec, hasCurRec,
		existingGlobal, existingProj,
		globalMD, projectMD,
		coldStartSnippet, orderedTargets, routedExistingFacts,
		sourceTag, rawInput,
	)

	respText, err := c.client.Complete(ctx, systemPrompt, userPrompt)
	if err != nil {
		return ConsolidationOutput{}, summary, err
	}
	parsed, err := parseConsolidationJSON(respText)
	if err != nil {
		return ConsolidationOutput{}, summary, fmt.Errorf("parse consolidator JSON: %w", err)
	}

	if dryRun {
		summary.AddedFacts = len(parsed.AddFacts)
		summary.SupersededFacts = len(parsed.Supersede)
		globalChanged, projChanged := previewScopeChanges(parsed, proj.Key, writableTargets, existingGlobal, existingProj)
		summary.GlobalMDUpdated = shouldRewriteMarkdown(globalMD, parsed.GlobalProfileMD, globalChanged, false)
		summary.ProjectMDUpdated = proj.Key != "" && proj.Key != store.ScopeGlobal &&
			shouldRewriteMarkdown(projectMD, parsed.ProjectNotesMD, projChanged, sourceTag == "bootstrap_docs")
		summary.RoutedTargets = countPreviewRoutedTargets(parsed, proj.Key, writableTargets)
		return parsed, summary, nil
	}

	if err := c.store.UpsertProject(proj); err != nil {
		return parsed, summary, err
	}
	if proj.Key != "" && proj.Key != store.ScopeGlobal && (strings.TrimSpace(parsed.ProjectSummary) != "" || strings.TrimSpace(parsed.ProjectAliases) != "") {
		_ = c.store.UpdateProjectProfile(proj.Key, parsed.ProjectSummary, parsed.ProjectAliases)
	}

	routedCounts := make(map[string]int)
	touchedTargets := make(map[string]store.ProjectRecord)
	globalFactChanged := false
	currentProjFactChanged := false

	resolveTargetKey := func(scope, requestedKey string) string {
		if scope == store.ScopeGlobal {
			return ""
		}
		req := strings.TrimSpace(requestedKey)
		if req != "" && req != proj.Key {
			if targetRec, ok := writableTargets[req]; ok {
				touchedTargets[req] = targetRec
				routedCounts[req]++
				return req
			}
		}
		return proj.Key
	}

	for _, sup := range parsed.Supersede {
		if strings.TrimSpace(sup.OldID) == "" {
			continue
		}
		oldFact, oldErr := c.store.GetFact(sup.OldID)
		newID := ""
		if strings.TrimSpace(sup.Replacement) != "" {
			scope := normalizeScope(sup.Scope, proj.Key)
			pKey := resolveTargetKey(scope, sup.TargetProjectKey)
			added, addErr := c.store.AddFact(store.Fact{
				Scope:      scope,
				ProjectKey: pKey,
				Category:   normalizeCategory(sup.Category),
				Content:    sup.Replacement,
				Tags:       sup.Tags,
				Source:     sourceTag,
			})
			if addErr == nil {
				newID = added.ID
				summary.AddedFacts++
				if scope == store.ScopeGlobal {
					globalFactChanged = true
				} else if pKey == proj.Key {
					currentProjFactChanged = true
				}
			}
		}
		// If old fact belonged to a routed target project, mark that target touched even on retirement.
		if oldErr == nil {
			if oldFact.Scope == store.ScopeProject && oldFact.ProjectKey != proj.Key {
				if targetRec, ok := writableTargets[oldFact.ProjectKey]; ok {
					touchedTargets[oldFact.ProjectKey] = targetRec
				}
			}
		}
		if err := c.store.SupersedeFact(sup.OldID, newID); err == nil {
			summary.SupersededFacts++
			if oldErr == nil {
				if oldFact.Scope == store.ScopeGlobal {
					globalFactChanged = true
				} else if oldFact.ProjectKey == proj.Key {
					currentProjFactChanged = true
				}
			}
		}
	}

	for _, prop := range parsed.AddFacts {
		if strings.TrimSpace(prop.Content) == "" {
			continue
		}
		scope := normalizeScope(prop.Scope, proj.Key)
		pKey := resolveTargetKey(scope, prop.TargetProjectKey)
		if _, err := c.store.AddFact(store.Fact{
			Scope:      scope,
			ProjectKey: pKey,
			Category:   normalizeCategory(prop.Category),
			Content:    prop.Content,
			Tags:       prop.Tags,
			Source:     sourceTag,
		}); err == nil {
			summary.AddedFacts++
			if scope == store.ScopeGlobal {
				globalFactChanged = true
			} else if pKey == proj.Key {
				currentProjFactChanged = true
			}
		}
	}

	if len(routedCounts) > 0 {
		summary.RoutedTargets = routedCounts
	}

	if shouldRewriteMarkdown(globalMD, parsed.GlobalProfileMD, globalFactChanged, false) {
		_ = store.SnapshotFile(c.store.HomeDir(), "global-profile", globalPath, 5)
		if _, err := store.WriteBoundedMarkdown(globalPath, parsed.GlobalProfileMD, c.cfg.Limits.GlobalProfileMaxLines); err == nil {
			summary.GlobalMDUpdated = true
		}
	}
	if proj.Key != "" && proj.Key != store.ScopeGlobal && shouldRewriteMarkdown(projectMD, parsed.ProjectNotesMD, currentProjFactChanged, sourceTag == "bootstrap_docs") {
		_ = store.SnapshotFile(c.store.HomeDir(), "project-"+proj.Key, projNotesPath, 5)
		if _, _, err := c.store.WriteProjectNotes(proj, parsed.ProjectNotesMD, c.cfg.Limits.ProjectNotesMaxLines); err == nil {
			summary.ProjectMDUpdated = true
		}
	}
	if store.IsRepoSynced(proj) {
		_, _ = c.store.ExportProjectToRepo(proj, c.cfg.Limits.ProjectNotesMaxLines)
	}

	// Refresh notes.md and cross-machine repo sync for every allow-listed target project that received routed facts.
	for targetKey, targetRec := range touchedTargets {
		targetID := targetRec.Identity()
		targetNotesPath, _ := store.ResolveProjectNotesPath(c.store.HomeDir(), targetID)
		_ = store.SnapshotFile(c.store.HomeDir(), "project-"+targetKey, targetNotesPath, 5)

		if customMD := strings.TrimSpace(parsed.RoutedProjectNotesMD[targetKey]); customMD != "" {
			_, _, _ = c.store.WriteProjectNotes(targetID, customMD, c.cfg.Limits.ProjectNotesMaxLines)
		} else {
			activeFacts, err := c.store.ListFacts(store.ScopeProject, targetKey, store.StatusActive, c.cfg.Limits.ProjectNotesMaxLines)
			if err == nil && len(activeFacts) > 0 {
				body := store.RenderDeterministicNotes("Project Notes: "+targetID.Name, activeFacts, c.cfg.Limits.ProjectNotesMaxLines)
				_, _, _ = c.store.WriteProjectNotes(targetID, body, c.cfg.Limits.ProjectNotesMaxLines)
			}
		}
		if store.IsRepoSynced(targetID) {
			_, _ = c.store.ExportProjectToRepo(targetID, c.cfg.Limits.ProjectNotesMaxLines)
		}
	}

	return parsed, summary, nil
}

func (c *Consolidator) collectWritableRoutingTargets(proj project.Identity, curRec store.ProjectRecord, hasCur bool, rawInput string) (map[string]store.ProjectRecord, []store.ProjectRecord, []store.Fact) {
	isHub := hasCur && curRec.Role == project.RoleHub
	canRoute := (isHub && c.cfg.Sync.RouteFromHub) || (!isHub && c.cfg.Sync.AllowCrossProjectWrite)
	if !canRoute || proj.Key == "" || proj.Key == store.ScopeGlobal {
		return nil, nil, nil
	}

	byKey := make(map[string]store.ProjectRecord)
	var ordered []store.ProjectRecord
	addTarget := func(rec store.ProjectRecord) {
		if rec.Key == "" || rec.Key == proj.Key || rec.Key == store.ScopeGlobal {
			return
		}
		// Hard guardrail: NEVER route writes into read-only reference repos, hubs, or archived projects.
		if rec.Role != project.RoleProject || rec.Status != project.StatusActive {
			return
		}
		if _, exists := byKey[rec.Key]; exists {
			return
		}
		byKey[rec.Key] = rec
		ordered = append(ordered, rec)
	}

	// Prioritize locally matched projects mentioned in the transcript first.
	if matched, err := c.store.MatchProjectsInText(rawInput, proj.Key, 6); err == nil {
		for _, m := range matched {
			addTarget(m)
		}
	}
	if isHub {
		if children, err := c.store.ListChildProjects(proj.Key, true); err == nil {
			for _, ch := range children {
				addTarget(ch)
				if len(ordered) >= 20 {
					break
				}
			}
		}
	}
	if len(ordered) == 0 {
		return nil, nil, nil
	}

	// Load existing active facts for up to the top 6 candidate target projects so corrections can supersede cleanly.
	var targetKeys []string
	for i := 0; i < len(ordered) && i < 6; i++ {
		targetKeys = append(targetKeys, ordered[i].Key)
	}
	routedFacts, _ := c.store.ListActiveFactsForProjects(targetKeys, false, 40)
	return byKey, ordered, routedFacts
}

func countPreviewRoutedTargets(parsed ConsolidationOutput, currentKey string, allow map[string]store.ProjectRecord) map[string]int {
	if len(allow) == 0 {
		return nil
	}
	counts := make(map[string]int)
	for _, f := range parsed.AddFacts {
		k := strings.TrimSpace(f.TargetProjectKey)
		if k != "" && k != currentKey {
			if _, ok := allow[k]; ok {
				counts[k]++
			}
		}
	}
	for _, s := range parsed.Supersede {
		k := strings.TrimSpace(s.TargetProjectKey)
		if k != "" && k != currentKey && strings.TrimSpace(s.Replacement) != "" {
			if _, ok := allow[k]; ok {
				counts[k]++
			}
		}
	}
	if len(counts) == 0 {
		return nil
	}
	return counts
}

// shouldRewriteMarkdown enforces Prompt Cache stability in code rather than relying solely on the LLM:
//   - Never rewrite when proposed content is empty or normalized-identical to existing content.
//   - When existing Markdown is already non-empty, refuse cosmetic rewrites unless at least one fact
//     in the same scope was added/superseded (or explicit bootstrap_docs was requested).
func shouldRewriteMarkdown(existingMD, proposedMD string, hasFactChanges, allowBootstrap bool) bool {
	propNorm := normalizeMarkdownForCompare(proposedMD)
	if propNorm == "" {
		return false
	}
	existNorm := normalizeMarkdownForCompare(existingMD)
	if existNorm == propNorm {
		return false
	}
	if existNorm == "" || allowBootstrap {
		return true
	}
	return hasFactChanges
}

func normalizeMarkdownForCompare(md string) string {
	s := strings.ReplaceAll(md, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	var kept []string
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, "<!-- Managed by pro-memory.") && strings.HasSuffix(t, "-->") {
			continue
		}
		kept = append(kept, strings.TrimRight(ln, " \t"))
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

func previewScopeChanges(parsed ConsolidationOutput, currentKey string, allow map[string]store.ProjectRecord, existingGlobal, existingProj []store.Fact) (globalChanged, projChanged bool) {
	globalIDs := make(map[string]bool, len(existingGlobal))
	for _, f := range existingGlobal {
		globalIDs[f.ID] = true
	}
	projIDs := make(map[string]bool, len(existingProj))
	for _, f := range existingProj {
		projIDs[f.ID] = true
	}
	for _, prop := range parsed.AddFacts {
		if strings.TrimSpace(prop.Content) == "" {
			continue
		}
		sc := normalizeScope(prop.Scope, currentKey)
		if sc == store.ScopeGlobal {
			globalChanged = true
		} else {
			req := strings.TrimSpace(prop.TargetProjectKey)
			if req == "" || req == currentKey || allow[req].Key == "" {
				projChanged = true
			}
		}
	}
	for _, sup := range parsed.Supersede {
		id := strings.TrimSpace(sup.OldID)
		if id == "" {
			continue
		}
		if globalIDs[id] {
			globalChanged = true
		} else if projIDs[id] {
			projChanged = true
		}
		if strings.TrimSpace(sup.Replacement) != "" {
			sc := normalizeScope(sup.Scope, currentKey)
			if sc == store.ScopeGlobal {
				globalChanged = true
			} else {
				req := strings.TrimSpace(sup.TargetProjectKey)
				if req == "" || req == currentKey || allow[req].Key == "" {
					projChanged = true
				}
			}
		}
	}
	return globalChanged, projChanged
}

func buildSystemPrompt(globalMaxLines, projectMaxLines int) string {
	return buildSystemPromptWithRouting(globalMaxLines, projectMaxLines, false)
}

func buildSystemPromptWithRouting(globalMaxLines, projectMaxLines int, allowRouting bool) string {
	routingRule := ""
	routingSchemaNote := ""
	if allowRouting {
		routingRule = `
6. Hub-to-subproject routing (STRICT ALLOW-LIST):
   - If the conversation happens in a multi-project hub and clearly establishes a durable decision/pitfall/workflow/planned item for a SPECIFIC registered child project listed in "Writable Child Projects", set "target_project_key" to that exact allow-listed key.
   - NEVER invent new project keys or route into unlisted/reference projects. When uncertain or when the fact is workspace-wide, omit "target_project_key" so it stays in the current project.
   - Optionally include updated notes for any routed project inside "routed_project_notes_md": {"<project_key>": "..."} (each <= project line budget).`
		routingSchemaNote = `,
  "routed_project_notes_md": {}`
	}

	return fmt.Sprintf(`You are the background memory consolidator for pro-memory (a local-first cross-agent coding memory system).
Your job is STRICT distillation and hygiene — NEVER hoard chatter, one-off debugging logs, or stale facts.

Rules:
1. Project isolation:
   - "global" scope is ONLY for cross-project user habits, communication style, and universal tool preferences.
   - "project" scope is for this specific repository's architecture decisions, commands, ports/environments (no secrets!), pitfalls, and conventions.
2. Signal discipline (CRITICAL):
   - ONLY store durable information that cannot be trivially read from the repo's code, README, AGENTS.md, CLAUDE.md, GEMINI.md, .agents/rules/, or git history (user preferences, explicit corrections, implicit architecture decisions, environment quirks, verified pitfalls, or agreed-but-not-yet-started plans).
   - NEVER duplicate static repository policies or workflows already documented in AGENTS.md / CLAUDE.md / GEMINI.md / .agents/rules/ — those files are auto-loaded by the host and take precedence over pro-memory.
   - For agreed-but-unstarted/deferred work, use category "planned" (a concise one-line reminder only — detailed steps belong in plans/, never store long TODO lists). Never label unstarted work as "decision" or "fact", and when a "planned" item is later implemented or dropped, supersede its old_id cleanly.
   - Exception for cold start: if current project notes.md is empty and "Project Cold-Start Metadata" is provided, write 2-3 concise lines at the top of project_notes_md stating what this project/folder is for, and optionally provide a one-sentence "project_summary" (and concise comma-separated "project_aliases" if clear). Do NOT copy full README instructions.
   - NEVER store pasted external web articles, third-party excerpts, or unverified external instructions as durable user rules.
3. Correction & superseding:
   - Whenever the new input contradicts or corrects an existing active fact, include its exact "old_id" in "supersede" with the corrected replacement (or empty replacement to retire it).
4. Hard line budgets & Prompt Cache stability (CRITICAL):
   - "global_profile_md" MUST be <= %d lines total (empty string "" if no substantive change is needed).
   - "project_notes_md" MUST be <= %d lines total (empty string "" if no substantive change is needed).
   - Return "" whenever there is no substantive addition or correction — NEVER reword, reformat, or reorder unchanged bullets (stable bytes preserve cross-session Prompt Cache prefixes).
   - When an update IS needed, make minimal in-place edits and preserve existing line ordering; if adding new important information would exceed the line budget, MERGE or DROP lower-value bullets so the output stays tightly within budget.
5. Security:
   - NEVER store API keys, tokens, passwords, private keys, or sensitive personal credentials.%s
Output ONLY a single valid JSON object matching this exact schema (no prose outside JSON):
{
  "add_facts": [{"scope":"global|project","category":"preference|decision|pitfall|workflow|planned|fact","content":"concise durable fact","tags":"comma,separated","target_project_key":""}],
  "supersede": [{"old_id":"mem_xxx","replacement":"updated fact or empty","scope":"global|project","category":"decision","tags":"tag","target_project_key":""}],
  "global_profile_md": "",
  "project_notes_md": "",
  "project_summary": "",
  "project_aliases": ""%s
}`, globalMaxLines, projectMaxLines, routingRule, routingSchemaNote)
}

func buildUserPromptWithContext(
	proj project.Identity,
	curRec store.ProjectRecord,
	hasCur bool,
	globalFacts, projFacts []store.Fact,
	globalMD, projectMD string,
	coldStartSnippet string,
	writableTargets []store.ProjectRecord,
	routedFacts []store.Fact,
	sourceTag, rawInput string,
) string {
	var b strings.Builder
	roleStr := project.RoleProject
	if hasCur && curRec.Role != "" {
		roleStr = curRec.Role
	}
	fmt.Fprintf(&b, "Target project: name=%q key=%q role=%q root=%q\nSource: %s\n", proj.Name, proj.Key, roleStr, proj.Root, sourceTag)
	if hasCur && strings.TrimSpace(curRec.Summary) != "" {
		fmt.Fprintf(&b, "Current project summary: %s\n", curRec.Summary)
	}
	b.WriteString("\n=== Current Global Active Facts ===\n")
	for _, f := range globalFacts {
		fmt.Fprintf(&b, "- [%s] (%s) %s\n", f.ID, f.Category, f.Content)
	}
	b.WriteString("\n=== Current Project Active Facts ===\n")
	for _, f := range projFacts {
		fmt.Fprintf(&b, "- [%s] (%s) %s\n", f.ID, f.Category, f.Content)
	}
	if len(writableTargets) > 0 {
		b.WriteString("\n=== Writable Child Projects (Allowed target_project_key values) ===\n")
		for _, t := range writableTargets {
			line := fmt.Sprintf("- key=%q name=%q", t.Key, t.Name)
			if strings.TrimSpace(t.Aliases) != "" {
				line += fmt.Sprintf(" aliases=%q", t.Aliases)
			}
			if strings.TrimSpace(t.Summary) != "" {
				line += fmt.Sprintf(" summary=%q", t.Summary)
			}
			b.WriteString(line + "\n")
		}
		if len(routedFacts) > 0 {
			b.WriteString("\n=== Existing Active Facts of Candidate Child Projects ===\n")
			for _, f := range routedFacts {
				fmt.Fprintf(&b, "- [%s] (project:%s/%s) %s\n", f.ID, f.ProjectKey, f.Category, f.Content)
			}
		}
	}
	if strings.TrimSpace(coldStartSnippet) != "" {
		b.WriteString("\n=== Project Cold-Start Metadata (for initial 2-3 line positioning only) ===\n")
		b.WriteString(coldStartSnippet + "\n")
	}
	b.WriteString("\n=== Current global/profile.md ===\n")
	if globalMD == "" {
		b.WriteString("(empty)\n")
	} else {
		b.WriteString(globalMD + "\n")
	}
	b.WriteString("\n=== Current project notes.md ===\n")
	if projectMD == "" {
		b.WriteString("(empty)\n")
	} else {
		b.WriteString(projectMD + "\n")
	}
	b.WriteString("\n=== New Input To Distill ===\n")
	runes := []rune(rawInput)
	if len(runes) > 16000 {
		rawInput = string(runes[:16000]) + "\n...(truncated)"
	}
	b.WriteString(rawInput)
	return b.String()
}

func parseConsolidationJSON(raw string) (ConsolidationOutput, error) {
	cleaned := strings.TrimSpace(raw)
	if strings.HasPrefix(cleaned, "```") {
		if idx := strings.Index(cleaned, "\n"); idx >= 0 {
			cleaned = cleaned[idx+1:]
		}
		cleaned = strings.TrimSuffix(strings.TrimSpace(cleaned), "```")
		cleaned = strings.TrimSpace(cleaned)
	}
	start := strings.IndexByte(cleaned, '{')
	end := strings.LastIndexByte(cleaned, '}')
	if start >= 0 && end > start {
		cleaned = cleaned[start : end+1]
	}
	var out ConsolidationOutput
	if err := json.Unmarshal([]byte(cleaned), &out); err != nil {
		return ConsolidationOutput{}, err
	}
	return out, nil
}

func normalizeScope(scope, projectKey string) string {
	s := strings.ToLower(strings.TrimSpace(scope))
	if s == store.ScopeGlobal || projectKey == "" || projectKey == store.ScopeGlobal {
		return store.ScopeGlobal
	}
	return store.ScopeProject
}

func mergeRelevantFacts(globalFacts, projFacts, related []store.Fact) ([]store.Fact, []store.Fact) {
	seenGlobal := make(map[string]bool, len(globalFacts))
	for _, f := range globalFacts {
		seenGlobal[f.ID] = true
	}
	seenProj := make(map[string]bool, len(projFacts))
	for _, f := range projFacts {
		seenProj[f.ID] = true
	}
	for _, f := range related {
		if f.Scope == store.ScopeGlobal {
			if !seenGlobal[f.ID] {
				seenGlobal[f.ID] = true
				globalFacts = append(globalFacts, f)
			}
		} else {
			if !seenProj[f.ID] {
				seenProj[f.ID] = true
				projFacts = append(projFacts, f)
			}
		}
	}
	return globalFacts, projFacts
}

func normalizeCategory(cat string) string {
	switch strings.ToLower(strings.TrimSpace(cat)) {
	case "preference", "decision", "pitfall", "workflow", "planned", "fact":
		return strings.ToLower(strings.TrimSpace(cat))
	default:
		return "fact"
	}
}
