package history

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/theme"
)

// Counts refer to authorized sessions, not the current page of search results.
// Never flash zero while a new scope is loading or its grants are unknown.
func (p *page) sidebarCount(n int) string {
	if p.clients.Get().unknown || p.listErr.Get() || p.loading.Get() && p.list.Get().HostCounts == nil {
		return ""
	}
	return strconv.Itoa(n)
}

func (p *page) toggleScope(scope *ui.Signal[string], key string) {
	if scope.Peek() == key {
		key = ""
	}
	scope.Set(key)
	p.drawer.Set(false)
}

func (p *page) nav() {
	kit.NavColumn(func() {
		kit.NavItem(kit.NavItemOptions{Label: "全部", Icon: "History", Tip: "清除筛选，显示全部会话",
			Count: func() string {
				total := 0
				for _, n := range p.list.Get().HostCounts {
					total += n
				}
				return p.sidebarCount(total)
			},
			Selected: func() bool {
				return !p.includeMirrors.Get() && !p.favorites.Get() && p.host.Get() == "" && p.project.Get() == "" &&
					p.days.Get() == 0 && p.archive.Get() == "" && strings.TrimSpace(p.query.Get()) == ""
			},
			OnClick: func() { p.clear(); p.drawer.Set(false) }})
		kit.NavItem(kit.NavItemOptions{Label: "收藏", Icon: "Star", Tip: "只看当前筛选条件下的收藏会话",
			Count:    func() string { return p.sidebarCount(p.list.Get().FavoriteCount) },
			Selected: p.favorites.Get, OnClick: func() { p.favorites.Set(!p.favorites.Peek()); p.drawer.Set(false) }})
		p.scopeGroup("客户端", p.host, nil, p.clientDirectory)
		p.scopeGroup("项目", p.project, func() string {
			if count := p.sidebarCount(len(p.list.Get().Projects)); count != "" {
				return count + " 个"
			}
			return ""
		}, p.projectDirectory)
	}, func() {
		kit.FootLink("Plug", "管理对话来源", func() string { return "" }, theme.InkSoft, p.sourceSettings)
		kit.NavTools(p.m.HelpOpen, p.m.SettingsOpen)
	})
}

// Folding a group only hides it. Its selection remains visible above the
// list, where it can still be cleared without reopening the drawer.
func (p *page) scopeGroup(title string, scope *ui.Signal[string], count func() string, body func()) {
	expanded := ui.NewSignal(true)
	ui.Row().Style(kit.Line, s.Gap(2), s.MarginTop(6), s.PaddingTop(5), s.BorderWidth(1, 0, 0, 0), s.BorderColor(theme.Line)).Children(func() {
		ui.Dynamic(func() {
			if expanded.Get() {
				kit.IconButton("ChevronDown", "收起"+title, func() { expanded.Set(false) }, small)
			} else {
				kit.IconButton("ChevronRight", "展开"+title, func() { expanded.Set(true) }, small)
			}
		})
		kit.LinkButton("", "全部"+title, func() {
			if scope.Peek() == "" {
				expanded.Set(!expanded.Peek())
			} else {
				p.toggleScope(scope, "")
			}
		}).Style(kit.Fill, s.Justify(s.Start), s.Padding(0, 2), s.FontWeight(s.Medium), s.TextColor(theme.InkSoft)).
			Tooltip(func() string {
				switch {
				case scope.Get() != "":
					return "清除" + title + "筛选"
				case expanded.Get():
					return "收起" + title
				default:
					return "展开" + title
				}
			})
		if count != nil {
			ui.Text(count).Style(kit.Faint, kit.NoWrap, s.MarginRight(9))
		}
	})
	ui.Show(expanded.Get, body)
}

func (p *page) projectDirectory() {
	find := ui.NewSignal("")
	const chunk = 40
	shown := ui.NewSignal(chunk)
	ui.Watch(find.Get, func(_, _ string) { shown.Set(chunk) })
	ui.Show(func() bool { return len(p.list.Get().Projects) > 6 || find.Get() != "" }, func() {
		kit.SearchField(find).Placeholder("筛选项目…").Label("筛选会话项目").Style(s.MarginBottom(4))
	})
	projects := ui.NewMemoFunc(func() []string {
		q := strings.ToLower(strings.TrimSpace(find.Get()))
		if q == "" {
			return p.list.Get().Projects
		}
		var paths []string
		for _, path := range p.list.Get().Projects {
			if strings.Contains(strings.ToLower(path), q) {
				paths = append(paths, path)
			}
		}
		return paths
	}, nil)
	ui.For(func() []string {
		paths := projects.Get()
		return paths[:min(len(paths), shown.Get())]
	}, func(path string) string { return path }, func(path string) {
		kit.NavItem(kit.NavItemOptions{Label: projectName(path), Level: 1, Icon: "Folder", Tip: path,
			Count:    func() string { return p.sidebarCount(p.list.Get().ProjectCounts[path]) },
			Selected: func() bool { return p.project.Get() == path },
			OnClick:  func() { p.toggleScope(p.project, path) }})
	})
	ui.Show(func() bool { return len(projects.Get()) > shown.Get() }, func() {
		kit.LinkButton("ChevronDown", "更多项目", func() { shown.Set(shown.Peek() + chunk) })
	})
	ui.Show(func() bool { return len(projects.Get()) == 0 && strings.TrimSpace(find.Get()) != "" }, func() {
		ui.Text("没有匹配的项目").Style(kit.Small, s.Padding(6, 8))
	})
}
