package memories

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/pkg/app"
)

var clientLabels = func() map[string]string {
	names := make(map[string]string)
	for _, v := range app.ListMemoryClients() {
		names[v.Agent] = v.Label
	}
	return names
}()

func clientName(agent string) string {
	if label := clientLabels[agent]; label != "" {
		return label
	}
	return agent
}

func (w *sharedScope) grantName(g app.SharedGrant) string {
	return clientName(g.Agent) + " · " + w.projectName(g.ProjectKey)
}

func (w *sharedScope) manageSources() {
	w.withSettings(func(cfg app.SharedSettings) {
		ui.ScrollView().Style(kit.Fill, s.Padding(20), s.Gap(16)).Children(func() {
			ui.Row().Style(kit.Line).Children(func() {
				ui.Text("原生记忆来源").Style(kit.Heading, kit.Fill)
				kit.Button("查看原生记忆", func() { w.selectTab(sharedNative) }, kit.ButtonOptions{Icon: "BookOpen", Small: true}).Disabled(w.busy.Get)
			})
			ui.Text("自动发现的来源可以直接查看。隐藏或移除来源只影响 Pro Memory，不会删除客户端文件。").Style(kit.Small, s.Width(s.Fill))
			if len(cfg.Grants)+len(cfg.Hidden)+len(cfg.Disconnected) == 0 {
				ui.Text("尚未发现来源，可在原生记忆中选择客户端并添加自定义来源。").Style(kit.Small, s.Width(s.Fill))
			} else {
				w.sourceList(cfg)
			}
			ui.Row().Style(kit.Card, kit.Line).Children(func() {
				ui.Column().Style(kit.Fill, s.Gap(4)).Children(func() {
					ui.Text("外部记忆建议 · 所有项目").Style(kit.Heading)
					ui.Text("开启后，外部客户端可提交建议，经你确认后才会生效。关闭不影响手动编辑或自动提炼。").Style(kit.Small, s.Width(s.Fill))
				})
				action := "开启外部建议"
				if cfg.Enabled {
					action = "关闭外部建议"
				}
				confirm := ui.NewSignal(false)
				kit.Confirm(confirm, kit.ConfirmOptions{Title: action, Text: "此设置同时影响所有项目。关闭后仍可查看和拒绝待审建议。", ConfirmLabel: "确认更改", OnConfirm: func() {
					w.change(action, func(ctx context.Context) error { return w.api.Enable(ctx, !cfg.Enabled) }, nil)
				}})
				kit.Button(action, func() { confirm.Set(true) }).Disabled(w.busy.Get)
			})
		})
	})
}

type sourceStatus string

const (
	sourceAvailable    sourceStatus = "可用来源"
	sourceHidden       sourceStatus = "已隐藏"
	sourceDisconnected sourceStatus = "已失联"
)

func (w *sharedScope) sourceList(cfg app.SharedSettings) {
	query := ui.NewSignal("")
	if len(cfg.Grants)+len(cfg.Hidden)+len(cfg.Disconnected) > 4 {
		kit.SearchField(query).Placeholder("筛选客户端、项目或路径").Label("筛选原生来源").Style(s.Width(s.Fill))
	}
	ui.Dynamic(func() {
		term := strings.ToLower(strings.TrimSpace(query.Get()))
		anyMatch := false
		for _, section := range []struct {
			status sourceStatus
			items  []app.SharedGrant
		}{
			{sourceAvailable, cfg.Grants}, {sourceDisconnected, cfg.Disconnected}, {sourceHidden, cfg.Hidden},
		} {
			heading := false
			for _, g := range section.items {
				if term != "" && !strings.Contains(strings.ToLower(w.grantName(g)+" "+g.Agent+" "+g.Path), term) {
					continue
				}
				if !heading {
					ui.Text(string(section.status)).Style(kit.Label)
					if section.status == sourceDisconnected {
						ui.Text("这些来源暂时无法读取，仍可关闭之前开启的 CLI / MCP 写回。").Style(kit.Small, s.Width(s.Fill))
					}
					heading, anyMatch = true, true
				}
				w.sourceRow(g, section.status)
			}
		}
		if !anyMatch {
			ui.Text("没有匹配的来源").Style(kit.Small)
		}
	})
}

