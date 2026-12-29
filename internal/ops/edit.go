package ops

import (
	"errors"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
)

// Keep dynamic-only global entries out of the static profile on edit.
func refreshOwners(st *store.Store, cfg config.Config, retired, added []store.Fact) error {
	all := append(append([]store.Fact{}, retired...), added...)
	global, err := refreshProjectOwners(st, cfg, all)
	if !global {
		return err
	}
	if len(retired) > 0 && len(added) == 1 && added[0].Scope == store.ScopeGlobal {
		current, readErr := store.ReadMarkdown(store.GlobalProfilePath(st.HomeDir()))
		if readErr != nil {
			return errors.Join(err, readErr)
		}
		if retired[0].Scope == store.ScopeGlobal && store.WithoutGlobalProfileFacts(current, retired) == current {
			added = nil
		}
	}
	_, profileErr := store.ApplyGlobalProfileDelta(st.HomeDir(), retired, added, cfg.Limits)
	return errors.Join(err, profileErr)
}

// refreshProjectOwners reports whether the caller must also update the global profile.
func refreshProjectOwners(st *store.Store, cfg config.Config, facts []store.Fact) (bool, error) {
	refreshed := map[string]bool{}
	global := false
	var refreshErr error
	for _, f := range facts {
		if f.Scope == store.ScopeGlobal {
			global = true
			continue
		}
		if f.Scope != store.ScopeProject || f.ProjectKey == "" || refreshed[f.ProjectKey] {
			continue
		}
		refreshed[f.ProjectKey] = true
		if rec, err := st.GetProjectByKey(f.ProjectKey); err == nil {
			refreshErr = errors.Join(refreshErr, st.SyncProjectMarkdownFromFacts(rec.Identity(), cfg.Limits.ProjectNotesMaxLines, cfg.Limits.ProjectNotesMaxBytes))
		}
	}
	return global, refreshErr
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
	if res.Old.Scope == store.ScopeGlobal && res.Fact.Scope == store.ScopeProject {
		// A scope correction belongs in project recall. Preserve curated
		// project notes instead of replacing them with the newest rows.
		exportOwners(st, cfg, res.Fact)
		_, err := store.RemoveGlobalProfileFacts(st.HomeDir(), []store.Fact{res.Old}, cfg.Limits)
		return res, err
	}
	return res, refreshOwners(st, cfg, []store.Fact{res.Old}, []store.Fact{res.Fact})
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
	return f, refreshOwners(st, cfg, nil, []store.Fact{f})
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
	return out, refreshForgotten(st, cfg, out)
}

// RestoreFacts restores every deleted fact in ids (full ids) in one transaction.
func RestoreFacts(st *store.Store, cfg config.Config, ids []string) ([]store.Fact, error) {
	out, err := st.RestoreFactsByID(ids)
	if err != nil {
		return nil, err
	}
	return out, refreshOwners(st, cfg, nil, out)
}
