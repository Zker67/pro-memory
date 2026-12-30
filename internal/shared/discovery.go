package shared

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/Zker67/pro-memory/internal/store"
)

type DiscoveryInput struct {
	Agent  string `json:"agent,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	Offset int    `json:"offset,omitempty"`
}

type Candidate struct {
	ManualOnly  bool   `json:"manual_only,omitempty"`
	Hidden      bool   `json:"hidden,omitempty"`
	ID          string `json:"id"`
	Agent       string `json:"agent"`
	Kind        string `json:"kind"`
	Label       string `json:"label,omitempty"`
	Path        string `json:"path,omitempty"`
	ProjectOnly bool   `json:"project_only,omitempty"`
	GlobalOnly  bool   `json:"global_only,omitempty"`
	Count       int    `json:"count"`
	Grant       string `json:"grant,omitempty"`
}

type DiscoveryPage struct {
	CodexStatus string      `json:"codex_status,omitempty"`
	GrokStatus  string      `json:"grok_status,omitempty"`
	Items       []Candidate `json:"items"`
	Total       int         `json:"total"`
	NextOffset  int         `json:"next_offset,omitempty"`
	Skipped     int         `json:"skipped,omitempty"`
}

// An explicit profile isolates previews and tests from host environment
// variables. Only local launchers can set it, never tool arguments.
func (s *Service) WithDiscoveryHome(home string) *Service {
	c := *s
	c.discoveryHome = home
	return &c
}

func candidateID(agent, path, projectKey string) string {
	path = filepath.Clean(path)
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	sum := sha256.Sum256([]byte(projectKey + "\x00" + agent + "\x00" + path))
	return "nc1_" + agent + "_" + hex.EncodeToString(sum[:16])
}

func (s *Service) inventory(ctx context.Context, agent string) (DiscoveryPage, error) {
	if err := checkAgent(agent); err != nil {
		return DiscoveryPage{}, err
	}
	_, page, err := s.WithNativeScope("project").catalog(ctx, agent, true)
	return page, err
}

func (s *Service) Discover(ctx context.Context, in DiscoveryInput) (DiscoveryPage, error) {
	if in.Limit < 0 || in.Limit > 100 || in.Offset < 0 {
		return DiscoveryPage{}, errors.New("发现列表每页最多 100 项，偏移量不能为负")
	}
	if in.Limit == 0 {
		in.Limit = 30
	}
	page, err := s.inventory(ctx, in.Agent)
	if err != nil {
		return DiscoveryPage{}, err
	}
	start := min(in.Offset, page.Total)
	end := min(page.Total, start+in.Limit)
	page.Items = append([]Candidate{}, page.Items[start:end]...)
	if end < page.Total {
		page.NextOffset = end
	}
	return page, nil
}

// No names, directories or identifiers derived from the account label are
// sent to the MCP caller. A candidate ID is not an access grant.
func (s *Service) DiscoverPublic(ctx context.Context, in DiscoveryInput) (DiscoveryPage, error) {
	if in.Limit > 50 {
		return DiscoveryPage{}, errRange
	}
	page, err := s.Discover(ctx, in)
	if err != nil {
		return DiscoveryPage{}, err
	}
	for i := range page.Items {
		page.Items[i].Path = ""
		page.Items[i].Label = ""
	}
	return page, nil
}

func (s *Service) GrantCandidate(ctx context.Context, id, scope string) (Grant, error) {
	gs, err := s.GrantCandidates(ctx, []string{id}, scope)
	if err != nil {
		return Grant{}, err
	}
	return gs[0], nil
}

// Resolve the selected IDs afresh. A stale UI selection or an account switch
// must not authorize whichever directory now occupies the old list index.
func (s *Service) GrantCandidates(ctx context.Context, ids []string, scope string) ([]Grant, error) {
	if len(ids) == 0 || len(ids) > 100 {
		return nil, errors.New("请一次选择 1 至 100 个来源")
	}
	if scope == "" {
		scope = store.ScopeProject
	}
	if scope != store.ScopeGlobal && scope != store.ScopeProject {
		return nil, errScope
	}
	if scope == store.ScopeProject && s.current.Key == "" {
		return nil, errProject
	}
	cache := map[string][]Candidate{}
	selected := make([]store.SharedGrant, 0, len(ids))
	used := map[string]bool{}
	for _, id := range ids {
		if used[id] {
			continue
		}
		used[id] = true
		if !strings.HasPrefix(id, "nc1_") || len(id) < 38 || len(id) > 96 || id[len(id)-33] != '_' {
			return nil, errSource
		}
		agent := id[4 : len(id)-33]
		if agent == "" {
			return nil, errSource
		}
		if _, ok := cache[agent]; !ok {
			page, err := s.inventory(ctx, agent)
			if err != nil {
				return nil, err
			}
			cache[agent] = page.Items
		}
		rows := cache[agent]
		i := slices.IndexFunc(rows, func(c Candidate) bool { return c.ID == id })
		if i < 0 {
			return nil, errSource
		}
		c := rows[i]
		if c.ProjectOnly && scope != store.ScopeProject || c.GlobalOnly && scope != store.ScopeGlobal {
			return nil, errScope
		}
		g, err := s.validatedGrant(ctx, c.Agent, c.Path, scope)
		if err != nil {
			return nil, err
		}
		selected = append(selected, store.SharedGrant(g))
	}
	st, err := s.writer()
	if err != nil {
		return nil, err
	}
	defer st.Close()
	if scope == store.ScopeProject {
		if err = s.writable(st, true); err != nil {
			return nil, err
		}
	}
	saved, err := st.PutNativeSelection(ctx, selected, s.current)
	if err != nil {
		return nil, safeError(err)
	}
	result := make([]Grant, 0, len(saved))
	for _, g := range saved {
		result = append(result, Grant(g))
	}
	return result, nil
}
