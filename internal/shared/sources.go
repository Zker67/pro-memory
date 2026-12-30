package shared

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"github.com/Zker67/pro-memory/internal/nativememory"
	"github.com/Zker67/pro-memory/internal/store"
)

// Settings is the trusted local view. NativeSources exposes only source IDs and metadata.
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	return s.nativeSettings(ctx, "")
}

func (s *Service) nativeSettings(ctx context.Context, agent string) (Settings, error) {
	state, _, err := s.catalog(ctx, agent, false)
	return state, err
}

func (s *Service) Enable(ctx context.Context, enabled bool) error {
	if enabled {
		if _, err := s.config(); err != nil {
			return err
		}
	}
	st, err := s.writer()
	if err != nil {
		return err
	}
	defer st.Close()
	if enabled && s.current.Key != "" {
		if err = s.writable(st, true); err != nil {
			return err
		}
	}
	return safeError(st.SetSharedEnabled(ctx, enabled))
}

func (s *Service) validatedGrant(ctx context.Context, agent, path, scope string) (Grant, error) {
	g := Grant{ID: uuid.NewString(), Agent: agent, Path: path}
	switch scope {
	case "", store.ScopeProject:
		if s.current.Key == "" {
			return Grant{}, errProject
		}
		g.ProjectKey = s.current.Key
	case store.ScopeGlobal:
	default:
		return Grant{}, errScope
	}
	path, err := s.grantPath(g)
	if err != nil {
		return Grant{}, err
	}
	g.Path = path
	if agent == "codex" || agent == "grok" {
		cfg, err := s.config()
		if err != nil {
			return Grant{}, err
		}
		if !currentStorage(ctx, g, s.nativeHints(agent, cfg)) {
			return Grant{}, errSource
		}
	}
	return nativememory.Validate(g)
}

func (s *Service) Grant(ctx context.Context, agent, path, scope string) (Grant, error) {
	g, err := s.validatedGrant(ctx, agent, path, scope)
	if err != nil {
		return Grant{}, err
	}
	st, err := s.writer()
	if err != nil {
		return Grant{}, err
	}
	defer st.Close()
	if g.ProjectKey != "" {
		if err = s.writable(st, true); err != nil {
			return Grant{}, err
		}
	}
	saved, err := st.PutNativeSelection(ctx, []store.SharedGrant{store.SharedGrant(g)}, s.current)
	if err != nil {
		return Grant{}, safeError(err)
	}
	return Grant(saved[0]), nil
}

func (s *Service) Revoke(ctx context.Context, id string) error {
	g, err := s.WithNativeScope("project").managedGrant(ctx, id)
	if err != nil {
		return err
	}
	st, err := s.writer()
	if err != nil {
		return err
	}
	defer st.Close()
	if g.ProjectKey != "" {
		if err = s.writable(st, true); err != nil {
			return err
		}
	}
	return safeError(st.HideNativeSource(ctx, store.SharedGrant(g), s.current))
}

// RestoreSource only restores visibility. A later edit still requires a new
// preview and a fresh reference. No previous write capability is restored.
func (s *Service) RestoreSource(ctx context.Context, id string) error {
	if _, err := s.config(); err != nil {
		return err
	}
	if !AutomaticSource(id) {
		// A custom selection may have narrowed a personal location to a
		// single project. Keep its scope and issue a new read-only ID.
		state, err := s.WithNativeScope("project").Settings(ctx)
		if err != nil {
			return err
		}
		for _, g := range state.Hidden {
			if g.ID != id {
				continue
			}
			scope := store.ScopeGlobal
			if g.ProjectKey != "" {
				scope = store.ScopeProject
			}
			_, err = s.Grant(ctx, g.Agent, g.Path, scope)
			return err
		}
		return errSource
	}
	st, err := s.writer()
	if err != nil {
		return err
	}
	defer st.Close()
	return safeError(st.RestoreNativeSource(ctx, id, s.current))
}

func (s *Service) Sources(ctx context.Context) (SourcePage, error) {
	return s.NativeSources(ctx, SourceInput{})
}