func (w *sharedScope) sourceRow(g app.SharedGrant, status sourceStatus) {
	auto := app.AutomaticNativeSource(g)
	kind := "自定义"
	if auto {
		kind = "自动发现"
	}
	ui.Row().Style(kit.Line, s.Padding(4, 0)).Children(func() {
		kit.ClientIcon(g.Agent, 22)
		ui.Column().Style(kit.Fill, s.Gap(3)).Children(func() {
			ui.Text(w.grantName(g)+" · "+kind).Style(kit.Body, s.Width(s.Fill))
			ui.Text(g.Path).Style(kit.Small, s.Width(s.Fill)).Selectable()
		})
		switch status {
		case sourceDisconnected:
			if g.Writable {
				w.accessButton(g)
			}
			return
		case sourceHidden:
			kit.Button("恢复来源", func() {
				w.change("恢复来源", func(ctx context.Context) error { return w.api.RestoreSource(ctx, g.ID) }, nil)
			}, kit.ButtonOptions{Small: true, Icon: "Undo2", Tip: "恢复查看，CLI 和 MCP 仍只读"}).Disabled(w.busy.Get)
			return
		}
		// Allow revoking an old write permission even if this source no longer
		// supports editing. accessButton also checks ownership and preview mode.
		if g.Writable || app.NativeSourceCanWrite(g) {
			w.accessButton(g)
		} else {
			ui.Text("仅查看").Style(kit.Small)
		}
		label, confirmLabel, tip := "移除来源", "确认移除", "移除后如需再次查看，可重新添加此来源。"
		if auto {
			label, confirmLabel, tip = "隐藏来源", "确认隐藏", "可在管理来源中恢复查看。"
		}
		if g.Writable {
			tip += " 已开启的 CLI 和 MCP 写回也会关闭。"
		}
		action := func() {
			w.change(label, func(ctx context.Context) error { return w.api.Revoke(ctx, g.ID) }, func() {
				w.nativeView = nil
				w.nativeBookmark = nil
				w.reader = nil
				w.resumeNative = app.SharedNativeInput{}
				w.findSelection = app.SharedFindHit{}
			})
		}
		if !auto || g.Writable {
			confirm := ui.NewSignal(false)
			kit.Confirm(confirm, kit.ConfirmOptions{Title: label + " · " + w.grantName(g), Text: g.Path + "\n" + tip + " 原文件保持不变。", ConfirmLabel: confirmLabel, Destructive: !auto, OnConfirm: action})
			action = func() { confirm.Set(true) }
		}
		kit.Button(label, action, kit.ButtonOptions{Small: true, Tip: tip}).Disabled(w.busy.Get)
	})
}

