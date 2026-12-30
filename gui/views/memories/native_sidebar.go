package memories

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/pkg/app"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (b *nativeWorkbench) sidebar() {
	found := map[string]bool{}
	for _, g := range b.cfg.Grants {
		found[g.Agent] = true
	}
	clients := slices.Clone(b.clients)
	slices.SortStableFunc(clients, func(x, y app.MemoryClient) int {
		if found[x.Agent] == found[y.Agent] {
			return 0
		}
		if found[x.Agent] {
			return -1
		}
		return 1
	})
	kit.NavColumn(func() {
		kit.NavItem(kit.NavItemOptions{Label: "全部客户端", Icon: "BookOpen", Selected: func() bool { return b.agent.Get() == "" },
			OnClick: func() { b.activate("") }, Count: func() string {
				if b.loading.Get() || b.problem.Get() != "" {
					return ""
				}
				if b.agent.Get() == "" && b.source.Get() == "" {
					return nativeCount(b.result.Get().Total, b.partial())
				}
				if b.kind.Get() == "memory" && b.days.Get() == 0 && b.query.Get() == "" && b.counts.Get() != nil {
					total := 0
					for _, n := range b.counts.Get() {
						total += n
					}
					return fmt.Sprint(total)
				}
				return ""
			}})
		ui.Box().Style(kit.Divider, s.Margin(7, 0))
		ui.Row().Style(kit.Line, s.Padding(3, 7), s.Gap(4)).Children(func() {
			ui.Text("按客户端").Style(kit.Label, kit.Fill)
			kit.LinkButton("Search", "查看发现详情", func() { b.mode.Set("discover") }).Disabled(b.busy.Get)
		})
		field := kit.SearchField(b.filter)
		field.Placeholder("筛选客户端…").Label("筛选原生记忆客户端").Style(s.Height(29), s.Margin(4, 4, 6))
		matches := func(cl app.MemoryClient, q string) bool {
			return strings.Contains(clientFilter(cl.Label), q) || strings.Contains(clientFilter(cl.Agent), q)
		}
		field.OnSubmit(func() {
			q := clientFilter(b.filter.Peek())
			for _, cl := range clients {
				if q != "" && matches(cl, q) {
					b.activate(cl.Agent)
					return
				}
			}
		})
		ui.DynamicOn(b.filter.Get, func(text string) {
			q := clientFilter(text)
			group := ""
			for _, cl := range clients {
				if !matches(cl, q) {
					continue
				}
				label := "未发现"
				if found[cl.Agent] {
					label = "有资料"
				}
				if group != label {
					group = label
					ui.Text(group).Style(kit.Label, s.Padding(5, 9, 3))
				}
				kit.NavItem(kit.NavItemOptions{Label: cl.Label, Image: kit.ClientImage(cl.Agent), Icon: "Bot", Level: 1, Tip: cl.Label + " · " + cl.Hint,
					Selected: func() bool { return b.agent.Get() == cl.Agent },
					Count: func() string {
						if !found[cl.Agent] || b.problem.Get() != "" {
							return ""
						}
						if b.loading.Get() {
							return "…"
						}
						if b.agent.Get() == cl.Agent {
							return nativeCount(b.result.Get().Total, b.partial())
						}
						if b.agent.Get() == "" && b.source.Get() == "" {
							return nativeCount(b.result.Get().AgentCounts[cl.Agent], b.partial())
						}
						if b.kind.Get() == "memory" && b.days.Get() == 0 && b.query.Get() == "" && b.counts.Get() != nil {
							return fmt.Sprint(b.counts.Get()[cl.Agent])
						}
						return ""
					},
					OnClick: func() { b.activate(cl.Agent) },
				}).Disabled(b.busy.Get)
			}
			if group == "" {
				ui.Text("没有匹配的客户端").Style(kit.Small)
				kit.LinkButton("X", "清除筛选", func() { b.filter.Set("") })
			}
		})
	}, func() {
		b.projectPicker(14)
		b.readScopePicker(b.scope.Get, func() string { return "native" }, func(key string) {
			if b.scope.Peek() == key {
				return
			}
			b.sharedPanel.fromSession = ""
			b.nativeView.scope = key
			b.scope.Set(key)
		})
		ui.Row().Style(kit.Line, s.Wrap(true)).Children(func() {
			kit.LinkButton("FolderOpen", "管理来源", func() { b.selectTab(sharedGrants) }).Disabled(b.busy.Get)
			b.addButton()
		})
		ui.Row().Style(kit.Line, s.Wrap(true)).Children(func() {
			kit.LinkButton("Globe", "全局记忆", func() { b.selectTab(sharedActive) })
			kit.LinkButton("ListChecks", "建议审核", func() { b.selectTab(sharedReview) })
		})
	})
}

