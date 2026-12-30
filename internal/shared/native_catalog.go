package shared

import (
	"cmp"
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"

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

func (s *Service) nativeHints(agent string, cfg config.Config) nativememory.DiscoveryInput {
	in := nativememory.DiscoveryInput{
		Home: s.discoveryHome, Agent: agent, ProjectRoot: s.current.Root,
		Roots: cfg.Collector.Roots, ExtraRoots: cfg.Collector.ExtraRoots, CurrentOnly: true,
	}
	if cfg.Service.Enabled && (agent == "" || agent == "codex") {
		if root := cfg.Collector.ActiveRoots()["codex"]; root != "" {
			in.CodexHistoryRoots = []string{root}
		}
	}
	return in
}

func currentStorage(ctx context.Context, g Grant, hints nativememory.DiscoveryInput) bool {
	return nativememory.CurrentCodexGrant(ctx, g, hints) && nativememory.CurrentGrokGrant(g, hints)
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
		hints:    s.nativeHints(agent, cfg),
	}
	c.hints.AutoOnly, c.hints.LocationsOnly = !inventory, !inventory
	st, err := s.reader()
	if err != nil {
		return Settings{}, page, err
	}
	if st != nil {
		defer st.Close()
		if err := c.load(ctx, s, scope, cfg, st); err != nil {
			return Settings{}, page, err
		}
	}
	if cfg.Service.Enabled {
		here := nativeProbe{owner: s.current, hints: c.hints}
		here.run(ctx)
		if err := c.collect(ctx, s, here, inventory, &page); err != nil {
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

func (c *nativeCatalog) load(ctx context.Context, s *Service, scope string, cfg config.Config, st *store.Store) error {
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
				if currentStorage(ctx, Grant(g), c.hints) {
					c.Grants = append(c.Grants, Grant(g))
				} else {
					c.Disconnected = append(c.Disconnected, Grant(g))
				}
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
			// A lazy, request-scoped result shared only among this pass's
			// project probes. Delivery always verifies against a fresh pass.
			c.hints.LoadProjectBindings = sync.OnceValues(func() (map[string]string, error) {
				owners, err := st.NativeProjectBindingsForDiscovery(ctx, claude)
				if err != nil {
					return nil, errStore
				}
				return owners, nil
			})
		}
	}
	return ctx.Err()
}

func activeNativeProject(p store.ProjectRecord) bool {
	return p.Status == project.StatusActive && (p.Role == project.RoleProject || p.Role == project.RoleHub) && p.Root != "" && project.FromRoot(p.Root).Key == p.Key
}

// Metadata for one registered workspace. Never retained across requests.
type nativeProbe struct {
	owner   project.Identity
	hints   nativememory.DiscoveryInput
	sources nativememory.DiscoveryPage
	err     error
}

func (p *nativeProbe) run(ctx context.Context) {
	p.sources, p.err = nativememory.Discover(ctx, p.hints)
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
	// Probe a bounded number of independent project roots concurrently.
	// Apply in registry order on the caller: visibility, custom sources and
	// pinned permissions are intentionally not shared with the workers.
	for batch := range slices.Chunk(c.projects, 4) {
		if err := ctx.Err(); err != nil {
			return err
		}
		probes := make([]nativeProbe, len(batch))
		var wg sync.WaitGroup
		for i, p := range batch {
			if p.Key == s.current.Key || !activeNativeProject(p) || scope == "realm" && !store.AllowsCrossProjectRealm(realm, p.Realm) {
				continue
			}
			probe := &probes[i]
			probe.owner, probe.hints = p.Identity(), c.hints
			probe.hints.ProjectRoot, probe.hints.ProjectOnly = p.Root, true
			wg.Go(func() {
				if info, err := os.Stat(p.Root); err == nil && info.IsDir() && project.Resolve(p.Root).Key == p.Key {
					probe.run(ctx)
				} else {
					probe.err = errProject
				}
			})
		}
		wg.Wait()
		for _, probe := range probes {
			if err := c.collect(ctx, s, probe, false, nil); err != nil {
				return err
			}
		}
	}
	return ctx.Err()
}

func (c *nativeCatalog) collect(ctx context.Context, s *Service, p nativeProbe, inventory bool, page *DiscoveryPage) error {
	owner, hints, sources, err := p.owner, p.hints, p.sources, p.err
	// A partial scan does not imply an empty library. No path or count of
	// inaccessible candidates is exposed to tools.
	if err != nil || sources.Skipped > 0 {
		c.DiscoveryIncomplete = true
	}
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if inventory || errors.Is(err, errStore) {
			return err
		}
		// An unavailable profile must not disable explicitly selected files.
		return nil
	}
	if page != nil {
		c.CodexStatus, c.GrokStatus = sources.CodexStatus, sources.GrokStatus
		page.CodexStatus, page.GrokStatus = sources.CodexStatus, sources.GrokStatus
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
