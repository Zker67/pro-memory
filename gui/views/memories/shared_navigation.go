package memories

import (
	"context"
	"errors"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

// A trip to the transcript keeps only navigation choices and stable references.
// On return we re-open the exact workspace and query the service again.
type searchPosition struct {
	key, root     string
	findState     app.SharedFindInput
	findSelection app.SharedFindHit
	findGrouped   bool
}

func (w *sharedScope) openMessage(session string, message int64, charOffset int) {
	t := model.Target{Page: model.PageHistory, Item: session, MessageID: message, CharOffset: charOffset}
	if w.tab.Peek() == sharedFind {
		w.bookmark = w.searchPosition
		t.View = "from-unified"
	}
	w.m.Navigate(t)
}

func (p *page) openShared(t model.Target) {
	p.drawer.Set(false)
	if p.sharedOpen.Peek() {
		p.panel.route(t)
		return
	}
	owner := p.addScope()
	if owner == app.GlobalKey {
		owner = ""
	}
	w := &sharedPanel{
		page: p, alive: true, owner: ui.NewSignal(owner), tab: ui.NewSignal(sharedActive),
		findQuery: ui.NewSignal(""), findRequest: ui.NewSignal(0), focusFind: ui.NewSignal(0),
		trace: ui.NewSignal(app.SharedTraceInput{}), refresh: ui.NewSignal(0),
		busy: ui.NewSignal(false), factsOpen: ui.NewSignal(false),
	}
	if t.View == "resume-unified" && p.bookmark != nil {
		w.owner.Set(p.bookmark.key)
		w.findQuery.Set(p.bookmark.findState.Query)
	} else {
		p.bookmark = nil
	}
	if t.View == "native" && t.Project == "" && p.nativeBookmark != nil && p.nativeBookmark.home == owner {
		w.owner.Set(p.nativeBookmark.key)
	}
	if t.View == "native" && p.librarySearch != nil && t.Find == nil {
		key := w.owner.Peek()
		if t.Project != "" {
			key = t.Project
		}
		if key == app.GlobalKey {
			key = ""
		}
		pr := resolveWorkspace(p.m, key)
		if !pr.missing && pr.Key == p.librarySearch.key && pr.Root == p.librarySearch.root {
			p.bookmark = p.librarySearch
			w.findQuery.Set(p.librarySearch.findState.Query)
		}
	}
	p.panel = w
	w.route(t)
	p.sharedOpen.Set(true)
}

func (w *sharedPanel) route(t model.Target) {
	if w.busy.Peek() {
		return
	}
	if t.Project != "" {
		owner := t.Project
		if owner == app.GlobalKey {
			owner = ""
		}
		w.owner.Set(owner)
	}
	w.pendingFind = t.Find
	switch t.View {
	case "native":
		w.nativeTarget, w.fromSession = t.Native, t.Item
		w.selectTab(sharedNative)
	case "unified", "resume-unified":
		if t.Query != "" || t.Find != nil {
			w.findQuery.Set(t.Query)
			w.findRequest.Update(func(seq int) int { return seq + 1 })
		} else {
			w.focusFind.Update(func(seq int) int { return seq + 1 })
		}
		w.selectTab(sharedFind)
	case "history-evidence":
		w.trace.Set(app.SharedTraceInput{Session: t.Item, MessageID: t.MessageID})
	case "fact-evidence":
		w.trace.Set(app.SharedTraceInput{ID: t.Item})
	default:
		w.selectTab(sharedActive)
	}
}

func (w *sharedPanel) selectTab(tab int) {
	w.trace.Set(app.SharedTraceInput{})
	w.factsOpen.Set(false)
	w.tab.Set(tab)
}

func (w *sharedPanel) back() {
	if w.busy.Peek() {
		return
	}
	if w.tab.Peek() == sharedNative && w.nativeBack != nil && w.nativeBack() {
		return
	}
	if w.reader != nil {
		w.reader.close()
		return
	}
	if w.trace.Peek() != (app.SharedTraceInput{}) && (w.tab.Peek() == sharedFind || w.factsOpen.Peek()) {
		w.trace.Set(app.SharedTraceInput{})
		return
	}
	if w.factsOpen.Peek() {
		w.factsOpen.Set(false)
		return
	}
	if w.tab.Peek() != sharedNative {
		w.sharedOpen.Set(false)
	}
}

// Only changes of identity should rebuild the active search and reader.
// Background updates also change project counters and timestamps.
type SearchWorkspace struct {
	Key, Root, Name string
	missing         bool
}

// CurrentWorkspace follows the same project choice as opening the library.
// The library has its own switcher, independent of the main memory list.
func CurrentWorkspace(m *model.Model) SearchWorkspace {
	key := m.LibraryProject.Get()
	if key == "" {
		_, key = m.SavedView(pageKey)
		if key == "" {
			key = m.Scope.Get()
		}
	}
	return resolveWorkspace(m, key)
}

func resolveWorkspace(m *model.Model, key string) SearchWorkspace {
	if key == "" || key == app.GlobalKey {
		return SearchWorkspace{}
	}
	for _, pr := range m.Projects.Get() {
		if pr.Key == key && canShare(pr) {
			return SearchWorkspace{Key: pr.Key, Root: pr.Root, Name: pr.Name}
		}
	}
	return SearchWorkspace{Key: key, Name: "项目不可用", missing: true}
}

func (pr SearchWorkspace) Open(svc *app.Service) (*app.SharedMemory, error) {
	if pr.missing {
		return nil, errors.New("原项目已不可用，请重新选择项目")
	}
	api, err := svc.Shared(pr.Root)
	if err != nil {
		return nil, err
	}
	if api.ProjectKey() != pr.Key {
		return nil, errors.New("项目目录已变更，请重新登记后再查看")
	}
	return api, nil
}

func (w *sharedPanel) view() {
	ui.OnCleanup(func() {
		w.alive = false
		w.m.MemoryView.Set("")
		w.m.LibraryProject.Set("")
		w.panel = nil
	})
	ui.Watch(w.tab.Get, func(i, _ int) {
		selected := "shared"
		switch i {
		case sharedNative:
			selected = "native"
		case sharedFind:
			selected = "unified"
		}
		w.m.MemoryView.Set(selected)
	})
	ui.Watch(w.owner.Get, func(key, _ string) {
		if key == "" {
			key = app.GlobalKey
		}
		w.m.LibraryProject.Set(key)
	})
	project := ui.NewMemo(func() SearchWorkspace { return resolveWorkspace(w.m, w.owner.Get()) })
	ui.Column().Label("共享记忆").Style(kit.Fill, s.Width(s.Fill)).Children(func() {
		ui.Show(func() bool { return w.tab.Get() != sharedNative || project.Get().missing }, func() {
			w.toolbar(project.Get)
			ui.Box().Style(kit.Divider)
		})
		ui.DynamicOn(project.Get, w.workspace)
	})
}

func (w *sharedPanel) workspace(pr SearchWorkspace) {
	if pr.missing {
		kit.EmptyState("Folder", "原项目已不可用，请重新选择项目", nil)
		return
	}
	pos := &searchPosition{key: pr.Key, root: pr.Root}
	if prev := w.bookmark; prev != nil {
		w.bookmark = nil
		if prev.key != pr.Key || prev.root != pr.Root {
			kit.EmptyState("Folder", "原项目已不可用，请重新选择项目", nil)
			return
		}
		pos = prev
	}
	svc := w.m.Svc
	w.librarySearch = pos
	initial := ""
	if nav := w.nativeBookmark; nav != nil && nav.key == pr.Key && nav.root == pr.Root {
		initial = nav.agent
	}
	if t := w.nativeTarget; t != nil {
		initial = t.Agent
	}
	agent := ui.NewSignal(initial)
	var last *sharedScope
	sharedLoad(w.refresh.Get, func(_ context.Context, _ int) (*app.SharedMemory, error) {
		return pr.Open(svc)
	}, func(api *app.SharedMemory) {
		scope := &sharedScope{sharedPanel: w, key: pr.Key, name: pr.Name, root: pr.Root, searchPosition: pos, api: api, agent: agent}
		if last == nil && w.nativeBookmark != nil && w.nativeBookmark.key == pr.Key && w.nativeBookmark.root == pr.Root {
			scope.nativeView = w.nativeBookmark
			scope.libraryScope = scope.nativeView.scope
		}
		if last != nil {
			scope.nativeView, scope.libraryScope = last.nativeView, last.libraryScope
			if scope.nativeView != nil {
				scope.nativeView.generation++
			}
		}
		last = scope
		ui.DynamicOn(w.trace.Get, func(in app.SharedTraceInput) {
			if in.ID != "" || in.Session != "" {
				scope.showTrace(in)
				return
			}
			ui.DynamicOn(w.tab.Get, func(tab int) {
				switch tab {
				case sharedActive:
					ui.Show(w.factsOpen.Get, scope.facts, scope.profile)
				case sharedFind:
					ui.DynamicOn(w.findRequest.Get, func(_ int) { scope.find() })
				case sharedNative:
					scope.originals()
				case sharedReview:
					scope.proposals()
				case sharedGrants:
					scope.manageSources()
				}
			})
		})
	})
}

func (w *sharedPanel) toolbar(project func() SearchWorkspace) {
	tabs := []struct {
		index       int
		title, icon string
	}{
		{sharedActive, "全局记忆", "Globe"}, {sharedReview, "建议审核", "ListChecks"}, {sharedGrants, "管理来源", "FolderOpen"},
	}
	ui.Row().Style(kit.Line, s.NoShrink(true), s.Padding(9, 14), s.Gap(5)).Children(func() {
		kit.Button("返回记忆", func() { w.sharedOpen.Set(false) }, kit.ButtonOptions{Icon: "Undo2", Variant: kit.Ghost}).Disabled(w.busy.Get)
		kit.Button(func() string {
			if pr := project(); pr.Key != "" {
				maxChars := 20
				if w.c.Size().Get().Width < 1120 {
					maxChars = 9
				}
				return shortShared(pr.Name, maxChars)
			}
			return "仅全局"
		}, nil, kit.ButtonOptions{Icon: "Folder", Tip: "切换当前项目"}).Disabled(w.busy.Get).PopoverMenuButton(func(menu *ui.Menu) {
			current := ui.Untrack(project).Key
			choose := func(key string) {
				if current == key {
					return
				}
				w.bookmark = nil
				w.trace.Set(app.SharedTraceInput{})
				w.owner.Set(key)
			}
			menu.Item("仅全局").Radio(current == "").OnClick(func() { choose("") })
			for _, pr := range w.m.Projects.Peek() {
				if canShare(pr) {
					menu.Item(pr.Name + "  ·  " + pr.Root).Radio(pr.Key == current).OnClick(func() { choose(pr.Key) })
				}
			}
		})
		kit.IconButton("RefreshCw", "刷新共享记忆", w.reload).Disabled(w.busy.Get)
		ui.Box().Style(kit.Fill)
		for _, t := range tabs {
			on := func() bool { return w.tab.Get() == t.index && w.trace.Get() == (app.SharedTraceInput{}) }
			kit.Button(t.title, func() { w.selectTab(t.index) }, kit.ButtonOptions{Icon: t.icon, Variant: kit.Ghost}).
				Checked(on).Style(s.When(on, s.Background(theme.Selected), s.TextColor(theme.OnSelected), s.FontWeight(s.Semibold))).Disabled(w.busy.Get)
		}
	})
}
