package memories

import (
	"context"
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

func (w *sharedScope) withNativeScope(scope string) *sharedScope {
	child := *w
	child.api = w.api.WithNativeScope(scope)
	child.libraryScope = scope
	return &child
}

const discoveryLimit = 30

// Settings is the browser's only source of truth. The full catalog, including
// locations with ambiguous project ownership, is only requested on demand.
func (w *sharedScope) originals() {
	if w.libraryScope == "" {
		w.libraryScope = "project"
	}
	if w.nativeView == nil {
		home := w.addScope()
		if home == app.GlobalKey {
			home = ""
		}
		w.nativeView = &nativeViewState{key: w.key, root: w.root, home: home, positions: make(map[string]*nativePosition)}
	}
	w.nativeBookmark = w.nativeView
	v := w.nativeView
	scope := ui.NewSignal(w.libraryScope)
	mode := ui.NewSignal("")
	var board *nativeWorkbench
	w.nativeBack = func() bool {
		if mode.Peek() != "" {
			mode.Set("")
			return true
		}
		if board != nil && board.drawer.Peek() {
			board.drawer.Set(false)
			return true
		}
		return false
	}
	ui.OnCleanup(func() { w.nativeBack = nil })
	ui.DynamicOn(mode.Get, func(name string) {
		back := func() { mode.Set("") }
		switch name {
		case "discover":
			w.discovery(func(item app.SharedCandidate) {
				v.filter = ""
				w.agent.Set(item.Agent)
				w.resumeNative = app.SharedNativeInput{Agent: item.Agent, Grant: item.Grant}
				back()
			}, back)
		case "add":
			ui.ScrollView().Style(kit.Fill, s.Padding(16, 20, 20), s.Gap(12)).Children(func() {
				kit.LinkButton("Undo2", "返回原生记忆", back)
				for _, cl := range app.ListMemoryClients() {
					if cl.Agent == w.agent.Peek() {
						w.grantForm(cl)
						break
					}
				}
			})
		default:
			sharedLoad(scope.Get, func(ctx context.Context, key string) (app.SharedSettings, error) {
				return w.api.WithNativeScope(key).Settings(ctx)
			}, func(cfg app.SharedSettings) {
				w.libraryScope = scope.Peek()
				child := w.withNativeScope(w.libraryScope)
				w.resumeNative = app.SharedNativeInput{}
				v.scope = scope.Peek()
				board = child.newNativeWorkbench(cfg, mode, scope)
				board.view()
			})
		}
	})
}

func (w *sharedScope) discovery(open func(app.SharedCandidate), back func()) {
	view := w.nativeView
	offset := ui.NewSignal(view.discoveryOffset)
	agent := ui.NewSignal(view.discoveryAgent)
	ui.OnCleanup(func() { view.discoveryOffset = offset.Peek(); view.discoveryAgent = agent.Peek() })
	ui.Row().Style(kit.Line, s.Padding(9, 16), s.Gap(10)).Children(func() {
		kit.LinkButton("Undo2", "返回原生记忆", back)
		kit.Button(func() string {
			if agent.Get() == "" {
				return "全部客户端"
			}
			return clientName(agent.Get())
		}, nil, kit.ButtonOptions{Icon: "ChevronDown", Small: true}).PopoverMenuButton(func(menu *ui.Menu) {
			set := func(key string) { offset.Set(0); agent.Set(key) }
			menu.Item("全部客户端").Radio(agent.Peek() == "").OnClick(func() { set("") })
			for _, cl := range app.ListMemoryClients() {
				menu.Item(cl.Label).Radio(agent.Peek() == cl.Agent).OnClick(func() { set(cl.Agent) })
			}
		})
		ui.Show(func() bool { return agent.Get() != "" }, func() {
			kit.Button("清除筛选", func() { offset.Set(0); agent.Set("") }, kit.ButtonOptions{Icon: "X", Small: true, Variant: kit.Ghost})
		})
	})
	sharedLoad(func() app.SharedDiscoveryInput {
		return app.SharedDiscoveryInput{Agent: agent.Get(), Limit: discoveryLimit, Offset: offset.Get()}
	}, func(ctx context.Context, q app.SharedDiscoveryInput) (app.SharedDiscoveryPage, error) {
		return w.api.Discover(ctx, q)
	}, func(page app.SharedDiscoveryPage) {
		w.candidates(page, open)
		if page.NextOffset > 0 || offset.Peek() > 0 {
			resultPager(offset.Peek(), len(page.Items), discoveryLimit, page.NextOffset, offset.Set)
		}
	})
}

func (w *sharedScope) candidates(page app.SharedDiscoveryPage, open func(app.SharedCandidate)) {
	if page.Skipped > 0 {
		ui.Text(fmt.Sprintf("已跳过 %d 个无法核实的位置", page.Skipped)).Style(kit.Small, s.TextColor(theme.Warning), s.Padding(4, 16))
	}
	if len(page.Items) == 0 {
		kit.EmptyState("Folder", "没有发现该客户端的可用来源", nil)
		return
	}
	picked := ui.NewSet[string]()
	labels := []string{"所有项目"}
	if w.key != "" {
		labels = []string{"仅当前项目", "所有项目"}
	}
	access := ui.NewSignal(labels[0])
	clear := func() {
		for _, v := range page.Items {
			if picked.PeekHas(v.ID) {
				picked.Toggle(v.ID)
			}
		}
	}
	// A selection for one project must not carry over to a global grant.
	ui.Watch(access.Get, func(_, _ string) { clear() })
	allowed := func(v app.SharedCandidate, global bool) bool {
		return !v.Hidden && v.Grant == "" && !(global && v.ProjectOnly) && !(!global && v.GlobalOnly)
	}
	review := ui.NewSignal(false)
	var approved []app.SharedCandidate
	var scope string
	confirm := func(items []app.SharedCandidate) {
		if len(items) == 0 {
			return
		}
		approved = items
		scope = "project"
		if access.Peek() == "所有项目" {
			scope = "global"
		}
		review.Set(true)
	}
	kit.Confirm(review, kit.ConfirmOptions{Title: "核对来源", ConfirmLabel: "确认添加来源", Body: func() {
		target := "所有项目"
		if scope == "project" {
			target = w.name + " · " + w.root
		}
		ui.Text("可见范围 · "+target).Style(kit.Label, s.Width(s.Fill))
		for _, v := range approved {
			kit.ClientMeta(v.Agent, clientName(v.Agent)+" · "+nativeKind(v.Kind))
			ui.Text(v.Path).Style(kit.Body, s.Width(s.Fill)).Selectable()
		}
	}, OnConfirm: func() {
		ids := make([]string, 0, len(approved))
		for _, v := range approved {
			ids = append(ids, v.ID)
		}
		target, agent := scope, approved[0].Agent
		w.change("添加来源", func(ctx context.Context) error {
			_, err := w.api.GrantCandidates(ctx, ids, target)
			return err
		}, func() { w.agent.Set(agent); w.nativeView.filter = "" })
	}})
	chosen := func() []app.SharedCandidate {
		var items []app.SharedCandidate
		for _, v := range page.Items {
			if allowed(v, access.Get() == "所有项目") && picked.Has(v.ID) {
				items = append(items, v)
			}
		}
		return items
	}
	ui.ScrollView().Style(kit.Fill, s.Padding(0, 16, 8), s.Gap(5)).Children(func() {
		for _, v := range page.Items {
			ui.Row().Style(kit.Line, s.Gap(10), s.Padding(8, 10), s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Line)).Children(func() {
				kit.ClientIcon(v.Agent, 22)
				ui.Column().Style(kit.Fill, s.Gap(4)).Children(func() {
					parts := []string{clientName(v.Agent), nativeKind(v.Kind)}
					if v.Label != "" && v.Label != nativeKind(v.Kind) {
						parts = append(parts, v.Label)
					}
					if v.ManualOnly && !v.Hidden && v.Grant == "" {
						parts = append(parts, "需选择所属项目")
					}
					if v.Count > 0 {
						parts = append(parts, fmt.Sprintf("%d 项", v.Count))
					}
					ui.Text(strings.Join(parts, " · ")).Style(kit.Body, s.Width(s.Fill))
					ui.Text(v.Path).Style(kit.Small, s.Width(s.Fill), kit.OneLine).TooltipTruncated().Selectable()
				})
				if v.Hidden {
					ui.Text("已隐藏 · 可在管理来源中恢复").Style(kit.Small)
					return
				}
				if v.Grant != "" {
					kit.Button("查看", func() { open(v) }, kit.ButtonOptions{Small: true, Icon: "BookOpen", Variant: kit.Ghost}).Disabled(w.busy.Get)
					return
				}
				ui.Show(func() bool { return allowed(v, access.Get() == "所有项目") }, func() {
					kit.Button(func() string {
						if picked.Has(v.ID) {
							return "已选"
						}
						return "选择"
					}, func() { picked.Toggle(v.ID) }, kit.ButtonOptions{Small: true}).Checked(func() bool { return picked.Has(v.ID) })
					kit.Button("添加来源", func() { confirm([]app.SharedCandidate{v}) }, kit.ButtonOptions{Small: true, Icon: "Plus"}).Disabled(w.busy.Get)
				}, func() {
					tip := "请选择项目"
					if v.GlobalOnly {
						tip = "仅限全局"
					} else if w.key != "" {
						tip = "仅限当前项目"
					}
					ui.Text(tip).Style(kit.Small)
				})
			})
		}
	})
	if !slices.ContainsFunc(page.Items, func(v app.SharedCandidate) bool { return !v.Hidden && v.Grant == "" }) {
		return
	}
	ui.Row().Style(kit.Line, s.Padding(10, 16), s.Gap(8), s.Wrap(true)).Children(func() {
		ui.Select(access, labels).Label("来源可见范围").Style(s.Width(142))
		kit.Button("选择本页可添加项", func() {
			for _, v := range page.Items {
				if allowed(v, access.Peek() == "所有项目") && !picked.PeekHas(v.ID) {
					picked.Toggle(v.ID)
				}
			}
		}, kit.ButtonOptions{Small: true})
		kit.Button("清空选择", clear, kit.ButtonOptions{Small: true, Variant: kit.Ghost})
		ui.Box().Style(kit.Fill)
		kit.Button(func() string { return fmt.Sprintf("添加所选 · %d", len(chosen())) }, func() { confirm(ui.Untrack(chosen)) }, kit.ButtonOptions{Variant: kit.Primary}).Disabled(func() bool { return w.busy.Get() || len(chosen()) == 0 })
	})
}
