package memories

import (
	"fmt"
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

// scopeEntry is a project in the navigation.
type scopeEntry struct {
	key, name, realm string
	n                int
}

// realmGroup is the projects of a realm, those with memories first.
type realmGroup struct {
	realm string
	items []scopeEntry
	// alone tells that no project has a realm, so the group needs no realm's name.
	alone bool
}

// nav is the navigation column: every scope (all, the global profile, the projects by realm), then the
// foot with the budgets of the scope chosen.
func (p *page) nav() {
	m := p.m
	filter := ui.NewSignal("")
	emptyOpen := ui.NewSignal(false)
	groups := ui.NewMemoFunc(func() []realmGroup {
		counts := p.scopeCounts.Get().ByProject
		f := strings.ToLower(strings.TrimSpace(filter.Get()))
		by := map[string][]scopeEntry{}
		for _, pr := range m.Projects.Get() {
			if pr.Status != app.ProjectActive {
				continue
			}
			if f != "" && !strings.Contains(strings.ToLower(pr.Name+" "+pr.Key+" "+pr.Aliases+" "+pr.Realm), f) {
				continue
			}
			by[pr.Realm] = append(by[pr.Realm], scopeEntry{pr.Key, pr.Name, pr.Realm, counts[pr.Key]})
		}
		var out []realmGroup
		for realm, items := range by {
			sort.SliceStable(items, func(i, j int) bool {
				if items[i].n != items[j].n {
					return items[i].n > items[j].n
				}
				return strings.ToLower(items[i].name) < strings.ToLower(items[j].name)
			})
			out = append(out, realmGroup{realm: realm, items: items})
		}
		sort.Slice(out, func(i, j int) bool {
			if (out[i].realm == "") != (out[j].realm == "") {
				return out[j].realm == ""
			}
			return out[i].realm < out[j].realm
		})
		if len(out) == 1 {
			out[0].alone = true
		}
		return out
	}, nil)
	item := func(e scopeEntry) {
		kit.NavItem(kit.NavItemOptions{Icon: "Folder", Image: func() ui.ImageSource { return m.Icon(e.key) }, Label: e.name, Selected: func() bool { return p.project.Get() == e.key },
			OnClick: func() { p.setProject(e.key) }, Count: func() string { return fmt.Sprint(p.scopeCounts.Get().ByProject[e.key]) },
			Tip: e.name, Menu: func(mn *ui.Menu) { p.scopeMenu(mn, e.key) }})
	}
	kit.NavColumn(func() {
		in := kit.SearchField(filter).Placeholder("筛选项目")
		in.Label("筛选项目")
		in.Style(s.Width(s.Fill), s.Height(30), s.MarginBottom(8), s.FontSize(theme.TextMD))
		kit.NavItem(kit.NavItemOptions{Icon: "Layers", Label: "全部记忆", Selected: func() bool { return p.project.Get() == "" },
			OnClick: func() { p.setProject("") }, Count: func() string { return fmt.Sprint(p.scopeCounts.Get().All) }})
		kit.NavItem(kit.NavItemOptions{Icon: "Globe", Label: "全局", Selected: func() bool { return p.project.Get() == app.GlobalKey },
			OnClick: func() { p.setProject(app.GlobalKey) }, Count: func() string { return fmt.Sprint(p.scopeCounts.Get().ByProject[app.GlobalKey]) },
			Tip: "所有项目共享的偏好和习惯", Menu: func(mn *ui.Menu) { p.scopeMenu(mn, app.GlobalKey) }})
		kit.NavItem(kit.NavItemOptions{Icon: "Network", Label: "共享记忆", Selected: p.sharedOpen.Get, Tip: "全局档案、原生记忆、统一检索与来源管理", OnClick: func() { p.openShared(model.Target{View: "shared"}) }})
		ui.For(groups.Get, func(g realmGroup) string { return fmt.Sprint(g.realm, "\x00", len(g.items), g.alone) }, func(g realmGroup) {
			// Projects with no realm are just 「项目」, or 「其他项目」 next to the realms.
			title := g.realm
			if title == "" {
				title = "其他项目"
				if g.alone {
					title = "项目"
				}
			}
			with := 0
			for _, e := range g.items {
				if e.n > 0 {
					with++
				}
			}
			kit.NavSection(title, func() string { return fmt.Sprint(len(g.items)) }, func() {
				for _, e := range g.items[:with] {
					item(e)
				}
				if rest := g.items[with:]; len(rest) > 0 {
					ui.Show(func() bool { return emptyOpen.Get() || strings.TrimSpace(filter.Get()) != "" }, func() {
						for _, e := range rest {
							item(e)
						}
					}, func() {
						ui.ButtonBase().Label("还有没有记忆的项目").FocusRing(false).Style(kit.Line, s.Gap(6), s.Height(28), s.Padding(0, 9),
							s.FontSize(theme.TextSM), s.TextColor(theme.InkFaint), s.Cursor(s.CursorPointer), s.Radius(theme.RadiusMD),
							s.Hover(s.Background(theme.Hover), s.TextColor(theme.InkSoft))).
							OnClick(func() { emptyOpen.Set(true) }).Children(func() {
							kit.Icon("ChevronRight", 13)
							ui.Text(fmt.Sprintf("还有 %d 个没有记忆的项目", len(rest))).Style(kit.NoWrap)
						})
					})
				}
			})
		})
		ui.Show(func() bool { return len(groups.Get()) == 0 && strings.TrimSpace(filter.Get()) != "" }, func() {
			ui.Text("没有匹配的项目").Style(kit.Faint, s.Padding(8, 9))
		})
	}, func() {
		ui.Show(func() bool { return p.project.Get() == "" || p.project.Get() == app.GlobalKey }, func() {
			kit.BudgetMeter("全局档案", func() int { return p.profile.Get().Lines }, func() int { return p.profile.Get().MaxLines }, "行",
				func() {
					m.Navigate(model.Target{Page: model.PageMemories, Project: app.GlobalKey, Item: model.DocProfile})
				})
		})
		ui.Show(func() bool { return p.projectNotes.Get().Key != "" }, func() {
			kit.BudgetMeter("开场笔记", func() int { return p.projectNotes.Get().Lines }, func() int { return p.projectNotes.Get().MaxLines }, "行",
				func() {
					d := p.projectNotes.Peek()
					m.Navigate(model.Target{Page: model.PageMemories, Project: d.Scope, Item: d.Key})
				})
		})
		ui.Show(func() bool { return m.PendingCount() > 0 }, func() {
			kit.FootLink("ListChecks", "待处理", func() string { return fmt.Sprintf("%d 条", m.PendingCount()) }, theme.Danger,
				func() { m.Navigate(model.Target{Page: model.PageOrganize, View: "all"}) })
		})
		kit.NavTools(m.HelpOpen, m.SettingsOpen)
	})
}

// scopeMenu is the context menu of a scope in the navigation.
func (p *page) scopeMenu(mn *ui.Menu, key string) {
	m := p.m
	doc := model.DocNotes + key
	if key == app.GlobalKey {
		doc = model.DocProfile
	}
	mn.Item("查看").OnClick(func() { p.setProject(key) })
	mn.Item("开场笔记").OnClick(func() { m.Navigate(model.Target{Page: model.PageMemories, Project: key, Item: doc}) })
	mn.Item("回收站").OnClick(func() { p.setProject(key); p.chip.Set(chipTrash) })
	if key == app.GlobalKey {
		return
	}
	mn.Separator()
	mn.Item("在项目页打开").OnClick(func() { m.Navigate(model.Target{Page: model.PageProjects, Item: key}) })
	if pr, ok := m.Project(key); ok {
		mn.Item("复制路径").OnClick(func() { p.c.WriteClipboard(pr.Root) })
	}
}
