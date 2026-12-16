package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Zker67/pro-memory/internal/ops"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

// Project roles and statuses.
const (
	RoleProject    = project.RoleProject
	RoleHub        = project.RoleHub
	RoleReference  = project.RoleReference
	ProjectActive  = project.StatusActive
	ProjectArchive = project.StatusArchived
)

// NormalizeRealm lowercases a realm and drops characters outside [a-z0-9_-].
func NormalizeRealm(realm string) string { return store.NormalizeRealm(realm) }

// ProjectChange is the full set of editable registry fields.
type ProjectChange struct {
	Role    string
	Realm   string // "" clears it (a child then inherits its hub's)
	Status  string
	Aliases string // comma separated
	Summary string
}

// RealmImpact counts the children of hub key whose realm follows when the hub's realm becomes
// newRealm: the children still on the hub's current realm, and those without one.
func (s *Service) RealmImpact(key, newRealm string) (int, error) {
	rec, err := s.st.GetProjectByKey(key)
	if err != nil {
		return 0, err
	}
	newRealm = store.NormalizeRealm(newRealm)
	if rec.Role != project.RoleHub || rec.Realm == newRealm {
		return 0, nil
	}
	recs, err := s.st.ListProjectRecords("all", "all")
	if err != nil {
		return 0, err
	}
	n := 0
	for _, c := range recs {
		if c.ParentKey != key || c.Key == key {
			continue
		}
		if (rec.Realm != "" && c.Realm == rec.Realm) || (newRealm != "" && c.Realm == "") {
			n++
		}
	}
	return n, nil
}

// UpdateProject saves a project's registry fields, as `pro-memory projects set` does.
func (s *Service) UpdateProject(key string, ch ProjectChange) (ProjectRecord, error) {
	rec, err := s.st.GetProjectByKey(key)
	if err != nil {
		return ProjectRecord{}, err
	}
	if r := strings.TrimSpace(ch.Realm); r != "" && store.NormalizeRealm(r) != strings.ToLower(r) {
		return ProjectRecord{}, fmt.Errorf("invalid realm %q (expected letters, digits, '-' or '_')", ch.Realm)
	}
	return ops.ApplyProjectEdit(s.st, rec, ops.ProjectEdit{
		Role: &ch.Role, Realm: &ch.Realm, Status: &ch.Status, Aliases: &ch.Aliases, Summary: &ch.Summary,
	})
}

// ScanProjects discovers repositories under a directory and, unless DryRun, registers them.
func (s *Service) ScanProjects(req ScanRequest) (ScanReport, error) {
	if fi, err := os.Stat(req.Root); err != nil || !fi.IsDir() {
		return ScanReport{}, fmt.Errorf("%q is not a directory", req.Root)
	}
	st := s.st
	if req.DryRun {
		st = nil
	}
	return ops.ScanProjects(st, req)
}

// PruneProjects removes scratch projects and cleans up those whose directory is gone (archiving the
// ones that still hold memory). With dryRun it only lists what it would do.
func (s *Service) PruneProjects(dryRun bool) ([]PruneAction, error) {
	return s.st.PruneProjects(dryRun)
}

// BootstrapProject builds a project's cold-start profile from its docs (with the model when ready).
func (s *Service) BootstrapProject(ctx context.Context, key string) (BootstrapReport, error) {
	id, err := s.identity(key)
	if err != nil {
		return BootstrapReport{}, err
	}
	if fi, err := os.Stat(id.Root); err != nil || !fi.IsDir() {
		return BootstrapReport{}, fmt.Errorf("project directory %q is missing", id.Root)
	}
	return ops.BootstrapProject(ctx, s.st, s.Config(), id.Root, false, false)
}

// RepoEnable keeps a project's memory in a Git-tracked .pro-memory/ folder of its repository.
func (s *Service) RepoEnable(key string) (RepoSyncResult, error) {
	id, err := s.identity(key)
	if err != nil {
		return RepoSyncResult{}, err
	}
	return ops.RepoEnable(s.st, s.Config(), id)
}

// RepoSync pulls changes another machine committed to .pro-memory/ and exports local ones.
func (s *Service) RepoSync(key string) (RepoSyncResult, error) {
	id, err := s.identity(key)
	if err != nil {
		return RepoSyncResult{}, err
	}
	return s.st.SyncRepoBidirectional(id, s.Config().Limits.ProjectNotesMaxLines)
}

// RepoDisable returns a project to local-only memory: it pulls the folder's facts, keeps its notes in
// the local copy, then removes <root>/.pro-memory/ (Git still has it).
func (s *Service) RepoDisable(key string) error {
	id, err := s.identity(key)
	if err != nil {
		return err
	}
	if !store.IsRepoSynced(id) {
		return nil
	}
	dir := store.RepoMemoryDir(id.Root)
	if filepath.Base(dir) != store.RepoDirName || filepath.Dir(dir) != filepath.Clean(id.Root) {
		return errors.New("refusing to remove an unexpected directory")
	}
	cfg := s.Config()
	if _, err := s.st.PullRepoIntoStore(id); err != nil {
		return err
	}
	notes, err := store.ReadMarkdown(store.RepoNotesPath(id.Root))
	if err != nil {
		return err
	}
	if notes = stripManagedHeader(notes); notes != "" {
		local := store.ProjectNotesPath(s.home, id.Key)
		if _, err := store.WriteBoundedMarkdownWithBytes(local, notes, cfg.Limits.ProjectNotesMaxLines, cfg.Limits.ProjectNotesMaxBytes); err != nil {
			return err
		}
	}
	return os.RemoveAll(dir)
}
