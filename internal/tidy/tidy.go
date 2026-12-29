package tidy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/llm"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

const SourceTidy = "tidy"

type MergeProposal struct {
	IDs         []string `json:"ids"`
	Replacement string   `json:"replacement"`
	Category    string   `json:"category,omitempty"`
	Tags        string   `json:"tags,omitempty"`
}

type RetireProposal struct {
	ID     string `json:"id"`
	Reason string `json:"reason,omitempty"`
}

type Proposal struct {
	Merges         []MergeProposal  `json:"merges"`
	Retire         []RetireProposal `json:"retire"`
	ProjectNotesMD string           `json:"project_notes_md,omitempty"`
}

type ApplyResult struct {
	DryRun       bool     `json:"dry_run"`
	Proposal     Proposal `json:"proposal"`
	Merged       int      `json:"merged_clusters"`
	Superseded   int      `json:"superseded_facts"`
	Retired      int      `json:"retired_facts"`
	NotesUpdated bool     `json:"notes_updated"`
}

// Target describes the single project whose notes.md may be refreshed; zero value = no notes rewrite.
type Target struct {
	Project project.Identity
	NotesMD string
}

// HasCandidates reports whether the report contains anything worth a model call.
func (r Report) HasCandidates() bool {
	return len(r.NearDuplicates) > 0 || len(r.ExpiredPlanned) > 0 || len(r.LowAdoption) > 0
}

func candidateSet(r Report) map[string]FactRef {
	out := make(map[string]FactRef)
	for _, c := range r.NearDuplicates {
		for _, f := range c.Facts {
			out[f.ID] = f
		}
	}
	for _, f := range r.ExpiredPlanned {
		out[f.ID] = f
	}
	for _, f := range r.LowAdoption {
		out[f.ID] = f
	}
	return out
}

const systemPrompt = `You are pro-memory's offline memory tidier. You receive ONLY pre-selected hygiene candidates.
Rules:
1. "merges": for each near-duplicate cluster that really states the same thing, give all its ids and ONE concise replacement (<= 120 characters) preserving every distinct detail. Skip clusters whose members actually differ.
2. "retire": ids of [EXPIRED] plans that are no longer pending and low-adoption facts that are clearly noise or obsolete. When unsure, keep the fact (do not list it).
3. Never invent ids. Never add new knowledge. Never include secrets.
4. "project_notes_md": only when a current notes.md is provided and merged/retired facts appear in it, return the minimally edited notes (same line budget); otherwise "".
Output ONLY one JSON object: {"merges":[{"ids":["mem_x","mem_y"],"replacement":"","category":"","tags":""}],"retire":[{"id":"mem_z","reason":""}],"project_notes_md":""}`

func buildUserPrompt(r Report, t Target) string {
	var b strings.Builder
	if len(r.NearDuplicates) > 0 {
		b.WriteString("=== Near-duplicate clusters ===\n")
		for i, c := range r.NearDuplicates {
			fmt.Fprintf(&b, "Cluster %d:\n", i+1)
			for _, f := range c.Facts {
				fmt.Fprintf(&b, "- [%s] (%s) %s\n", f.ID, f.Category, f.Content)
			}
		}
	}
	if len(r.ExpiredPlanned) > 0 {
		b.WriteString("\n=== [EXPIRED] planned facts (past TTL) ===\n")
		for _, f := range r.ExpiredPlanned {
			fmt.Fprintf(&b, "- [%s] %s\n", f.ID, f.Content)
		}
	}
	if len(r.LowAdoption) > 0 {
		b.WriteString("\n=== Low-adoption facts (recalled often, never used) ===\n")
		for _, f := range r.LowAdoption {
			fmt.Fprintf(&b, "- [%s] (recalled %d, used 0) %s\n", f.ID, f.Recalled, f.Content)
		}
	}
	if strings.TrimSpace(t.NotesMD) != "" {
		b.WriteString("\n=== Current notes.md ===\n")
		b.WriteString(t.NotesMD + "\n")
	}
	return b.String()
}

// Plan asks the consolidation model for merge/retire proposals over the report's candidates only.
func Plan(ctx context.Context, homeDir string, cfg config.Config, r Report, t Target) (Proposal, error) {
	if !r.HasCandidates() {
		return Proposal{}, nil
	}
	client := llm.NewClient(homeDir, cfg)
	if err := client.Ready(); err != nil {
		return Proposal{}, err
	}
	resp, err := client.Complete(ctx, systemPrompt, buildUserPrompt(r, t))
	if err != nil {
		return Proposal{}, err
	}
	obj, ok := llm.ExtractLLMJSONObject(resp)
	if !ok {
		return Proposal{}, errors.New("tidy: model returned no JSON object")
	}
	var p Proposal
	if err := json.Unmarshal(obj, &p); err != nil {
		return Proposal{}, fmt.Errorf("tidy: parse proposal: %w", err)
	}
	return validate(p, r)
}