func nativeCount(n int, partial bool) string {
	if !partial {
		return fmt.Sprint(n)
	}
	if n > 0 {
		return fmt.Sprintf("≥%d", n)
	}
	return "…"
}

func (b *nativeWorkbench) addButton() {
	ui.DynamicOn(b.agent.Get, func(agent string) {
		add := kit.LinkButton("Plus", "添加自定义来源", func() {
			if agent != "" {
				b.mode.Set("add")
			}
		}).Disabled(b.busy.Get)
		if agent == "" {
			add.PopoverMenuButton(func(menu *ui.Menu) {
				for _, c := range b.clients {
					menu.Item(c.Label).OnClick(func() { b.activate(c.Agent); b.mode.Set("add") })
				}
			})
		}
	})
}

func nativeLocation(g app.SharedGrant) string {
	leaf := filepath.Base(g.Path)
	switch strings.ToLower(leaf) {
	case "memories_v2_1.sqlite", "memories_1.sqlite":
		return "线程记忆"
	case "rollout_summaries":
		return "会话摘要"
	case "notes":
		return "补充笔记"
	case "memories", "memory":
		return "记忆目录"
	case "memory_summary.md":
		return "记忆摘要"
	case "rules":
		return "指令规则"
	}
	return leaf
}

func (b *nativeWorkbench) projectPicker(limit int) {
	project := b.name
	if project == "" {
		project = "仅全局"
	}
	kit.LinkButton("Folder", shortShared(project, limit), nil).Tooltip("切换当前项目").PopoverMenuButton(func(menu *ui.Menu) {
		menu.Item("仅全局").Radio(b.key == "").OnClick(func() { b.owner.Set("") })
		for _, p := range b.m.Projects.Peek() {
			if canShare(p) {
				menu.Item(p.Name + " · " + p.Root).Radio(p.Key == b.key).OnClick(func() { b.owner.Set(p.Key) })
			}
		}
	})
}

func (b *nativeWorkbench) sourceMenu(m *ui.Menu) {
	m.Item("全部来源").Radio(b.source.Peek() == "").OnClick(func() { b.source.Set("") })
	for _, g := range b.cfg.Grants {
		if a := b.agent.Peek(); a != "" && a != g.Agent {
			continue
		}
		m.Item(nativeLocation(g) + " · " + b.grantName(g) + " · " + sourceLocation(g.Path)).Radio(g.ID == b.source.Peek()).OnClick(func() { b.source.Set(g.ID) })
	}
}

func (b *nativeWorkbench) partial() bool {
	p := b.result.Get()
	return p.DiscoveryIncomplete || p.Skipped > 0 || p.Unavailable > 0 || p.NextScanOffset > 0 || len(p.NativeGaps) > 0
}

func (b *nativeWorkbench) scopePills() {
	kit.FilterPills(func() bool {
		return b.key != "" || b.agent.Get() != "" || b.scope.Get() != "project" || b.source.Get() != "" || b.days.Get() != 0 || b.query.Get() != "" || b.sortBy.Get() != ""
	}, func() {
		ui.Dynamic(func() {
			if agent := b.agent.Get(); agent != "" {
				kit.FilterPillButton(clientName(agent), func() { kit.ClientIcon(agent, 14) }, func() { b.activate("") })
			}
			if b.scope.Get() != "project" {
				label := "同场域及全局"
				if b.scope.Peek() == "all" {
					label = "全部项目"
				}
				kit.FilterPillButton(label, func() { kit.Icon("Globe", 13) }, func() { b.sharedPanel.fromSession = ""; b.scope.Set("project") })
			} else if b.key != "" {
				b.projectPicker(11)
			}
			if id := b.source.Get(); id != "" {
				g := b.grants[id]
				kit.FilterPillButton(shortShared(nativeLocation(g), 14), nil, func() { b.source.Set("") }).Tooltip(g.Path)
			}
			if b.query.Get() != "" {
				kit.LinkButton("X", "清除检索", func() { b.draft.Set("") })
			}
			if b.days.Get() > 0 || b.sortBy.Get() != "" || b.source.Get() != "" || b.query.Get() != "" {
				kit.LinkButton("", "重置筛选", b.clear)
			}
		})
	})
}
