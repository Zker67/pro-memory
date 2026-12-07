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
	AddFacts        []FactProposal      `json:"add_facts"`
	Supersede       []SupersedeProposal `json:"supersede"`
	GlobalProfileMD string              `json:"global_profile_md"`
	ProjectNotesMD  string              `json:"project_notes_md"`
}

type FactProposal struct {
	Scope    string `json:"scope"`    // global | project
	Category string `json:"category"` // preference | decision | pitfall | workflow | fact
	Content  string `json:"content"`
	Tags     string `json:"tags"`
}

type SupersedeProposal struct {
	OldID       string `json:"old_id"`
	Replacement string `json:"replacement"`
	Scope       string `json:"scope"`
	Category    string `json:"category"`
	Tags        string `json:"tags"`
}

type ApplySummary struct {
	ProjectKey       string `json:"project_key"`
	AddedFacts       int    `json:"added_facts"`
	SupersededFacts  int    `json:"superseded_facts"`
	GlobalMDUpdated  bool   `json:"global_md_updated"`
	ProjectMDUpdated bool   `json:"project_md_updated"`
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
// supersedes contradicted memories, and compacts bounded Markdown notes.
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

func (c *Consolidator) consolidateRawText(ctx context.Context, proj project.Identity, sourceTag, rawInput string, dryRun bool) (ConsolidationOutput, ApplySummary, error) {
	summary := ApplySummary{ProjectKey: proj.Key}
	if store.IsRepoSynced(proj) {
		_, _ = c.store.PullRepoIntoStore(proj)
	}
	existingGlobal, _ := c.store.ListFacts(store.ScopeGlobal, "", store.StatusActive, 40)
	existingProj, _ := c.store.ListFacts(store.ScopeProject, proj.Key, store.StatusActive, 60)
	globalMD, _ := store.ReadMarkdown(store.GlobalProfilePath(c.store.HomeDir()))
	projNotesPath, _ := store.ResolveProjectNotesPath(c.store.HomeDir(), proj)
	projectMD, _ := store.ReadMarkdown(projNotesPath)

	systemPrompt := buildSystemPrompt(c.cfg.Limits.GlobalProfileMaxLines, c.cfg.Limits.ProjectNotesMaxLines)
	userPrompt := buildUserPrompt(proj, existingGlobal, existingProj, globalMD, projectMD, sourceTag, rawInput)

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
		summary.GlobalMDUpdated = strings.TrimSpace(parsed.GlobalProfileMD) != ""
		summary.ProjectMDUpdated = strings.TrimSpace(parsed.ProjectNotesMD) != ""
		return parsed, summary, nil
	}

	if err := c.store.UpsertProject(proj); err != nil {
		return parsed, summary, err
	}

	for _, sup := range parsed.Supersede {
		if strings.TrimSpace(sup.OldID) == "" {
			continue
		}
		newID := ""
		if strings.TrimSpace(sup.Replacement) != "" {
			scope := normalizeScope(sup.Scope, proj.Key)
			pKey := proj.Key
			if scope == store.ScopeGlobal {
				pKey = ""
			}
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
			}
		}
		if err := c.store.SupersedeFact(sup.OldID, newID); err == nil {
			summary.SupersededFacts++
		}
	}

	for _, prop := range parsed.AddFacts {
		if strings.TrimSpace(prop.Content) == "" {
			continue
		}
		scope := normalizeScope(prop.Scope, proj.Key)
		pKey := proj.Key
		if scope == store.ScopeGlobal {
			pKey = ""
		}
		if _, err := c.store.AddFact(store.Fact{
			Scope:      scope,
			ProjectKey: pKey,
			Category:   normalizeCategory(prop.Category),
			Content:    prop.Content,
			Tags:       prop.Tags,
			Source:     sourceTag,
		}); err == nil {
			summary.AddedFacts++
		}
	}

	if strings.TrimSpace(parsed.GlobalProfileMD) != "" {
		if _, err := store.WriteBoundedMarkdown(store.GlobalProfilePath(c.store.HomeDir()), parsed.GlobalProfileMD, c.cfg.Limits.GlobalProfileMaxLines); err == nil {
			summary.GlobalMDUpdated = true
		}
	}
	if proj.Key != "" && proj.Key != store.ScopeGlobal && strings.TrimSpace(parsed.ProjectNotesMD) != "" {
		if _, _, err := c.store.WriteProjectNotes(proj, parsed.ProjectNotesMD, c.cfg.Limits.ProjectNotesMaxLines); err == nil {
			summary.ProjectMDUpdated = true
		}
	}
	if store.IsRepoSynced(proj) {
		_, _ = c.store.ExportProjectToRepo(proj, c.cfg.Limits.ProjectNotesMaxLines)
	}
	return parsed, summary, nil
}

func buildSystemPrompt(globalMaxLines, projectMaxLines int) string {
	return fmt.Sprintf(`You are the background memory consolidator for pro-memory (a local-first cross-agent coding memory system).
Your job is STRICT distillation and hygiene — NEVER hoard chatter, one-off debugging logs, or stale facts.

Rules:
1. Project isolation:
   - "global" scope is ONLY for cross-project user habits, communication style, and universal tool preferences.
   - "project" scope is for this specific repository's architecture decisions, commands, ports/environments (no secrets!), pitfalls, and conventions.
2. Correction & superseding:
   - Whenever the new input contradicts or corrects an existing active fact, include its exact "old_id" in "supersede" with the corrected replacement (or empty replacement to retire it).
3. Hard line budgets (CRITICAL):
   - "global_profile_md" MUST be <= %d lines total (empty string "" if no update needed).
   - "project_notes_md" MUST be <= %d lines total (empty string "" if no update needed).
   - If adding new important information would exceed the line budget, MERGE or DROP lower-value bullets so the output stays tightly within budget.
4. Security:
   - NEVER store API keys, tokens, passwords, private keys, or sensitive personal credentials.
5. Output ONLY a single valid JSON object matching this exact schema (no prose outside JSON):
{
  "add_facts": [{"scope":"global|project","category":"preference|decision|pitfall|workflow|fact","content":"concise durable fact","tags":"comma,separated"}],
  "supersede": [{"old_id":"mem_xxx","replacement":"updated fact or empty","scope":"global|project","category":"decision","tags":"tag"}],
  "global_profile_md": "",
  "project_notes_md": ""
}`, globalMaxLines, projectMaxLines)
}

func buildUserPrompt(proj project.Identity, globalFacts, projFacts []store.Fact, globalMD, projectMD, sourceTag, rawInput string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Target project: name=%q key=%q root=%q\nSource: %s\n\n", proj.Name, proj.Key, proj.Root, sourceTag)
	b.WriteString("=== Current Global Active Facts ===\n")
	for _, f := range globalFacts {
		fmt.Fprintf(&b, "- [%s] (%s) %s\n", f.ID, f.Category, f.Content)
	}
	b.WriteString("\n=== Current Project Active Facts ===\n")
	for _, f := range projFacts {
		fmt.Fprintf(&b, "- [%s] (%s) %s\n", f.ID, f.Category, f.Content)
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

func normalizeCategory(cat string) string {
	switch strings.ToLower(strings.TrimSpace(cat)) {
	case "preference", "decision", "pitfall", "workflow", "fact":
		return strings.ToLower(strings.TrimSpace(cat))
	default:
		return "fact"
	}
}
