// Package projects is the registry page, a three-pane workbench: on the left the registry by role,
// status and realm; in the middle the projects; on the right the chosen project — its memory, its
// settings (with the hub realm cascade shown before it happens), cross-machine sync and its
// cold-start profile. Scanning a directory and cleaning up stale entries start from the navigation.
package projects

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/gui/views/tidy"
	"github.com/Zker67/pro-memory/pkg/app"
)

// RoleNames and StatusNames show the registry's values.
var (
	RoleNames   = map[string]string{app.RoleProject: "项目", app.RoleHub: "Hub", app.RoleReference: "参考仓库"}
	StatusNames = map[string]string{app.ProjectActive: "活跃", app.ProjectArchive: "已归档"}
)

const pageKey = "projects"

// Views of the navigation.
const (
	viewAll      = "all"
	viewArchived = "status:archived"
	viewMissing  = "missing"
	rolePrefix   = "role:"
	realmPrefix  = "realm:"
	noRealm      = "-"
)

var sortNames = []string{"名称", "记忆数", "最近更新"}

type page struct {
	m      *model.Model
	c      *ui.Context
	view   *ui.Signal[string]
	realm  *ui.Signal[string] // "" every realm, noRealm, or a realm
	query  *ui.Signal[string]
	order  *ui.Signal[int]
	cursor *ui.Signal[string]
	rows   *ui.Memo[[]app.ProjectInfo]
	list   *ui.ListElement[app.ProjectInfo, string]

	fullscreen    *ui.Signal[bool]
	pruneOpen     *ui.Signal[bool]
	pendingSelect string
}

func (p *page) active() bool { return p.m.Page.Peek() == model.PageProjects }

// match tells whether a project belongs to a view.
func match(v string, pr app.ProjectInfo) bool {
	switch {
	case v == viewArchived:
		return pr.Status != app.ProjectActive
	case v == viewMissing:
		return pr.Missing
	case pr.Status != app.ProjectActive:
		return false
	case strings.HasPrefix(v, rolePrefix):
		return pr.Role == v[len(rolePrefix):]
	case v == realmPrefix+noRealm:
		return pr.Realm == ""
	case strings.HasPrefix(v, realmPrefix):
		return pr.Realm == v[len(realmPrefix):]
	}
	return true
}

func viewName(v string) string {
	switch {
	case v == viewAll:
		return "全部项目"
	case v == viewArchived:
		return "已归档"
	case v == viewMissing:
		return "目录不存在"
	case strings.HasPrefix(v, rolePrefix):
		return RoleNames[v[len(rolePrefix):]]
	case v == realmPrefix+noRealm:
		return "其他项目"
	case strings.HasPrefix(v, realmPrefix):
		return v[len(realmPrefix):]
	}
	return v
}

// View is the projects page.
func View(m *model.Model) {
	view, _ := m.SavedView(pageKey)
	if view == "" {
		view = viewAll
	}
	if strings.HasPrefix(view, realmPrefix) {
		view = viewAll
	}
	p := &page{m: m, c: ui.Current(), view: ui.NewSignal(view), realm: ui.NewSignal(""), query: ui.NewSignal(""), order: ui.NewSignal(0),
		cursor: ui.NewSignal(""), fullscreen: ui.NewSignal(false), pruneOpen: ui.NewSignal(false)}
	p.rows = ui.NewMemoFunc(p.build, nil)
	_, list := m.Panes().Panes(pageKey, true)
	kit.Workbench{Label: "项目", List: p.listPane, Detail: p.detail, ListWidth: list, Fullscreen: p.fullscreen}.View()

	ui.Watch(func() string {
		var b strings.Builder
		for _, pr := range p.rows.Get() {
			b.WriteString(pr.Key + "\n")
		}
		return b.String()
	}, func(_, _ string) { p.afterLoad() })
	ui.Watch(m.Nav.Get, func(t, _ model.Target) {
		if t.Page != model.PageProjects {
			return
		}
		if t.View != "" {
			if r, ok := strings.CutPrefix(t.View, realmPrefix); ok {
				p.realm.Set(r)
			} else {
				p.view.Set(t.View)
			}
		}
		if t.Query != "" {
			p.query.Set(t.Query)
		}
		if t.Item != "" {
			if pr, ok := m.Project(t.Item); ok && !p.matches(p.view.Peek(), pr) {
				p.realm.Set("")
				p.view.Set(viewAll)
				if !match(viewAll, pr) {
					p.view.Set(viewArchived)
				}
			}
			p.pendingSelect = t.Item
			p.afterLoad()
		}
	})
	ui.Watch(p.view.Get, func(v, _ string) { m.SaveView(pageKey, v, "") })
	p.shortcuts()
	scanDialog(m, p.c)
	tidy.PruneDialog(m, p.pruneOpen)
}

