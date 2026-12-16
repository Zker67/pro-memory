package ops

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/llm"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

// ProjectEdit lists registry changes; a nil field keeps the current value.
type ProjectEdit struct {
	Role     *string
	Aliases  *string // replaces every alias
	AddAlias *string // appends aliases
	Summary  *string
	Status   *string
	// Realm and Parent clear on "" or "none"; Parent also accepts a directory path.
	Realm  *string
	Parent *string
}

// ResolveOrRegister finds a registered project by key, name, alias or path, or prepares a new record
// for an existing directory (not yet saved).
func ResolveOrRegister(st *store.Store, target string) (store.ProjectRecord, error) {
	rec, err := st.ResolveRegisteredProject(target)
	if err == nil {
		return rec, nil
	}
	info, statErr := os.Stat(target)
	if statErr != nil || !info.IsDir() {
		return store.ProjectRecord{}, fmt.Errorf("project %q not found in registry and is not an existing directory", target)
	}
	id := project.Resolve(target)
	hints := project.Inspect(id.Root)
	return store.ProjectRecord{
		Key:     id.Key,
		Name:    id.Name,
		Root:    id.Root,
		Role:    project.RoleProject,
		Aliases: project.NormalizeAliases(hints.Aliases...),
		Summary: hints.Summary,
		Status:  project.StatusActive,
	}, nil
}

func clears(v string) bool {
	v = strings.TrimSpace(v)
	return v == "" || strings.EqualFold(v, "none")
}

// ApplyProjectEdit validates and saves edit over rec. A hub's realm change flows to the children that
// inherited the old realm (store.UpsertProjectRecord).
func ApplyProjectEdit(st *store.Store, rec store.ProjectRecord, edit ProjectEdit) (store.ProjectRecord, error) {
	if edit.Role != nil {
		if !project.IsValidRole(*edit.Role) {
			return store.ProjectRecord{}, fmt.Errorf("invalid role %q (expected project|hub|reference)", *edit.Role)
		}
		rec.Role = project.NormalizeRole(*edit.Role)
	}
	if edit.Status != nil {
		if !project.IsValidStatus(*edit.Status) {
			return store.ProjectRecord{}, fmt.Errorf("invalid status %q (expected active|archived)", *edit.Status)
		}
		rec.Status = project.NormalizeStatus(*edit.Status)
	}
	if edit.Aliases != nil {
		rec.Aliases = project.NormalizeAliases(*edit.Aliases)
	}
	if edit.AddAlias != nil {
		rec.Aliases = project.NormalizeAliases(rec.Aliases, *edit.AddAlias)
	}
	if edit.Summary != nil {
		rec.Summary = strings.TrimSpace(*edit.Summary)
	}
	if edit.Realm != nil {
		if clears(*edit.Realm) {
			rec.Realm = ""
		} else if rec.Realm = store.NormalizeRealm(*edit.Realm); rec.Realm == "" {
			return store.ProjectRecord{}, fmt.Errorf("invalid realm %q (expected letters, digits, '-' or '_')", *edit.Realm)
		}
	}
	if edit.Parent != nil {
		if clears(*edit.Parent) {
			rec.ParentKey = ""
		} else if pRec, pErr := st.ResolveRegisteredProject(*edit.Parent); pErr == nil {
			rec.ParentKey = pRec.Key
		} else {
			rec.ParentKey = project.Resolve(*edit.Parent).Key
		}
	}
	return st.UpsertProjectRecord(rec)
}

// ScanRequest describes `pro-memory projects scan`.
type ScanRequest struct {
	Root    string
	Role    string // project | reference
	Depth   int
	MarkHub bool
	Realm   string
	DryRun  bool
}

// ScanItem is one discovered repository.
type ScanItem struct {
	Key     string   `json:"project_key"`
	Name    string   `json:"name"`
	Root    string   `json:"root"`
	Role    string   `json:"role"`
	Summary string   `json:"summary,omitempty"`
	Aliases []string `json:"aliases,omitempty"`
	Sources []string `json:"sources,omitempty"`
}

// ScanReport is the result of ScanProjects.
type ScanReport struct {
	DryRun     bool       `json:"dry_run"`
	Scanned    string     `json:"scanned"`
	MarkHub    bool       `json:"mark_hub"`
	Role       string     `json:"role"`
	Count      int        `json:"count"`
	Discovered []ScanItem `json:"discovered"`
}