func (w *sharedScope) grantForm(client app.MemoryClient) {
	path := ui.NewSignal("")
	ui.Column().Style(kit.Card).Children(func() {
		ui.Text("添加自定义来源 · " + client.Label).Style(kit.Heading)
		ui.Text(client.Hint).Style(kit.Small, s.Width(s.Fill))
		ui.Text("可选单个 Markdown 文件或专用目录的直属 Markdown 文档。").Style(kit.Small, s.Width(s.Fill))
		api, root := w.api, w.root
		startDir := root
		sharedLoad(nil, func(ctx context.Context, _ int) (app.NativeLocationHints, error) {
			return app.NativePickerLocations(ctx, api, client.Agent, root)
		}, func(locations app.NativeLocationHints) {
			startDir = locations.Start
			if len(locations.Choices) == 0 {
				return
			}
			ui.Row().Style(kit.Line, s.Wrap(true)).Children(func() {
				for _, loc := range locations.Choices {
					kit.Button(loc.Label, func() { path.Set(loc.Path) }, kit.ButtonOptions{Small: true, Icon: "FolderOpen", Tip: loc.Path})
				}
			})
		})
		pick := func(directory bool) {
			start := root
			if directory {
				start = startDir
			}
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: "选择原生记忆来源", ButtonLabel: "选择", Directory: directory, DefaultPath: start, ShowHiddenFiles: true})
			if err != nil {
				kit.Fail(w.c, "选择失败", err)
			} else if len(paths) > 0 {
				path.Set(paths[0])
			}
		}
		ui.Row().Style(kit.Line).Children(func() {
			ui.TextInput(path).Placeholder("选择文件或目录，或粘贴本机路径").Label("原生记忆路径").Style(kit.Fill)
			kit.Button("选文件", func() { pick(false) })
			kit.Button("选目录", func() { pick(true) })
		})
		choices := []string{"所有项目"}
		if w.key != "" {
			choices = []string{"仅当前项目", "所有项目"}
		}
		scope := ui.NewSignal(choices[0])
		pattern := func() bool { return strings.HasPrefix(filepath.ToSlash(strings.TrimSpace(path.Get())), "<project>/") }
		chosen := ui.NewSet[string]()
		realm := ""
		for _, pr := range w.m.Projects.Peek() {
			if pr.Key == w.key {
				realm = pr.Realm
				break
			}
		}
		allowed := func(pr app.ProjectInfo) bool { return canShare(pr) && pr.Key != w.key && pr.Realm == realm }
		if w.key != "" {
			kit.LinkButton("Folder", "使用项目相对路径", func() {
				path.Set("<project>/")
				scope.Set("仅当前项目")
			})
			ui.Show(pattern, func() {
				ui.Text("把 <project>/ 后的路径分别应用到当前项目和勾选的项目。只对选中的项目生效。").Style(kit.Small, s.Width(s.Fill))
				ui.ScrollView().Style(s.MaxHeight(122), s.Width(s.Fill), s.Gap(3)).Children(func() {
					for _, pr := range w.m.Projects.Peek() {
						if !allowed(pr) {
							continue
						}
						on := func() bool { return chosen.Has(pr.Key) }
						kit.NavItem(kit.NavItemOptions{Label: pr.Name + " · " + pr.Root, Selected: on, OnClick: func() { chosen.Toggle(pr.Key) }, Count: func() string {
							if on() {
								return "✓"
							}
							return ""
						}})
					}
				})
			})
		}
		type target struct{ key, root, name string }
		var targets []target
		var source, kind string
		confirm := ui.NewSignal(false)
		kit.Confirm(confirm, kit.ConfirmOptions{Title: "添加自定义来源 · " + client.Label, ConfirmLabel: "确认添加", Body: func() {
			ui.Text(source).Style(kit.Body, s.Width(s.Fill)).Selectable()
			if kind == "global" {
				ui.Text("所有项目均可读取").Style(kit.Body)
			} else {
				ui.Text("仅以下项目可见").Style(kit.Small)
				for _, t := range targets {
					ui.Text(t.name+" · "+t.root).Style(kit.Body, s.Width(s.Fill))
				}
			}
		}, OnConfirm: func() {
			// Capture exactly the project set shown in the confirmation, not the
			// selection at completion time. Every target rechecks its registry key.
			approved := targets
			path, access := source, kind
			w.change("添加来源", func(ctx context.Context) error {
				if len(approved) > 1 {
					others := make([]string, 0, len(approved)-1)
					for _, target := range approved[1:] {
						others = append(others, target.root)
					}
					_, err := w.api.GrantProjects(ctx, client.Agent, path, others)
					return err
				}
				_, err := w.api.Grant(ctx, client.Agent, path, access)
				return err
			}, func() {
				if w.nativeView != nil {
					delete(w.nativeView.positions, w.libraryScope+"/"+client.Agent)
				}
				w.agent.Set(client.Agent)
			})
		}})
		review := func() {
			targets = []target{{w.key, w.root, w.name}}
			source = strings.TrimSpace(path.Peek())
			kind = "project"
			if ui.Untrack(pattern) {
				for _, pr := range w.m.Projects.Peek() {
					if allowed(pr) && chosen.PeekHas(pr.Key) {
						targets = append(targets, target{pr.Key, pr.Root, pr.Name})
					}
				}
			} else if scope.Peek() == "所有项目" {
				kind = "global"
			}
			confirm.Set(true)
		}
		ui.Row().Style(kit.Line).Children(func() {
			ui.Show(func() bool { return !pattern() }, func() { ui.Select(scope, choices).Label("来源范围").Style(s.Width(155)) })
			tip := "添加来源不会修改客户端文件。"
			if w.key == "" {
				tip = "当前来源对所有项目可见。选择项目后可限制范围。"
			}
			ui.Text(tip).Style(kit.Small, kit.Fill)
			kit.Button("添加来源", review, kit.ButtonOptions{Variant: kit.Primary, Icon: "Plus"}).Disabled(func() bool {
				return w.busy.Get() || strings.TrimSpace(path.Get()) == "" || pattern() && (w.key == "" || strings.TrimSpace(path.Get()) == "<project>/")
			})
		})
	})
}