func (p *page) build() []app.ProjectInfo {
	v := p.view.Get()
	q := strings.ToLower(strings.TrimSpace(p.query.Get()))
	var out []app.ProjectInfo
	for _, pr := range p.m.Projects.Get() {
		if !p.matches(v, pr) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(pr.Name+" "+pr.Aliases+" "+pr.Root+" "+pr.Summary), q) {
			continue
		}
		out = append(out, pr)
	}
	o := p.order.Get()
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		switch o {
		case 1:
			if a.ActiveFacts != b.ActiveFacts {
				return a.ActiveFacts > b.ActiveFacts
			}
		case 2:
			if a.UpdatedAt != b.UpdatedAt {
				return a.UpdatedAt > b.UpdatedAt
			}
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	return out
}

func (p *page) afterLoad() {
	rows := p.rows.Peek()
	idx := func(key string) int {
		return slices.IndexFunc(rows, func(pr app.ProjectInfo) bool { return pr.Key == key })
	}
	if k := p.pendingSelect; k != "" {
		if i := idx(k); i >= 0 {
			p.pendingSelect = ""
			p.choose(i)
			return
		}
	}
	if idx(p.cursor.Peek()) >= 0 {
		return
	}
	if len(rows) > 0 {
		p.choose(0)
		return
	}
	p.cursor.Set("")
}

func (p *page) choose(i int) {
	p.cursor.Set(p.rows.Peek()[i].Key)
	if p.list != nil {
		p.list.ScrollTo(i, 0)
	}
}

// matches tells whether a project is in a view and in the realm chosen.
func (p *page) matches(v string, pr app.ProjectInfo) bool {
	switch r := p.realm.Get(); {
	case r == "":
	case r == noRealm:
		if pr.Realm != "" {
			return false
		}
	case pr.Realm != r:
		return false
	}
	return match(v, pr)
}

func (p *page) count(v string) func() string {
	return func() string {
		n := 0
		for _, pr := range p.m.Projects.Get() {
			if p.matches(v, pr) {
				n++
			}
		}
		return fmt.Sprint(n)
	}
}

// realmName names a realm choice in the realm menu.
func realmName(r string) string {
	switch r {
	case "":
		return "全部"
	case noRealm:
		return "其他（没设场域）"
	}
	return r
}

