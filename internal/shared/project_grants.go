package shared

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/Zker67/pro-memory/internal/store"
)

// GrantProjects expands a local template under only the roots explicitly
// selected in this operation. A new workspace will require its own grant.
func (s *Service) GrantProjects(ctx context.Context, agent, pattern string, additionalDirs []string) ([]Grant, error) {
	if s.current.Key == "" || !strings.HasPrefix(filepath.ToSlash(pattern), "<project>/") {
		return nil, errProject
	}
	st, err := s.writer()
	if err != nil {
		return nil, err
	}
	defer st.Close()
	projects := []*Service{s}
	seen := map[string]bool{s.current.Key: true}
	for _, dir := range additionalDirs {
		if strings.TrimSpace(dir) == "" || strings.HasPrefix(filepath.ToSlash(dir), "//") {
			return nil, errProject
		}
		other, err := New(s.home, dir)
		if err != nil {
			return nil, err
		}
		if seen[other.ProjectKey()] {
			continue
		}
		if err := other.writable(st, false); err != nil {
			return nil, err
		}
		projects = append(projects, other)
		seen[other.ProjectKey()] = true
	}
	if err = s.writable(st, true); err != nil {
		return nil, err
	}
	// Reject foreign workspaces before probing any of the selected files.
	// The transaction rechecks the registry in case it changed during I/O.
	primary, err := st.GetProjectByKey(s.current.Key)
	if err != nil {
		return nil, errPolicy
	}
	for _, other := range projects[1:] {
		rec, err := st.GetProjectByKey(other.current.Key)
		if err != nil || !store.AllowsCrossProjectRealm(primary.Realm, rec.Realm) {
			return nil, errPolicy
		}
	}
	selected := make([]store.SharedGrant, 0, len(projects))
	roots := map[string]string{}
	for _, workspace := range projects {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		g, err := workspace.validatedGrant(ctx, agent, pattern, store.ScopeProject)
		if err != nil {
			return nil, err
		}
		roots[g.ProjectKey] = workspace.current.Root
		selected = append(selected, store.SharedGrant(g))
	}
	saved, err := st.PutProjectGrants(ctx, selected, roots)
	if err != nil {
		return nil, safeError(err)
	}
	out := make([]Grant, len(saved))
	for i, g := range saved {
		out[i] = Grant(g)
	}
	return out, nil
}
