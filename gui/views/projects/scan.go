package projects

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

// PickFolder asks the system for a directory; tests replace it.
var PickFolder = func(title string) (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: title, ButtonLabel: "选择", Directory: true})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

// scanDialog registers the repositories under a directory: a dry run lists them first.
func scanDialog(m *model.Model, c *ui.Context) {
	dir := ui.NewSignal("")
	refRole := ui.NewSignal(0) // 0 project, 1 reference
	depth := ui.NewSignal(1.0)
	realm := ui.NewSignal("")
	markHub := ui.NewSignal(true)
	preview := ui.NewSignalFunc[*app.ScanReport](nil, nil)
	busy := ui.NewSignal(false)

	request := func(dry bool) app.ScanRequest {
		role := app.RoleProject
		if refRole.Peek() == 1 {
			role = app.RoleReference
		}
		return app.ScanRequest{Root: strings.TrimSpace(dir.Peek()), Role: role, Depth: int(depth.Peek()), MarkHub: markHub.Peek(), Realm: realm.Peek(), DryRun: dry}
	}
	ui.Watch(func() string {
		return fmt.Sprint(dir.Get(), refRole.Get(), depth.Get(), realm.Get(), markHub.Get())
	}, func(_, _ string) { preview.Set(nil) })
	run := func(dry bool) {
		req := request(dry)
		if req.Root == "" {
			return
		}
		busy.Set(true)
		kit.Async(c, func() (app.ScanReport, error) { return m.Svc.ScanProjects(req) }, func(r app.ScanReport, err error) {
			busy.Set(false)
			if err != nil {
				kit.Fail(c, "扫描失败", err)
				return
			}
			if dry {
				preview.Set(&r)
				return
			}
			m.ScanOpen.Set(false)
			preview.Set(nil)
			m.Reload()
			kit.Done(c, fmt.Sprintf("已登记 %d 个项目", r.Count))
		})
	}

	kit.Dialog(m.ScanOpen, kit.DialogOptions{
		Title:       "扫描目录登记项目",
		Description: "找出目录下的 Git 仓库并登记，已登记项目的简介、别名、状态和场域会保留。",
		Width:       620,
		Body: func() {
			field("目录", func() {
				ui.Row().Style(kit.Line).Children(func() {
					ui.TextInput(dir).Placeholder("例如 C:\\Code\\workspace").Label("要扫描的目录").Style(kit.Fill)
					kit.Button("选择…", func() {
						go func() {
							path, err := PickFolder("选择要扫描的目录")
							c.Post(func() {
								if err != nil {
									kit.Fail(c, "打不开选择目录的窗口", err)
								} else if path != "" {
									dir.Set(path)
								}
							})
						}()
					}, kit.ButtonOptions{Icon: "FolderOpen"})
				})
			})
			ui.Row().Style(s.Gap(16), s.Wrap(true), s.GapY(12)).Children(func() {
				field("登记为", func() { ui.Segmented(refRole, "项目", "参考仓库").Label("登记角色") })
				field("扫描深度", func() { ui.NumberInput(depth, 1, 5, 1).Label("目录深度").Style(s.Width(110)) })
				field("场域", func() {
					ui.Autocomplete(realm, ui.NewMemoFunc(m.Realms, nil)).Placeholder("可选").Label("统一场域").Style(s.Width(160))
				})
			})
			ui.Switch(markHub, "把这个目录本身登记为 Hub（子项目继承它的场域）")
			ui.Dynamic(func() {
				r := preview.Get()
				if r == nil {
					return
				}
				ui.Column().Style(kit.Well, s.Gap(6)).Children(func() {
					ui.Text(fmt.Sprintf("将登记 %d 个仓库", r.Count)).Style(kit.Heading)
					if r.Count == 0 {
						ui.Text("这个目录下没有找到 Git 仓库，可以加大扫描深度。").Style(kit.Small)
						return
					}
					ui.ScrollView().Style(s.MaxHeight(220), s.Gap(4)).Children(func() {
						for _, it := range r.Discovered {
							ui.Row().Style(kit.Line).Children(func() {
								ui.Text(it.Name).Style(s.FontWeight(s.Medium), s.Width(160), kit.OneLine)
								ui.Text(it.Root).Style(kit.Meta, kit.OneLine, kit.Fill)
								if _, known := m.Project(it.Key); known {
									kit.Chip("已登记", theme.InkSoft)
								}
							})
						}
					})
				})
			})
		},
		Footer: func() {
			kit.Button("取消", func() { m.ScanOpen.Set(false) })
			kit.Button("预览", func() { run(true) }).Disabled(func() bool { return busy.Get() || strings.TrimSpace(dir.Get()) == "" })
			kit.Button(func() string {
				if r := preview.Get(); r != nil {
					return fmt.Sprintf("登记 %d 个项目", r.Count)
				}
				return "登记"
			}, func() { run(false) }, kit.ButtonOptions{Variant: kit.Primary}).
				Disabled(func() bool { r := preview.Get(); return busy.Get() || r == nil || (r.Count == 0 && !markHub.Get()) })
		},
	})
}