// validate drops nothing silently: any hallucinated id or cross-scope merge rejects the whole batch.
func validate(p Proposal, r Report) (Proposal, error) {
	cands := candidateSet(r)
	used := make(map[string]bool)
	for i, m := range p.Merges {
		m.Replacement = strings.TrimSpace(m.Replacement)
		if len(m.IDs) < 2 || m.Replacement == "" {
			return Proposal{}, fmt.Errorf("tidy: merge #%d needs >= 2 ids and a replacement", i+1)
		}
		var first FactRef
		for j, id := range m.IDs {
			f, ok := cands[id]
			if !ok {
				return Proposal{}, fmt.Errorf("tidy: merge #%d references unknown id %q", i+1, id)
			}
			if used[id] {
				return Proposal{}, fmt.Errorf("tidy: id %q appears in more than one action", id)
			}
			used[id] = true
			if j == 0 {
				first = f
			} else if f.Scope != first.Scope || f.ProjectKey != first.ProjectKey {
				return Proposal{}, fmt.Errorf("tidy: merge #%d mixes scopes/projects", i+1)
			}
		}
		p.Merges[i] = m
	}
	for _, rt := range p.Retire {
		if _, ok := cands[rt.ID]; !ok {
			return Proposal{}, fmt.Errorf("tidy: retire references unknown id %q", rt.ID)
		}
		if used[rt.ID] {
			return Proposal{}, fmt.Errorf("tidy: id %q appears in more than one action", rt.ID)
		}
		used[rt.ID] = true
	}
	return p, nil
}

// Apply writes a validated proposal. Old facts are superseded (never physically deleted) so every
// change stays traceable; notes.md is snapshotted before any rewrite.
func Apply(st *store.Store, cfg config.Config, r Report, p Proposal, t Target) (res ApplyResult, applyErr error) {
	res = ApplyResult{Proposal: p}
	cands := candidateSet(r)
	touched := make(map[string]bool)
	now := time.Now().Unix()
	// A later merge can fail after earlier retirements committed. Remove only
	// those retired entries, leaving model-generated replacements in recall.
	var retired []store.Fact
	defer func() {
		if len(retired) > 0 {
			_, err := store.RemoveGlobalProfileFacts(st.HomeDir(), retired, cfg.Limits)
			applyErr = errors.Join(applyErr, err)
		}
	}()
	recordRetirement := func(id string) error {
		if cands[id].Scope != store.ScopeGlobal {
			return nil
		}
		f, err := st.GetFact(id)
		if err != nil {
			return err
		}
		retired = append(retired, f)
		return nil
	}

	for _, m := range p.Merges {
		first := cands[m.IDs[0]]
		category := strings.TrimSpace(m.Category)
		if category == "" {
			category = first.Category
		}
		added, err := st.AddFact(store.Fact{
			Scope:      first.Scope,
			ProjectKey: first.ProjectKey,
			Category:   category,
			Content:    m.Replacement,
			Tags:       m.Tags,
			Source:     SourceTidy,
			ExpiresAt:  store.PlannedExpiry(category, cfg.Sync.PlannedTTLDays, now),
		})
		if err != nil {
			return res, err
		}
		res.Merged++
		for _, id := range m.IDs {
			// AddFact may return an existing member when the replacement equals its text; keep that one.
			if id == added.ID {
				continue
			}
			if err := st.SupersedeFact(id, added.ID); err == nil {
				res.Superseded++
				if err := recordRetirement(id); err != nil {
					return res, err
				}
			}
		}
		touched[first.ProjectKey] = true
	}
	for _, rt := range p.Retire {
		if err := st.SupersedeFact(rt.ID, ""); err == nil {
			res.Retired++
			if err := recordRetirement(rt.ID); err != nil {
				return res, err
			}
			touched[cands[rt.ID].ProjectKey] = true
		}
	}

	maxLines := cfg.Limits.ProjectNotesMaxLines
	maxBytes := cfg.Limits.ProjectNotesMaxBytes
	if t.Project.Key != "" && strings.TrimSpace(p.ProjectNotesMD) != "" && touched[t.Project.Key] {
		notesPath, _ := store.ResolveProjectNotesPath(st.HomeDir(), t.Project)
		_ = store.SnapshotFile(st.HomeDir(), "project-"+t.Project.Key, notesPath, 5)
		if _, _, err := st.WriteProjectNotesWithBytes(t.Project, p.ProjectNotesMD, maxLines, maxBytes); err == nil {
			res.NotesUpdated = true
		}
	}
	for key := range touched {
		if key == "" {
			continue
		}
		if rec, err := st.GetProjectByKey(key); err == nil && store.IsRepoSynced(rec.Identity()) {
			_, _ = st.ExportProjectToRepo(rec.Identity(), maxLines)
		}
	}
	return res, nil
}
