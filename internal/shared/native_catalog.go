package shared

import (
	"cmp"
	"context"
	"errors"
	"os"
	"slices"
	"strings"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/nativememory"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

// AutomaticSource distinguishes a reproducible local source ID from a user's
// custom entry. Neither an ID nor a stored write flag alone grants access.
func AutomaticSource(id string) bool { return strings.HasPrefix(id, "na1_") }

// A fresh catalog is scoped to one request. It holds metadata only. Automatic
// entries that were pinned as evidence must still be discoverable today.
type nativeCatalog struct {
	Settings
	custom     map[string]Grant
	pinned     map[string]Grant
	hidden     map[string]bool
	removed    map[string]Grant
	restricted map[string]bool
	epochs     map[string]string
	projects   []store.ProjectRecord
	hints      nativememory.DiscoveryInput
}

// A custom selection overrides recognition at that same location, including
// a more restrictive project selection for an otherwise personal file.
func sourceLocation(g Grant) string {
	return project.RootID(g.Path)
}

func (s *Service) catalog(ctx context.Context, agent string, inventory bool) (Settings, DiscoveryPage, error) {
	var page DiscoveryPage
	scope, err := s.nativeRange("")
	if err != nil {
		return Settings{}, page, err
	}
	cfg, err := config.Load(s.home)
	if err != nil {
		return Settings{}, page, errStore
	}
	if inventory && !cfg.Service.Enabled {
		return Settings{}, page, errDisabled
	}
	c := nativeCatalog{
		Settings: Settings{Grants: []Grant{}},
		custom:   map[string]Grant{},
		pinned:   map[string]Grant{},
		hidden:   map[string]bool{},
		removed:  map[string]Grant{},
		hints: nativememory.DiscoveryInput{
			Home: s.discoveryHome, Agent: agent, ProjectRoot: s.current.Root, AutoOnly: !inventory, LocationsOnly: !inventory,
			Roots: cfg.Collector.Roots, ExtraRoots: cfg.Collector.ExtraRoots,
		},
	}
	if err := c.load(ctx, s, scope, cfg); err != nil {
		return Settings{}, page, err
	}
	if cfg.Service.Enabled {
		if err := c.scan(ctx, s, s.current, inventory, &page); err != nil {
			return Settings{}, page, err
		}
		if scope != "project" {
			if err := c.otherProjects(ctx, s, scope); err != nil {
				return Settings{}, page, err
			}
		}
	}
	// An automatic write setting can outlive an unplugged client. Keep
	// revocation available locally without exposing it to search or tools.
	for _, g := range c.pinned {
		if g.Writable {
			c.Disconnected = append(c.Disconnected, g)
		}
	}
	slices.SortFunc(c.Disconnected, func(a, b Grant) int { return cmp.Compare(a.ID, b.ID) })
	slices.SortStableFunc(c.Grants, func(a, b Grant) int {
		if d := cmp.Compare(a.Agent, b.Agent); d != 0 {
			return d
		}
		order := func(key string) int {
			if key == s.current.Key {
				return 0
			}
			if key == "" {
				return 1
			}
			return 2
		}
		if d := cmp.Compare(order(a.ProjectKey), order(b.ProjectKey)); d != 0 {
			return d
		}
		return cmp.Compare(a.ID, b.ID)
	})
	page.Total = len(page.Items)
	return c.Settings, page, ctx.Err()
}

func (c *nativeCatalog) load(ctx context.Context, s *Service, scope string, cfg config.Config) error {
	st, err := s.reader()
	if err != nil || st == nil {
		return err
	}
	defer st.Close()
	enabled, saved, err := st.NativeSettings(ctx, s.current.Key, scope)
	if err != nil {
		return safeError(err)
	}
	c.Enabled = enabled
	for _, g := range saved {
		matches := c.hints.Agent == "" || c.hints.Agent == g.Agent
		if AutomaticSource(g.ID) {
			if matches {
				c.pinned[g.ID] = Grant(g)
			}
		} else {
			if matches {
				c.Grants = append(c.Grants, Grant(g))
			}
			loc := sourceLocation(Grant(g))
			if _, ok := c.custom[loc]; !ok {
				c.custom[loc] = Grant(g)
			}
		}
	}
	c.restricted, err = st.NativeProjectSelections(ctx)
	if err != nil {
		return safeError(err)
	}
	hidden, epochs, err := st.NativeVisibility(ctx)
	if err != nil {
		return safeError(err)
	}
	c.epochs = epochs
	for _, g := range hidden {
		c.hidden[store.NativeSourceKey(g)] = true
		if g.ProjectKey != "" && !AutomaticSource(g.ID) {
			c.restricted[sourceLocation(Grant(g))] = true
		}
		if g.ProjectKey == "" || g.ProjectKey == s.current.Key {
			loc := sourceLocation(Grant(g))
			c.hidden[loc] = true
			if AutomaticSource(g.ID) {
				c.Hidden = append(c.Hidden, Grant(g))
			} else {
				c.removed[loc] = Grant(g)
			}
		}
	}
	c.projects, err = st.HistoryProjects(ctx)
	if err != nil {
		return safeError(err)
	}
	for _, p := range c.projects {
		if p.Key == s.current.Key && (!activeNativeProject(p) || project.RootID(p.Root) != project.RootID(s.current.Root)) {
			c.hints.ProjectRoot = ""
		}
	}
	if cfg.Service.Enabled && (scope != "project" || c.hints.ProjectRoot != "") && (c.hints.Agent == "" || c.hints.Agent == "claude") {
		roots := cfg.Collector.ActiveRoots()
		claude := []string{roots["claude"]}
		for id, root := range roots {
			if id != "claude" && config.SourceBase(id) == "claude" {
				claude = append(claude, root)
			}
		}
		if claude[0] != "" || len(claude) > 1 {
			c.hints.ProjectBindings, err = st.NativeProjectBindingsForDiscovery(ctx, claude)
			if err != nil {
				return safeError(err)
			}
		}
	}
	return ctx.Err()
}

func activeNativeProject(p store.ProjectRecord) bool {
	return p.Status == project.StatusActive && (p.Role == project.RoleProject || p.Role == project.RoleHub) && p.Root != "" && project.FromRoot(p.Root).Key == p.Key
}

func (c *nativeCatalog) otherProjects(ctx context.Context, s *Service, scope string) error {
	var realm string
	if scope == "realm" {
		i := slices.IndexFunc(c.projects, func(p store.ProjectRecord) bool { return p.Key == s.current.Key && activeNativeProject(p) })
		if i < 0 || c.hints.ProjectRoot == "" {
			return nil
		}
		realm = c.projects[i].Realm
	}
	for _, p := range c.projects {
		if err := ctx.Err(); err != nil {
			return err
		}
		if p.Key == s.current.Key || !activeNativeProject(p) || scope == "realm" && !store.AllowsCrossProjectRealm(realm, p.Realm) {
			continue
		}
		if info, err := os.Stat(p.Root); err != nil || !info.IsDir() || project.Resolve(p.Root).Key != p.Key {
			continue
		}
		if err := c.scan(ctx, s, p.Identity(), false, nil); err != nil {
			return err
		}
	}
	return nil
}

func (c *nativeCatalog) scan(ctx context.Context, s *Service, owner project.Identity, inventory bool, page *DiscoveryPage) error {
	hints := c.hints
	if owner.Key != s.current.Key {
		hints.ProjectRoot, hints.ProjectOnly = owner.Root, true
	}
	sources, err := nativememory.Discover(ctx, hints)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if inventory {
			return err
		}
		// An unavailable profile must not disable explicitly selected files.
		return nil
	}
	if page != nil {
		page.Skipped += sources.Skipped
	}
	for _, src := range sources.Items {
		if err := ctx.Err(); err != nil {
			return err
		}
		g := Grant{Agent: src.Agent, Path: src.Path}
		if src.ProjectOnly {
			if hints.ProjectRoot == "" && !inventory {
				continue
			}
			g.ProjectKey = owner.Key
		}
		if _, err = s.grantPath(g); err != nil {
			if page != nil {
				page.Skipped++
			}
			continue
		}
		key := store.NativeSourceKey(store.SharedGrant(g))
		loc := sourceLocation(g)
		hidden := c.hidden[key] || c.hidden[loc]
		manual := src.ManualOnly || src.ProjectOnly && hints.ProjectRoot == ""
		if g.ProjectKey == "" && c.restricted[loc] && !hidden {
			if _, ok := c.custom[loc]; !ok {
				manual = true
			}
		}
		if gone, ok := c.removed[loc]; ok && !manual {
			c.Hidden = append(c.Hidden, gone)
			delete(c.removed, loc)
		}
		if chosen, ok := c.custom[loc]; ok {
			g = chosen
		} else if !hidden && !manual {
			g.ID = store.NativeSourceID(store.SharedGrant(g), c.epochs[key])
			if pinned, ok := c.pinned[g.ID]; ok {
				g = pinned
				delete(c.pinned, g.ID)
			}
			c.Grants = append(c.Grants, g)
		}
		if inventory {
			page.Items = append(page.Items, Candidate{
				ID: candidateID(src.Agent, src.Path, s.current.Key), Agent: src.Agent, Path: src.Path, Label: src.Label, Kind: src.Kind,
				ProjectOnly: src.ProjectOnly, GlobalOnly: nativememory.IsGlobalDatabase(src.Agent, src.Path), Count: src.Count,
				Grant: g.ID, ManualOnly: manual, Hidden: hidden,
			})
		}
	}
	return nil
}

// Only an explicit write or citation needs a durable identity. Opening a
// library, listing, searching and reading never create or update the store.
func (s *Service) pinSource(ctx context.Context, st *store.Store, id string) error {
	if !AutomaticSource(id) {
		return nil
	}
	g, err := s.WithNativeScope("project").grant(ctx, id)
	if err != nil {
		return err
	}
	if g.ProjectKey != "" {
		if err = s.writable(st, true); err != nil {
			return err
		}
	}
	if _, err = st.PinNativeSource(ctx, store.SharedGrant(g), s.current); err != nil {
		if errors.Is(err, store.ErrSharedUnavailable) {
			return errSource
		}
		return safeError(err)
	}
	return nil
}
