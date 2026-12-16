package projects

import (
	"context"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

func field(label string, control func()) {
	ui.Column().Style(s.Gap(6)).Children(func() {
		ui.Text(label).Style(kit.Label)
		control()
	})
}

// detail edits one project. Its form keeps the user's edits while the registry refreshes.
func detail(pg *page, key string) {
	m := pg.m
	c := pg.c
	p, ok := m.Project(key)
	if !ok {
		return
	}
	role := ui.NewSignal(p.Role)
	realm := ui.NewSignal(p.Realm)
	status := ui.NewSignal(p.Status)
	aliases := ui.NewSignal(p.Aliases)
	summary := ui.NewSignal(p.Summary)
	cascadeOpen := ui.NewSignal(false)
	cascadeN := ui.NewSignal(0)
	enableOpen := ui.NewSignal(false)
	disableOpen := ui.NewSignal(false)
	booting := ui.NewSignal(false)
	repoBusy := ui.NewSignal(false)

	current := func() app.ProjectInfo { cur, _ := m.Project(key); return cur }
	changed := func() bool {
		cur, _ := m.Project(key)
		m.Projects.Get()
		return role.Get() != cur.Role || app.NormalizeRealm(realm.Get()) != cur.Realm || status.Get() != cur.Status ||
			strings.TrimSpace(aliases.Get()) != cur.Aliases || strings.TrimSpace(summary.Get()) != cur.Summary
	}
	save := func() {
		_, err := m.Svc.UpdateProject(key, app.ProjectChange{Role: role.Peek(), Realm: strings.TrimSpace(realm.Peek()), Status: status.Peek(), Aliases: aliases.Peek(), Summary: summary.Peek()})
		if err != nil {
			kit.Fail(c, "保存失败", err)
			return
		}
		m.Reload()
		if cur, ok := m.Project(key); ok {
			realm.Set(cur.Realm)
			aliases.Set(cur.Aliases)
			summary.Set(cur.Summary)
		}
		kit.Done(c, "已保存项目设置")
	}
	trySave := func() {
		cur := current()
		newRealm := app.NormalizeRealm(realm.Peek())
		if role.Peek() == app.RoleHub && cur.Role == app.RoleHub && newRealm != cur.Realm {
			if n, err := m.Svc.RealmImpact(key, newRealm); err == nil && n > 0 {
				cascadeN.Set(n)
				cascadeOpen.Set(true)
				return
			}
		}
		save()
	}

	kit.PaneHead(func() {
		ui.Row().Style(kit.Line, s.Gap(10)).Children(func() {
			ui.Dynamic(func() {
				if src := m.Icon(key); src != nil {
					kit.Picture(src, 24)
				}
			})
			ui.Text(p.Name).Style(kit.HeadTitle, kit.OneLine)
		})
	}, func() {
		kit.Button(func() string { return fmt.Sprintf("查看这个项目的记忆（%d）", current().ActiveFacts) }, func() { m.OpenScope(key) },
			kit.ButtonOptions{Variant: kit.Primary, Icon: "Brain"})
		kit.IconButton("Ellipsis", "更多", nil).PopoverMenuButton(func(mn *ui.Menu) { pg.menu(mn, current()) })
		ui.Dynamic(func() {
			if pg.fullscreen.Get() {
				kit.IconButton("Minimize2", "退出全屏（Esc）", func() { pg.fullscreen.Set(false) })
			} else {
				kit.IconButton("Maximize2", "全屏", func() { pg.fullscreen.Set(true) })
			}
		})
	}, func() {
		ui.Row().Style(kit.Line, s.Gap(10), s.Wrap(true), s.GapY(6)).Children(func() {
			kit.Tag(func() string { return RoleNames[current().Role] }, theme.InkSoft)
			ui.Show(func() bool { return current().Missing }, func() { kit.Tag("目录不存在", theme.Danger) })
			kit.MetaItem("Clock", func() string { return "更新 " + updated(current().UpdatedAt) })
			kit.CopyID("路径", p.Root, func() string { return p.Root })
		})
	})
	ui.ScrollView().Style(kit.PaneBody, s.Gap(16)).Children(func() {
		field("角色", func() {
			ui.SelectNamed(role, []string{app.RoleProject, app.RoleHub, app.RoleReference}, func(v string) string { return RoleNames[v] }).Label("项目角色").Style(s.Width(s.Fill))
		})
		field("场域", func() {
			ui.Autocomplete(realm, ui.NewMemoFunc(m.Realms, nil)).Placeholder("留空则继承所属 Hub 的场域").Label("项目场域").Style(s.Width(s.Fill))
		})
		field("状态", func() {
			ui.SelectNamed(status, []string{app.ProjectActive, app.ProjectArchive}, func(v string) string { return StatusNames[v] }).Label("项目状态").Style(s.Width(s.Fill))
		})
		field("别名", func() {
			ui.TextInput(aliases).Placeholder("逗号分隔，用于对话里点名项目").Label("项目别名").Style(s.Width(s.Fill))
		})
		field("简介", func() {
			ui.TextArea(summary).Lines(2, 5).Placeholder("一句话说明这个项目做什么").Label("项目简介").Style(s.Width(s.Fill))
		})
		ui.Row().Style(kit.Line, s.Justify(s.End)).Children(func() {
			kit.Button("保存", trySave, kit.ButtonOptions{Variant: kit.Primary}).Disabled(func() bool { return !changed() })
		})

		ui.Box().Style(kit.Divider)
		kit.Section("跨机同步", func() {
			ui.Dynamic(func() {
				cur := current()
				if cur.Mode == "repo" {
					ui.Text("记忆保存在项目里的 .pro-memory/，随 Git 提交带到其他机器。").Style(kit.Small)
					ui.Row().Style(kit.Line).Children(func() {
						kit.Button("立即同步", func() {
							repoBusy.Set(true)
							kit.Async(c, func() (app.RepoSyncResult, error) { return m.Svc.RepoSync(key) }, func(r app.RepoSyncResult, err error) {
								repoBusy.Set(false)
								if err != nil {
									kit.Fail(c, "同步失败", err)
									return
								}
								m.Reload()
								kit.Done(c, "已同步", fmt.Sprintf("导入 %d 条，导出 %d 条", r.ImportedFacts, r.ExportedFacts))
							})
						}, kit.ButtonOptions{Small: true, Icon: "RefreshCw"}).Disabled(repoBusy)
						kit.Button("关闭跨机同步", func() { disableOpen.Set(true) }, kit.ButtonOptions{Small: true, Variant: kit.Ghost})
					})
					return
				}
				ui.Text("当前只保存在本机。开启后会在项目目录里建 .pro-memory/，可以随 Git 带到其他机器。").Style(kit.Small)
				ui.Row().Style(kit.Line).Children(func() {
					kit.Button("开启跨机同步", func() { enableOpen.Set(true) }, kit.ButtonOptions{Small: true, Icon: "FolderGit2"}).Disabled(cur.Missing)
				})
			})
		})
		kit.Section("冷启动画像", func() {
			ui.Text("读取项目的 README、AGENTS.md 等文档，补全简介与别名；整理模型就绪时还会提炼成记忆。").Style(kit.Small)
			ui.Row().Style(kit.Line).Children(func() {
				kit.Button(func() string {
					if booting.Get() {
						return "正在生成…"
					}
					return "生成画像"
				}, func() {
					booting.Set(true)
					kit.Async(c, func() (app.BootstrapReport, error) { return m.Svc.BootstrapProject(context.Background(), key) }, func(r app.BootstrapReport, err error) {
						booting.Set(false)
						if err != nil {
							kit.Fail(c, "生成失败", fmt.Errorf("%s", model.HumanError(err)))
							return
						}
						m.Reload()
						if cur, ok := m.Project(key); ok {
							aliases.Set(cur.Aliases)
							summary.Set(cur.Summary)
						}
						if r.Mode == "llm" {
							kit.Done(c, "画像已生成", fmt.Sprintf("新增 %d 条记忆", r.Summary.AddedFacts))
						} else {
							kit.Done(c, "已从文档补全简介与别名")
						}
					})
				}, kit.ButtonOptions{Small: true, Icon: "Sparkles"}).Disabled(func() bool { return booting.Get() || current().Missing })
			})
		})
	})

	kit.Confirm(cascadeOpen, kit.ConfirmOptions{
		Title:        "同时修改子项目的场域？",
		Text:         "",
		ConfirmLabel: "保存并更新子项目",
		Body: func() {
			ui.Text(func() string {
				return fmt.Sprintf("将同步更新 %d 个继承子项目的场域；单独设过其他场域的子项目保持不变。", cascadeN.Get())
			}).Style(kit.Body)
		},
		OnConfirm: save,
	})
	kit.Confirm(enableOpen, kit.ConfirmOptions{
		Title:        "开启跨机同步？",
		Text:         "会在项目目录里创建 .pro-memory/（notes.md 与 facts.jsonl），提交到 Git 后其他机器拉取即可同步。",
		ConfirmLabel: "开启跨机同步",
		OnConfirm: func() {
			if _, err := m.Svc.RepoEnable(key); err != nil {
				kit.Fail(c, "开启失败", err)
				return
			}
			m.Reload()
			kit.Done(c, "已开启跨机同步")
		},
	})
	kit.Confirm(disableOpen, kit.ConfirmOptions{
		Title:        "关闭跨机同步？",
		Text:         "会先把 .pro-memory/ 里的记忆合并回本机，再删除这个目录。Git 历史里的版本不受影响。",
		ConfirmLabel: "关闭跨机同步",
		Destructive:  true,
		OnConfirm: func() {
			if err := m.Svc.RepoDisable(key); err != nil {
				kit.Fail(c, "关闭失败", err)
				return
			}
			m.Reload()
			kit.Done(c, "已改为仅本机保存")
		},
	})

}
