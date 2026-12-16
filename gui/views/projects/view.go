// Package projects is the registry page: every registered project with its role, realm,
// cross-machine mode and memory count; editing a project (with the hub realm cascade shown before
// it happens), scanning a directory for repositories, cold-start profiles, the Git-tracked
// .pro-memory/ mode, and cleaning up stale entries.
package projects

import (
	"fmt"
	"sort"
	"strings"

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

const (
	allRealms  = "*"
	noRealm    = "-"
	detailOpen = 360
)

// View is the projects page.
func View(m *model.Model) {
	c := ui.Current()
	filter := ui.NewSignal("")
	realm := ui.NewSignal(allRealms)
	status := ui.NewSignal(0) // 0 active, 1 archived, 2 all
	order := ui.NewSignal(ui.SortOrder{Column: "name"})
	chosen := ui.NewSignal("")
	pruneOpen := ui.NewSignal(false)

	rows := ui.NewMemoFunc(func() []app.ProjectInfo {
		f := strings.ToLower(strings.TrimSpace(filter.Get()))
		var out []app.ProjectInfo
		for _, p := range m.Projects.Get() {
			switch status.Get() {
			case 0:
				if p.Status != app.ProjectActive {
					continue
				}
			case 1:
				if p.Status == app.ProjectActive {
					continue
				}
			}
			switch r := realm.Get(); r {
			case allRealms:
			case noRealm:
				if p.Realm != "" {
					continue
				}
			default:
				if p.Realm != r {
					continue
				}
			}
			if f != "" && !strings.Contains(strings.ToLower(p.Name+" "+p.Aliases+" "+p.Root+" "+p.Summary), f) {
				continue
			}
			out = append(out, p)
		}
		o := order.Get()
		less := func(a, b app.ProjectInfo) bool {
			switch o.Column {
			case "facts":
				return a.ActiveFacts < b.ActiveFacts
			case "realm":
				return a.Realm < b.Realm
			case "role":
				return a.Role < b.Role
			}
			return strings.ToLower(a.Name) < strings.ToLower(b.Name)
		}
		sort.SliceStable(out, func(i, j int) bool {
			if o.Descending {
				return less(out[j], out[i])
			}
			return less(out[i], out[j])
		})
		return out
	}, nil)

	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().Style(kit.Line, s.Padding(16, 20, 10, 20), s.NoShrink(true), s.Wrap(true), s.GapY(8)).Children(func() {
			ui.Column().Style(kit.Fill, s.Gap(3), s.MinWidth(160)).Children(func() {
				ui.Text("项目").Style(kit.PageHead)
				ui.Text(func() string {
					n, hubs, repos := 0, 0, 0
					for _, p := range m.Projects.Get() {
						if p.Status != app.ProjectActive {
							continue
						}
						n++
						if p.Role == app.RoleHub {
							hubs++
						}
						if p.Mode == "repo" {
							repos++
						}
					}
					return fmt.Sprintf("%d 个活跃项目 · %d 个 Hub · %d 个跨机同步", n, hubs, repos)
				}).Style(kit.Small)
			})
			kit.Button("扫描目录", func() { m.ScanOpen.Set(true) }, kit.ButtonOptions{Icon: "ScanSearch"})
			kit.Button("清理失效项目", func() { pruneOpen.Set(true) }, kit.ButtonOptions{Icon: "Archive"})
		})
		ui.Row().Style(kit.Line, s.Padding(0, 20, 10, 20), s.NoShrink(true)).Children(func() {
			ui.SearchField(filter).Placeholder("筛选名称、别名、路径").Label("筛选项目").Style(s.Width(260))
			realms := ui.NewMemoFunc(func() []string { return append(append([]string{allRealms}, m.Realms()...), noRealm) }, nil)
			ui.SelectNamed(realm, realms, func(v string) string {
				switch v {
				case allRealms:
					return "全部场域"
				case noRealm:
					return "未分组"
				}
				return v
			}).Label("场域").Style(s.Width(150))
			ui.Segmented(status, "活跃", "已归档", "全部").Label("状态")
		})
		ui.Row().Style(kit.Fill, s.Align(s.Stretch), s.BorderWidth(1, 0, 0, 0), s.BorderColor(theme.Line)).Children(func() {
			ui.Column().Style(kit.Fill).Children(func() {
				ui.Show(func() bool { return len(rows.Get()) == 0 }, func() {
					kit.Empty("FolderTree", "没有符合条件的项目", "用「扫描目录」把工作区里的仓库一次登记进来。")
				}, func() {
					table(m, rows, order, chosen)
				})
			})
			ui.Show(func() bool { _, ok := m.Project(chosen.Get()); return chosen.Get() != "" && ok }, func() {
				ui.Box().Style(s.Width(1), s.Background(theme.Line), s.NoShrink(true))
				ui.Column().Style(s.Width(detailOpen), s.NoShrink(true), s.Background(theme.Paper)).Children(func() {
					ui.DynamicOn(chosen.Get, func(key string) { detail(m, key, func() { chosen.Set("") }) })
				})
			})
		})
	})
	scanDialog(m, c)
	tidy.PruneDialog(m, pruneOpen)
}

func table(m *model.Model, rows *ui.Memo[[]app.ProjectInfo], order *ui.Signal[ui.SortOrder], chosen *ui.Signal[string]) {
	cols := []ui.TableColumn{
		{Title: "名称", ID: "name", Sortable: true, MinWidth: 160},
		{Title: "角色", ID: "role", Width: 84, Sortable: true},
		{Title: "场域", ID: "realm", Width: 104, Sortable: true},
		{Title: "跨机", ID: "mode", Width: 64},
		{Title: "记忆", ID: "facts", Width: 64, Align: s.End, Sortable: true},
		{Title: "路径", ID: "root", MinWidth: 160},
	}
	tb := ui.Table(rows, func(p app.ProjectInfo) string { return p.Key }, cols, func(p app.ProjectInfo, col int) {
		switch col {
		case 0:
			ui.Row().Style(kit.Line, s.Gap(6), s.MinWidth(0)).Children(func() {
				ui.Text(p.Name).Style(s.FontWeight(s.Medium), kit.OneLine, s.When(p.Missing || p.Status != app.ProjectActive, s.TextColor(theme.InkFaint)))
				if p.Missing {
					kit.Chip("目录不存在", theme.Danger)
				}
			})
		case 1:
			ui.Text(RoleNames[p.Role]).Style(kit.Small, kit.NoWrap)
		case 2:
			if p.Realm == "" {
				ui.Text("—").Style(kit.Faint)
			} else {
				ui.Text(p.Realm).Style(kit.Small, kit.OneLine)
			}
		case 3:
			if p.Mode == "repo" {
				kit.Icon("FolderGit2", 14).Style(s.TextColor(theme.Info)).Tooltip("跨机同步（.pro-memory/）")
			} else {
				ui.Text("本机").Style(kit.Faint)
			}
		case 4:
			ui.Text(fmt.Sprint(p.ActiveFacts)).Style(kit.Meta, s.FontSize(theme.TextSM))
		case 5:
			ui.Text(p.Root).Style(kit.Meta, kit.OneLine)
		}
	}).Sort(order).Select(chosen).RowHeight(36).RowLabel(func(p app.ProjectInfo) string { return p.Name }).
		OnActivate(func(p app.ProjectInfo) { m.OpenScope(p.Key) })
	tb.Rows.SelectionColor(theme.Selected)
	tb.Label("项目列表").Style(s.Grow(1), s.MinHeight(0))
}
