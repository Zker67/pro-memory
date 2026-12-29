// Package ops holds the write and query workflows shared by the CLI (cmd/pro-memory) and the
// desktop GUI facade (pkg/app), so both front ends run exactly the same logic.
package ops

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

// AddFact records a manual fact (global when proj.Key is empty) and refreshes the bounded notes,
// exactly as `pro-memory add` does.
func AddFact(st *store.Store, cfg config.Config, proj project.Identity, category, tags, content string) (store.Fact, error) {
	scope := store.ScopeGlobal
	if proj.Key != "" {
		scope = store.ScopeProject
		if err := st.UpsertProject(proj); err != nil {
			return store.Fact{}, err
		}
	}
	added, err := st.AddFact(store.Fact{
		Scope:      scope,
		ProjectKey: proj.Key,
		Category:   category,
		Content:    content,
		Tags:       tags,
		Source:     store.SourceManual,
		Confidence: 1.0,
		ExpiresAt:  store.PlannedExpiry(category, cfg.Sync.PlannedTTLDays, time.Now().Unix()),
	})
	if err != nil {
		return store.Fact{}, err
	}
	if scope == store.ScopeProject {
		return added, st.SyncProjectMarkdownFromFacts(proj, cfg.Limits.ProjectNotesMaxLines, cfg.Limits.ProjectNotesMaxBytes)
	}
	_, err = store.ApplyGlobalProfileDelta(st.HomeDir(), nil, []store.Fact{added}, cfg.Limits)
	return added, err
}

// Forget tombstones every active match, refreshes affected project notes and
// removes matching global entries from the current profile.
func Forget(st *store.Store, cfg config.Config, idOrPrefix string) ([]store.Fact, error) {
	forgotten, err := st.ForgetMatchingFacts(idOrPrefix)
	if err != nil || len(forgotten) == 0 {
		return forgotten, err
	}
	return forgotten, refreshForgotten(st, cfg, forgotten)
}

// A single prefix or batch may cover several projects and the global profile.
// Refreshing a project's notes must not repopulate or reorder the profile.
func refreshForgotten(st *store.Store, cfg config.Config, forgotten []store.Fact) error {
	global, err := refreshProjectOwners(st, cfg, forgotten)
	if global {
		_, profileErr := store.RemoveGlobalProfileFacts(st.HomeDir(), forgotten, cfg.Limits)
		err = errors.Join(err, profileErr)
	}
	return err
}

// Verify marks matching facts as re-verified (planned facts get extendDays more) and refreshes each
// fact's own repo export.
func Verify(st *store.Store, cfg config.Config, idOrPrefix string, extendDays int) ([]store.Fact, error) {
	verified, err := st.VerifyFact(idOrPrefix, extendDays)
	if err != nil || len(verified) == 0 {
		return verified, err
	}
	// A prefix may match facts of any project: refresh each fact's own repo export, not the CWD project's.
	exported := make(map[string]bool)
	for _, f := range verified {
		if f.Scope != store.ScopeProject || f.ProjectKey == "" || exported[f.ProjectKey] {
			continue
		}
		exported[f.ProjectKey] = true
		if rec, err := st.GetProjectByKey(f.ProjectKey); err == nil && store.IsRepoSynced(rec.Identity()) {
			_, _ = st.ExportProjectToRepo(rec.Identity(), cfg.Limits.ProjectNotesMaxLines)
		}
	}
	return verified, nil
}

// ExactSearch runs a literal search over the global scope plus projectKey, or, with allProjects, every
// registered project the realm rules allow (every project when realms are not enforced).
func ExactSearch(ctx context.Context, st *store.Store, cfg config.Config, projectKey, query string, limit, offset int, allProjects bool) (store.ExactSearchResult, error) {
	opts := store.ExactSearchOptions{Query: strings.TrimSpace(query), IncludeGlobal: true, Limit: limit, Offset: offset}
	switch {
	case allProjects && !cfg.Recall.EnforceRealm:
		opts.AllProjects = true
	case allProjects:
		curRealm := ""
		if rec, err := st.GetProjectByKey(projectKey); err == nil {
			curRealm = rec.Realm
		}
		records, err := st.ListProjectRecords("", "all")
		if err != nil {
			return store.ExactSearchResult{}, err
		}
		if projectKey != "" {
			opts.ProjectKeys = append(opts.ProjectKeys, projectKey)
		}
		for _, rec := range records {
			if store.AllowsCrossProjectRealm(curRealm, rec.Realm) {
				opts.ProjectKeys = append(opts.ProjectKeys, rec.Key)
			}
		}
	case projectKey != "":
		opts.ProjectKeys = []string{projectKey}
	}
	return st.ExactSearch(ctx, opts)
}