func (s *Service) NativeSources(ctx context.Context, in SourceInput) (SourcePage, error) {
	scope, err := s.nativeRange(in.Scope)
	if err != nil {
		return SourcePage{}, err
	}
	s = s.WithNativeScope(scope)
	out := SourcePage{Items: []Source{}}
	if _, err := s.config(); err != nil {
		return out, err
	}
	if err := checkAgent(in.Agent); err != nil {
		return out, err
	}
	state, err := s.nativeSettings(ctx, in.Agent)
	if err != nil {
		return out, err
	}
	out.CodexStatus, out.GrokStatus = state.CodexStatus, state.GrokStatus
	out.DiscoveryIncomplete = state.DiscoveryIncomplete
	for _, g := range state.Grants {
		out.Items = append(out.Items, Source{ID: g.ID, Agent: g.Agent, ProjectKey: g.ProjectKey, Writable: g.Writable, Automatic: AutomaticSource(g.ID)})
	}
	return out, nil
}

// Stored entries can be revoked even while a client is offline. They are not
// by themselves evidence that an automatic location is still valid for reads.
func (s *Service) storedSettings(ctx context.Context) (Settings, error) {
	scope, err := s.nativeRange("")
	if err != nil {
		return Settings{}, err
	}
	st, err := s.reader()
	if err != nil || st == nil {
		return Settings{}, err
	}
	defer st.Close()
	enabled, rows, err := st.NativeSettings(ctx, s.current.Key, scope)
	if err != nil {
		return Settings{}, safeError(err)
	}
	state := Settings{Enabled: enabled}
	for _, row := range rows {
		state.Grants = append(state.Grants, Grant(row))
	}
	return state, nil
}

func lookupGrant(state Settings, id string, err error) (Grant, error) {
	if err != nil {
		return Grant{}, err
	}
	for _, g := range state.Grants {
		if g.ID == id {
			return g, nil
		}
	}
	return Grant{}, errSource
}

func (s *Service) grant(ctx context.Context, id string) (Grant, error) {
	cfg, err := s.config()
	if err != nil {
		return Grant{}, err
	}
	if !AutomaticSource(id) {
		state, err := s.storedSettings(ctx)
		g, err := lookupGrant(state, id, err)
		if err == nil && (g.Agent == "codex" || g.Agent == "grok") && !currentStorage(ctx, g, s.nativeHints(g.Agent, cfg)) {
			return Grant{}, errSource
		}
		return g, err
	}
	// The client portion is a performance hint only. Accept only an exact
	// match against an ID recomputed for the live path, owner and generation.
	i := strings.LastIndexByte(id, '_')
	if i <= 4 || len(id)-i != 33 || checkAgent(id[4:i]) != nil {
		return Grant{}, errSource
	}
	state, err := s.nativeSettings(ctx, id[4:i])
	return lookupGrant(state, id, err)
}

func (s *Service) managedGrant(ctx context.Context, id string) (Grant, error) {
	state, err := s.storedSettings(ctx)
	g, err := lookupGrant(state, id, err)
	if err == errSource && AutomaticSource(id) {
		return s.grant(ctx, id)
	}
	return g, err
}

// Recheck after I/O so a revoke during a slow document search takes effect
// before the results reach a long-lived client.
func (s *Service) NativeRead(ctx context.Context, in ReadInput) (NativeDetail, error) {
	scope, err := s.nativeRange(in.Scope)
	if err != nil {
		return NativeDetail{}, err
	}
	s = s.WithNativeScope(scope)
	g, err := s.grant(ctx, in.Grant)
	if err != nil {
		return NativeDetail{}, err
	}
	d, err := nativememory.Read(ctx, g, in.Ref, in.CharOffset, in.Chars)
	if err != nil {
		return NativeDetail{}, err
	}
	if live, err := s.grant(ctx, g.ID); err != nil || live != g {
		return NativeDetail{}, errSource
	}
	s.editFlags(g, &d.Item)
	return d, nil
}
