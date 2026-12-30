package shared

import (
	"context"

	"github.com/Zker67/pro-memory/internal/history"
	"github.com/Zker67/pro-memory/internal/nativememory"
	"github.com/Zker67/pro-memory/internal/project"
)

func (s *Service) threadReader() (*history.Reader, error) {
	scope := s.historyScope
	if scope == "" {
		scope = "project"
	}
	return history.NewPinned(s.home, s.current, scope)
}

// NativeHistoryRef is a local workbench action. A thread cannot identify
// an individual turn, even if its summary happens to quote one.
func (s *Service) NativeHistoryRef(ctx context.Context, item NativeItem) (string, error) {
	r, err := s.threadReader()
	if err != nil || item.Agent != "codex" || item.Version == "" {
		return "", errSource
	}
	g, err := s.grant(ctx, item.Grant)
	if err != nil || g.ProjectKey != item.ProjectKey || g.ProjectKey != "" && g.ProjectKey != s.current.Key {
		return "", errSource
	}
	home := nativememory.CodexThreadHome(g)
	if home == "" {
		return "", errSource
	}
	// An exact local DB read already carries its private thread key. A
	// summary may instead have been opened halfway through its body.
	in := ReadInput{Grant: item.Grant, Ref: item.Ref, Chars: 550}
	id := nativememory.CodexThreadID(g, NativeDetail{Item: item})
	if id == "" {
		doc, err := s.NativeRead(ctx, in)
		if err != nil || doc.Version != item.Version {
			return "", errSource
		}
		id = nativememory.CodexThreadID(g, doc)
	}
	link, err := r.MatchNativeThread(ctx, "codex", id)
	if err != nil || link.Ref == "" || project.RootID(nativememory.CodexHistoryHome(link.Root)) != project.RootID(home) {
		return "", errSource
	}
	// A lookup may span a refresh or a revocation on either side.
	if current, err := s.NativeRead(ctx, in); err != nil || current.Version != item.Version || nativememory.CodexThreadID(g, current) != id {
		return "", errSource
	}
	return link.Ref, nil
}

// HistoryNativeItem uses a DB key only when it belongs to the same profile
// as the granted history root. Never search unrelated files for a quoted ID.
func (s *Service) HistoryNativeItem(ctx context.Context, ref, session string) (NativeItem, error) {
	r, err := s.threadReader()
	if err != nil || ref == "" || session == "" {
		return NativeItem{}, errSource
	}
	resolved, err := r.MatchNativeThread(ctx, "codex", session)
	if err != nil || resolved.Ref != ref {
		return NativeItem{}, errSource
	}
	home := nativememory.CodexHistoryHome(resolved.Root)
	state, err := s.nativeSettings(ctx, "codex")
	if err != nil {
		return NativeItem{}, errSource
	}
	var selected Grant
	for _, g := range state.Grants {
		if !nativememory.IsGlobalDatabase(g.Agent, g.Path) || project.RootID(nativememory.CodexThreadHome(g)) != project.RootID(home) {
			continue
		}
		if selected.ID != "" {
			return NativeItem{}, errSource
		}
		selected = g
	}
	if selected.ID == "" {
		return NativeItem{}, errSource
	}
	doc, err := s.NativeRead(ctx, ReadInput{Grant: selected.ID, Ref: nativememory.CodexThreadRef(selected, session), Chars: 1})
	if err != nil {
		return NativeItem{}, errSource
	}
	if live, err := r.MatchNativeThread(ctx, "codex", session); err != nil || live != resolved {
		return NativeItem{}, errSource
	}
	return doc.Item, nil
}
