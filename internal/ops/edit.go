package ops

import (
	"errors"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
)

// RefreshFactChanges updates the affected notes after a committed change.
// Use full, before/after facts, including the old content on in-place edits.
func RefreshFactChanges(st *store.Store, cfg config.Config, retired, added []store.Fact) error {
	if len(retired) == 1 && len(added) == 1 && retired[0].Scope == store.ScopeGlobal && added[0].Scope == store.ScopeProject {
		// A scope correction belongs in project recall. Preserve the existing
		// curated project notes while updating any enabled repo export.
		exportOwners(st, cfg, added[0])
		_, err := st.RefreshGlobalProfile(retired, nil, cfg.Limits)
		return err
	}
	all := append(append([]store.Fact{}, retired...), added...)
	global, err := refreshProjectOwners(st, cfg, all)
	if !global {
		return err
	}
	_, profileErr := st.RefreshGlobalProfile(retired, added, cfg.Limits)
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
	return res, RefreshFactChanges(st, cfg, []store.Fact{res.Old}, []store.Fact{res.Fact})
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
	return f, RefreshFactChanges(st, cfg, nil, []store.Fact{f})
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
	return out, RefreshFactChanges(st, cfg, out, nil)
}

// RestoreFacts restores every deleted fact in ids (full ids) in one transaction.
func RestoreFacts(st *store.Store, cfg config.Config, ids []string) ([]store.Fact, error) {
	out, err := st.RestoreFactsByID(ids)
	if err != nil {
		return nil, err
	}
	return out, RefreshFactChanges(st, cfg, nil, out)
}