func (p *page) listPane() {
	m := p.m
	kit.FilterBar(p.query, "筛选名称、别名、路径", p.active, func() {
		kit.BarButton("ScanSearch", "扫描目录", func() { m.ScanOpen.Set(true) }, nil)
		kit.BarButton("Archive", "清理失效", func() { p.pruneOpen.Set(true) }, nil).Tooltip("清理失效项目")
	})
	kit.ChipBar(p.view, func() []kit.ChipOption {
		out := []kit.ChipOption{
			{Key: viewAll, Label: "全部", Count: p.count(viewAll)},
			{Key: rolePrefix + app.RoleProject, Label: "项目", Count: p.count(rolePrefix + app.RoleProject)},
			{Key: rolePrefix + app.RoleHub, Label: "Hub", Count: p.count(rolePrefix + app.RoleHub)},
		}
		if p.count(rolePrefix+app.RoleReference)() != "0" {
			out = append(out, kit.ChipOption{Key: rolePrefix + app.RoleReference, Label: "参考仓库", Count: p.count(rolePrefix + app.RoleReference)})
		}
		out = append(out, kit.ChipOption{Key: viewArchived, Label: "已归档", Count: p.count(viewArchived)})
		if p.count(viewMissing)() != "0" {
			out = append(out, kit.ChipOption{Key: viewMissing, Label: "目录不存在", Count: p.count(viewMissing), Tone: func() s.Color { return theme.Danger }})
		}
		return out
	})
	kit.MetaRow(func() {
		ui.Text(func() string { return fmt.Sprintf("%s · %d 个", viewName(p.view.Get()), len(p.rows.Get())) }).Style(kit.OneLine)
	}, func() {
		kit.LinkButton("Hash", func() string {
			switch r := p.realm.Get(); r {
			case "":
				return "场域：全部"
			case noRealm:
				return "场域：其他"
			default:
				return "场域：" + r
			}
		}, nil).PopoverMenuButton(func(mn *ui.Menu) {
			for _, r := range append(append([]string{""}, m.Realms()...), noRealm) {
				mn.Item(realmName(r)).Radio(p.realm.Peek() == r).OnClick(func() { p.realm.Set(r) })
			}
		})
		kit.LinkButton("ArrowUpDown", func() string { return sortNames[p.order.Get()] }, nil).PopoverMenuButton(func(mn *ui.Menu) {
			for i, n := range sortNames {
				mn.Item(n).Radio(p.order.Peek() == i).OnClick(func() { p.order.Set(i) })
			}
		})
	})
	ui.Column().Style(kit.Fill, s.Width(s.Fill)).Children(func() {
		ui.Show(func() bool { return len(p.rows.Get()) == 0 }, func() {
			kit.EmptyState("FolderTree", "没有符合条件的项目", func() {
				kit.Button("扫描目录", func() { p.m.ScanOpen.Set(true) }, kit.ButtonOptions{Small: true, Icon: "ScanSearch"})
			})
		}, func() {
			l := ui.List(p.rows, func(pr app.ProjectInfo) string { return pr.Key }, p.row).Select(p.cursor).
				RowLabel(func(pr app.ProjectInfo) string { return pr.Name }).Label("项目列表")
			l.OnActivate(func(pr app.ProjectInfo) { p.m.OpenScope(pr.Key) })
			l.Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
			kit.ChosenRows(l)
			p.list = l
		})
	})
	kit.ListFoot(func() {
		ui.Text(func() string {
			n, hubs, repos := 0, 0, 0
			for _, pr := range m.Projects.Get() {
				if pr.Status != app.ProjectActive {
					continue
				}
				n++
				if pr.Role == app.RoleHub {
					hubs++
				}
				if pr.Mode == "repo" {
					repos++
				}
			}
			return fmt.Sprintf("%d 个活跃 · %d 个 Hub · %d 个跨机", n, hubs, repos)
		}).Style(kit.Faint)
	}, m.HelpOpen, m.SettingsOpen)
}

