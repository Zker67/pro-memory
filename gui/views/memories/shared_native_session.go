package memories

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/pkg/app"
)

// The reader can be replaced while either lookup is running. An opaque
// history ref is only a navigation hint, never a permanent permission.
func (w *sharedScope) nativeSessionButton(g app.SharedGrant, doc app.SharedNativeDetail) {
	if doc.Version == "" || g.ProjectKey != "" && g.ProjectKey != w.key || w.key == "" && w.libraryScope != "all" {
		return
	}
	search := func() {
		// A text search is an explicit fallback, never evidence of a link.
		// Keep the same client and scope, even when there are no matches.
		if w.nativeUI == nil || w.tab.Peek() != sharedNative {
			return
		}
		term := strings.TrimSpace(w.nativeUI.query.Peek())
		if term == "" {
			return
		}
		kit.IconButton("Search", "在会话中搜索当前关键词", func() {
			q := findDefaults(term)
			q.Source, q.Agent, q.Scope = "history", g.Agent, w.libraryScope
			w.findState = q
			w.findQuery.Set(term)
			w.pendingFind = nil
			w.findSelection = app.SharedFindHit{}
			w.selectTab(sharedFind)
		}, kit.ButtonOptions{Small: true, Variant: kit.Ghost})
	}
	if g.Agent != "codex" || !strings.EqualFold(filepath.Ext(g.Path), ".sqlite") && doc.Kind != "summary" {
		search()
		return
	}
	api := w.api.WithHistoryScope(w.libraryScope)
	ctx, cancel := context.WithCancel(context.Background())
	ui.OnCleanup(cancel)
	ref := ui.NewSignal("")
	checked := ui.NewSignal(false)
	pending := ui.NewSignal(false)
	lookup := func() (string, error) { return api.NativeHistoryRef(ctx, doc.Item) }
	kit.Async(w.c, lookup, func(value string, err error) {
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			ref.Set(value)
		}
		checked.Set(true)
	})
	ui.Show(func() bool { return checked.Get() && ref.Get() == "" }, search)
	ui.Show(func() bool { return ref.Get() != "" }, func() {
		kit.IconButton("History", "查看原会话", func() {
			pending.Set(true)
			kit.Async(w.c, lookup, func(value string, err error) {
				if ctx.Err() != nil {
					return
				}
				pending.Set(false)
				if err != nil || value != ref.Peek() {
					ref.Set("")
					kit.Note(w.c, "来源已变化，无法定位原会话")
					return
				}
				if w.tab.Peek() == sharedFind {
					w.openMessage(value, 0, 0)
					return
				}
				project := w.key
				if project == "" {
					project = app.GlobalKey
				}
				w.m.Navigate(model.Target{Page: model.PageHistory, View: "from-native", Project: project, Item: value})
			})
		}, kit.ButtonOptions{Small: true, Variant: kit.Ghost}).Disabled(pending.Get)
	})
}
