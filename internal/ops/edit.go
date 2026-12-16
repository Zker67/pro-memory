package ops

import (
	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

// refreshOwners re-renders the bounded notes (and the repo export of repo-synced projects) once per
// scope the facts belong to: each project once, and the global profile alone only when no project was
// touched (refreshing a project rewrites the global profile too), as Forget does.
func refreshOwners(st *store.Store, cfg config.Config, facts ...store.Fact) {
	refreshed := map[string]bool{}
	global := false
	for _, f := range facts {
		if f.Scope != store.ScopeProject || f.ProjectKey == "" {
			global = true
			continue
		}
		if refreshed[f.ProjectKey] {
			continue
		}
		refreshed[f.ProjectKey] = true
		if rec, err := st.GetProjectByKey(f.ProjectKey); err == nil {
			_ = st.SyncMarkdownFromFacts(rec.Identity(), cfg.Limits.GlobalProfileMaxLines, cfg.Limits.ProjectNotesMaxLines)
		}
	}
	if global && len(refreshed) == 0 {
		_ = st.SyncMarkdownFromFacts(project.Identity{}, cfg.Limits.GlobalProfileMaxLines, cfg.Limits.ProjectNotesMaxLines)
	}
}

// exportOwners refreshes only the repo export of repo-synced projects the facts belong to (a verify
// changes no notes text).
func exportOwners(st *store.Store, cfg config.Config, facts ...store.Fact) {
	exported := map[string]bool{}
	for _, f := range facts {
		if f.Scope != store.ScopeProject || f.ProjectKey == "" || exported[f.ProjectKey] {
			continue
		}
		exported[f.ProjectKey] = true
		if rec, err := st.GetProjectByKey(f.ProjectKey); err == nil && store.IsRepoSynced(rec.Identity()) {
			_, _ = st.ExportProjectToRepo(rec.Identity(), cfg.Limits.ProjectNotesMaxLines)
		}
	}
}

// EditFact applies a hand edit (see store.EditFact) and refreshes the notes of the old and the new
// owner. idOrPrefix may be a unique prefix of an active fact's id.
func EditFact(st *store.Store, cfg config.Config, idOrPrefix string, p store.FactPatch, overrideTombstone bool) (store.EditResult, error) {
	id, err := st.ResolveFactID(idOrPrefix, store.StatusActive)
	if err != nil {
		return store.EditResult{}, err
	}
	res, err := st.EditFact(id, p, store.EditOptions{
		PlannedTTLDays:    cfg.Sync.PlannedTTLDays,
		TombstoneDays:     cfg.Sync.TombstoneDays,
		OverrideTombstone: overrideTombstone,
	})
	if err != nil {
		return res, err
	}
	if !res.Changed {
		return res, nil
	}
	refreshOwners(st, cfg, res.Old, res.Fact)
	return res, nil
}

// RestoreFact brings a deleted fact back (idOrPrefix may be a unique prefix of a deleted fact's id).
func RestoreFact(st *store.Store, cfg config.Config, idOrPrefix string) (store.Fact, error) {
	id, err := st.ResolveFactID(idOrPrefix, store.StatusDeleted)
	if err != nil {
		return store.Fact{}, err
	}
	f, err := st.RestoreFact(id)
	if err != nil {
		return f, err
	}
	refreshOwners(st, cfg, f)
	return f, nil
}

// VerifyFacts verifies every fact in ids (full ids) in one transaction; planned facts get the
// configured TTL again.
func VerifyFacts(st *store.Store, cfg config.Config, ids []string) ([]store.Fact, error) {
	out, err := st.VerifyFactsByID(ids, cfg.Sync.PlannedTTLDays)
	if err != nil {
		return nil, err
	}
	exportOwners(st, cfg, out...)
	return out, nil
}

// ForgetFacts tombstones every fact in ids (full ids) in one transaction.
func ForgetFacts(st *store.Store, cfg config.Config, ids []string) ([]store.Fact, error) {
	out, err := st.ForgetFactsByID(ids)
	if err != nil {
		return nil, err
	}
	refreshOwners(st, cfg, out...)
	return out, nil
}

// RestoreFacts restores every deleted fact in ids (full ids) in one transaction.
func RestoreFacts(st *store.Store, cfg config.Config, ids []string) ([]store.Fact, error) {
	out, err := st.RestoreFactsByID(ids)
	if err != nil {
		return nil, err
	}
	refreshOwners(st, cfg, out...)
	return out, nil
}