func (p *page) row(pr app.ProjectInfo, r ui.ListRow) {
	chosen := r.Selected
	muted := func(c s.Color) s.Attr { return kit.OnRow(chosen, c, theme.OnSelectedMuted) }
	r.Element().ContextMenu(func(mn *ui.Menu) { p.menu(mn, pr) })
	icon, tone := "Folder", theme.InkSoft
	switch {
	case pr.Missing:
		icon, tone = "FolderOpen", theme.Danger
	case pr.Role == app.RoleHub:
		icon, tone = "Layers", theme.Info
	case pr.Role == app.RoleReference:
		icon = "BookOpen"
	case pr.Mode == "repo":
		icon, tone = "FolderGit2", theme.Info
	}
	ui.Row().Style(s.Align(s.Start), s.Gap(10), s.Width(s.Fill)).Children(func() {
		if pr.Missing {
			kit.RowIcon(icon, tone)
		} else {
			kit.RowPicture(func() ui.ImageSource { return p.m.Icon(pr.Key) }, icon, tone)
		}
		ui.Column().Style(kit.Fill, s.Gap(3)).Children(func() {
			ui.Row().Style(kit.Line, s.Gap(8)).Children(func() {
				ui.Text(pr.Name).Style(s.FontSize(theme.TextBase), s.FontWeight(s.Medium), kit.OneLine, kit.Fill)
				ui.Text(fmt.Sprint(pr.ActiveFacts)).Style(s.Font(theme.Mono), s.FontSize(theme.TextSM), muted(theme.InkFaint), kit.NoWrap).
					Tooltip("活跃记忆")
			})
			ui.Text(pr.Root).Style(s.Font(theme.Mono), s.FontSize(theme.TextXS), muted(theme.InkMuted), kit.OneLine)
			ui.Show(func() bool {
				return pr.Role != app.RoleProject || pr.Realm != "" || pr.Mode == "repo" || pr.Status != app.ProjectActive || pr.Missing
			}, func() {
				ui.Row().Style(kit.Line, s.Gap(6), s.FontSize(theme.TextSM)).Children(func() {
					var parts []string
					label := func(text string, tone s.Color) {
						if len(parts) > 0 {
							text = "· " + text
						}
						parts = append(parts, text)
						ui.Text(text).Style(kit.NoWrap, kit.OnRow(chosen, tone, theme.OnSelected))
					}
					if pr.Role != app.RoleProject {
						label(RoleNames[pr.Role], theme.InkSoft)
					}
					if pr.Realm != "" {
						label(pr.Realm, theme.InkMuted)
					}
					if pr.Mode == "repo" {
						label("跨机同步", theme.Info)
					}
					if pr.Status != app.ProjectActive {
						label("已归档", theme.Warning)
					}
					if pr.Missing {
						label("目录不存在", theme.Danger)
					}
				})
			})
		})
	})
}

func (p *page) menu(mn *ui.Menu, pr app.ProjectInfo) {
	m := p.m
	c := p.c
	mn.Item("查看这个项目的记忆").OnClick(func() { m.OpenScope(pr.Key) })
	mn.Item("生成瘦身提案").OnClick(func() { m.Navigate(model.Target{Page: model.PageOrganize, View: "slim", Project: pr.Key}) })
	mn.Separator()
	mn.Item("复制路径").OnClick(func() { c.WriteClipboard(pr.Root); kit.Note(c, "已复制") })
	status, label := app.ProjectArchive, "归档"
	if pr.Status != app.ProjectActive {
		status, label = app.ProjectActive, "恢复为活跃"
	}
	mn.Item(label).OnClick(func() {
		_, err := m.Svc.UpdateProject(pr.Key, app.ProjectChange{Role: pr.Role, Realm: pr.Realm, Status: status, Aliases: pr.Aliases, Summary: pr.Summary})
		if err != nil {
			kit.Fail(c, label+"失败", err)
			return
		}
		m.Reload()
		kit.Done(c, "已"+label)
	})
}

func (p *page) shortcuts() {
	m := p.m
	free := func() bool {
		return p.active() && !m.SettingsOpen.Peek() && !m.HelpOpen.Peek() && !m.RecallOpen.Peek() &&
			!m.ScanOpen.Peek() && !p.pruneOpen.Peek()
	}
	move := func(d int) {
		rows := p.rows.Peek()
		if len(rows) == 0 || !free() {
			return
		}
		i := slices.IndexFunc(rows, func(pr app.ProjectInfo) bool { return pr.Key == p.cursor.Peek() })
		p.choose(min(max(i+d, 0), len(rows)-1))
	}
	ui.Shortcut(0, ui.KeyJ, func() { move(1) })
	ui.Shortcut(0, ui.KeyK, func() { move(-1) })
	ui.Shortcut(0, ui.KeyEscape, func() {
		if !free() {
			return
		}
		switch {
		case p.fullscreen.Peek():
			p.fullscreen.Set(false)
		}
	})
}

func (p *page) detail() {
	ui.DynamicOn(p.cursor.Get, func(key string) {
		if _, ok := p.m.Project(key); key == "" || !ok {
			ui.Column().Style(kit.Fill, s.Width(s.Fill)).Children(func() { kit.EmptyState("FolderTree", "选一个项目", nil) })
			return
		}
		detail(p, key)
	})
}

func updated(unix int64) string {
	if unix <= 0 {
		return "—"
	}
	return kit.Ago(time.Unix(unix, 0))
}