// ScanProjects discovers repositories under req.Root and, unless DryRun, registers them (and the
// root itself as a hub with MarkHub), keeping user-curated summaries, aliases, status and realms.
// st may be nil for a dry run.
func ScanProjects(st *store.Store, req ScanRequest) (ScanReport, error) {
	if req.Role == "" {
		req.Role = project.RoleProject
	}
	if req.Role != project.RoleProject && req.Role != project.RoleReference {
		return ScanReport{}, fmt.Errorf("invalid role %q for scan (expected project|reference)", req.Role)
	}
	realm := store.NormalizeRealm(req.Realm)
	if strings.TrimSpace(req.Realm) != "" && realm == "" {
		return ScanReport{}, fmt.Errorf("invalid realm %q (expected letters, digits, '-' or '_')", req.Realm)
	}
	discovered, err := project.ScanSubprojects(req.Root, project.ScanOptions{Role: req.Role, MaxDepth: req.Depth})
	if err != nil {
		return ScanReport{}, err
	}
	hubID := project.Resolve(req.Root)
	report := ScanReport{DryRun: req.DryRun, Scanned: hubID.Root, MarkHub: req.MarkHub, Role: req.Role}

	if req.DryRun || st == nil {
		report.DryRun = true
		for _, item := range discovered {
			report.Discovered = append(report.Discovered, ScanItem{
				Key: item.Identity.Key, Name: item.Identity.Name, Root: item.Identity.Root, Role: item.Role,
				Summary: item.Hints.Summary, Aliases: item.Hints.Aliases, Sources: item.Hints.Sources,
			})
		}
		report.Count = len(report.Discovered)
		return report, nil
	}

	parentKey := ""
	if req.MarkHub {
		hubHints := project.Inspect(hubID.Root)
		existingHub, gErr := st.GetProjectByKey(hubID.Key)
		hubSummary := hubHints.Summary
		hubAliases := project.NormalizeAliases(hubHints.Aliases...)
		hubRealm := realm
		if gErr == nil {
			if existingHub.Summary != "" {
				hubSummary = existingHub.Summary
			}
			hubAliases = project.NormalizeAliases(existingHub.Aliases, hubAliases)
			if hubRealm == "" {
				hubRealm = existingHub.Realm
			}
		}
		savedHub, err := st.UpsertProjectRecord(store.ProjectRecord{
			Key: hubID.Key, Name: hubID.Name, Root: hubID.Root, Role: project.RoleHub,
			Aliases: hubAliases, Summary: hubSummary, Status: project.StatusActive, Realm: hubRealm,
		})
		if err != nil {
			return report, err
		}
		parentKey = savedHub.Key
	} else if existingHub, gErr := st.GetProjectByKey(hubID.Key); gErr == nil && existingHub.Role == project.RoleHub {
		parentKey = existingHub.Key
	}

	for _, item := range discovered {
		existing, gErr := st.GetProjectByKey(item.Identity.Key)
		rec := store.ProjectRecord{
			Key:       item.Identity.Key,
			Name:      item.Identity.Name,
			Root:      item.Identity.Root,
			Role:      item.Role,
			Aliases:   project.NormalizeAliases(item.Hints.Aliases...),
			Summary:   item.Hints.Summary,
			ParentKey: parentKey,
			Status:    project.StatusActive,
			Realm:     realm,
		}
		if gErr == nil {
			// Preserve user-curated summary/aliases/status/realm on re-scan; only fill blanks.
			rec.Status = existing.Status
			if rec.Realm == "" {
				rec.Realm = existing.Realm
			}
			if existing.Summary != "" {
				rec.Summary = existing.Summary
			}
			rec.Aliases = project.NormalizeAliases(existing.Aliases, rec.Aliases)
			if existing.ParentKey != "" && parentKey == "" {
				rec.ParentKey = existing.ParentKey
			}
		}
		saved, err := st.UpsertProjectRecord(rec)
		if err != nil {
			return report, err
		}
		report.Discovered = append(report.Discovered, ScanItem{
			Key: saved.Key, Name: saved.Name, Root: saved.Root, Role: saved.Role, Summary: saved.Summary,
			Aliases: item.Hints.Aliases, Sources: item.Hints.Sources,
		})
	}
	report.Count = len(report.Discovered)
	return report, nil
}

// BootstrapReport is the result of BootstrapProject.
type BootstrapReport struct {
	DryRun  bool                 `json:"dry_run"`
	Mode    string               `json:"mode"` // deterministic | llm
	Project project.Identity     `json:"project"`
	Hints   project.ProfileHints `json:"hints"`
	Summary llm.ApplySummary     `json:"summary"`
}

// BootstrapProject refreshes a project's cold-start registry profile from its docs and, when the
// consolidation model is ready (and noLLM is false), distills its docs into facts and notes.
func BootstrapProject(ctx context.Context, st *store.Store, cfg config.Config, dir string, noLLM, dryRun bool) (BootstrapReport, error) {
	proj := project.Resolve(dir)
	hints := project.Inspect(proj.Root)
	if !dryRun {
		if err := st.UpsertProject(proj); err != nil {
			return BootstrapReport{}, err
		}
		if hints.Summary != "" || len(hints.Aliases) > 0 {
			_ = st.UpdateProjectProfile(proj.Key, hints.Summary, project.NormalizeAliases(hints.Aliases...))
		}
	}
	rep := BootstrapReport{DryRun: dryRun, Mode: "deterministic", Project: proj, Hints: hints}
	cons := llm.NewConsolidator(cfg, st)
	if !noLLM && cons.ClientReady() == nil && (hints.ContextSnippet != "" || hints.Summary != "") {
		rep.Mode = "llm"
		_, s, err := cons.BootstrapProjectFromDocs(ctx, proj, dryRun)
		if err != nil {
			return rep, fmt.Errorf("bootstrap project via LLM: %w", err)
		}
		rep.Summary = s
	}
	return rep, nil
}

// RepoEnable turns on Git-tracked .pro-memory/ for proj: pulls an existing folder from another machine
// first, otherwise exports the local memory into a new one.
func RepoEnable(st *store.Store, cfg config.Config, proj project.Identity) (store.RepoSyncResult, error) {
	if store.IsRepoSynced(proj) {
		return st.SyncRepoBidirectional(proj, cfg.Limits.ProjectNotesMaxLines)
	}
	return st.ExportProjectToRepo(proj, cfg.Limits.ProjectNotesMaxLines)
}
