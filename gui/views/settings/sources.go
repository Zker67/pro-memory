package settings

import (
	"context"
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

var pickSourceDir = func(host string) (string, error) {
	return pickDirectory("选择 " + host + " 会话目录")
}

func pickDirectory(title string) (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: title, ButtonLabel: "选择", Directory: true})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

// Keep uncommitted directory and extraction choices for this settings
// session. Tab changes dispose only the controls and their pending scans.
func sourceForm(m *model.Model) *form {
	specs := []spec{
		{Key: "collector.mode", Label: "本机采集", Kind: kChoice, Choices: []string{"native", "off"}, Names: map[string]string{"native": "监听和增量补扫", "off": "关闭采集"}},
		{Key: "collector.history", Label: "也提炼近期历史", Kind: kBool, Hint: "仅在首次启用来源时生效。关闭时仍可查看历史会话，仅提炼启用后的新增消息。"},
	}
	for _, d := range app.Sources() {
		specs = append(specs,
			spec{Key: "collector.root." + d.ID, Label: d.Name},
			spec{Key: "collector.extract." + d.ID, Label: d.Name + " 参与提炼", Kind: kBool},
		)
		if app.SupportsExtraRoots(d.ID) {
			specs = append(specs, spec{Key: "collector.extra_roots." + d.ID, Label: d.Name + " 其他账号目录"})
		}
	}
	return newForm(m, "对话来源", specs)
}

func sources(f *form) {
	m, c, dirs := f.m, ui.Current(), app.Sources()
	ctx, cancel := context.WithCancel(context.Background())
	ui.OnCleanup(cancel)
	selected := ""
	for _, d := range dirs {
		if selected == "" {
			selected = d.ID
		}
		if hasDirectory(m.Config.Peek(), d.ID) {
			selected = d.ID
			break
		}
	}
	list := sourceList{form: f, ctx: ctx, c: c, open: ui.NewSignal(selected), scanning: ui.NewSignal("")}
	ui.Column().Style(kit.Card, s.Padding(18, 20), s.Gap(4)).Children(func() {
		anchor := ui.Text(func() string {
			if m.Config.Get().Collector.MigrationHint() != "" {
				return "旧采集模式已停用。选择会话目录并保存后才会采集。Hook 继续负责记忆注入与召回。"
			}
			return "关闭「参与提炼」后仍可采集和查看会话。清空目录可停止采集。更改保存后生效，不影响 Hook。"
		}).Style(kit.Small, s.Width(s.Fill))
		f.field("collector.mode")
		f.field("collector.history")
		ui.Text(func() string {
			cfg := m.Config.Get().Collector
			if cfg.LegacyMode == "auto" || cfg.LegacyMode == "wake" {
				if f.bools["collector.history"].Get() {
					return "首次启用时补提炼仍保留且符合条件的近期消息。已记录旧库切换时间时，切换前的会话仅供查看。"
				}
				return "默认只提炼启用后的新消息。要补齐切换后至启用前仍保留的近期消息，请在首次启用来源时一并打开此开关。已记录旧库切换时间时，切换前的会话仅供查看。"
			}
			return "关闭时仍可查看历史会话，只提炼新增消息。如需补提炼，请在首次启用来源时打开此开关。"
		}).Style(kit.Small, s.Width(s.Fill))
		ui.Show(func() bool {
			return f.bools["collector.history"].Get() && !m.Config.Get().Collector.History
		}, func() {
			kit.Notice("TriangleAlert", theme.Warning, func() string {
				return "首次启用来源时，符合条件的历史消息也会发送给整理模型。"
			}, nil)
		})
		ui.Show(func() bool { return m.SyncStatus.Get().LoadError != "" }, func() {
			kit.Notice("TriangleAlert", theme.Warning, func() string { return "无法读取采集状态" }, func() {
				kit.Button("重新读取", m.Reload, kit.ButtonOptions{Small: true})
			})
		}, func() {
			ui.Text(list.summary).Style(kit.Small, s.Padding(5, 0))
		})
		list.clients(dirs, selected, anchor)
	})
}

type sourceList struct {
	*form
	ctx            context.Context
	c              *ui.Context
	open, scanning *ui.Signal[string]
}

func (l *sourceList) clients(dirs []app.SourceSpec, selected string, anchor ui.Element) {
	filter := ui.NewSignal("")
	all := ui.NewSignal(false)
	found := ui.NewSignalFunc[map[string]string](nil, nil)
	ui.Watch(l.m.SourceSettings.Get, func(target, _ *string) {
		if target == nil {
			return
		}
		name := HostNames[*target]
		filter.Set(name)
		all.Set(name == "")
		found.Set(nil)
		if name != "" {
			l.open.Set(*target)
		} else {
			l.open.Set(selected)
		}
		anchor.ScrollIntoView(ui.ScrollIntoViewOptions{})
	})
	ui.Row().Style(kit.Line, s.Padding(4, 0)).Children(func() {
		ui.TextInput(filter).Placeholder("筛选客户端…").Label("筛选客户端").Style(kit.Fill)
		l.findButton(found)
		kit.Button(func() string {
			if filter.Get() != "" {
				return "清除筛选"
			}
			if all.Get() {
				return "收起未启用"
			}
			return fmt.Sprintf("全部来源 (%d)", len(dirs))
		}, func() {
			if filter.Peek() != "" {
				filter.Set("")
			} else {
				all.Set(!all.Peek())
			}
		}, kit.ButtonOptions{Small: true})
		kit.Button("还原", func() { l.reset(l.m.Config.Peek()) }, kit.ButtonOptions{Variant: kit.Ghost}).Disabled(func() bool { return !l.dirty() })
		kit.Button("保存设置", func() { l.save(l.c) }, kit.ButtonOptions{Variant: kit.Primary}).Disabled(func() bool { return !l.dirty() })
	})
	l.suggestions(dirs, found, func(id string) {
		filter.Set("")
		l.open.Set(id)
	})
	matches := func(d app.SourceSpec) bool {
		// Saving is atomic for this form. Never hide pending grants or
		// revocations behind the current search.
		if l.sourceChanged(d.ID) {
			return true
		}
		if query := strings.ToLower(strings.TrimSpace(filter.Get())); query != "" {
			if target := l.m.SourceSettings.Get(); target != nil && strings.EqualFold(HostNames[*target], query) {
				return d.ID == *target
			}
			return strings.Contains(strings.ToLower(d.Name+" "+d.ID), query)
		}
		return all.Get() || d.ID == selected || l.open.Get() == d.ID ||
			hasDirectory(l.m.Config.Get(), d.ID)
	}
	for _, d := range dirs {
		ui.Show(func() bool { return matches(d) }, func() { l.row(d) })
	}
	ui.Show(func() bool {
		for _, d := range dirs {
			if matches(d) {
				return false
			}
		}
		return true
	}, func() { ui.Text("没有匹配的客户端").Style(kit.Small, s.Padding(8, 0)) })
}

// The summary always describes the saved policy. Only the path editor previews
// a draft, so a typed or cleared path never looks like a change of authority.
func (l *sourceList) summary() string {
	cfg := l.m.Config.Get()
	roots := cfg.Collector.ActiveRoots()
	active := len(roots)
	if !cfg.Service.Enabled {
		active = 0
	}
	scope := "仅整理新增消息"
	if cfg.Collector.History {
		scope = "首次启用时也整理符合条件的历史"
		if days := cfg.Collector.MaxMessageAgeDays; days > 0 {
			scope = fmt.Sprintf("首次启用时最多回溯 %d 天", days)
		}
	}
	ss := l.m.SyncStatus.Get()
	issues := 0
	for _, st := range ss.Sources {
		if st.State == "partial" || st.State == "unavailable" {
			issues++
		}
	}
	summary := fmt.Sprintf("已启用 %d 个来源", active)
	if active > 0 {
		clients := map[string]bool{}
		for key := range roots {
			clients[app.SourceBase(key)] = true
		}
		if len(clients) < active {
			summary = fmt.Sprintf("已启用 %d 个来源 · %d 个目录", len(clients), active)
		}
		extract := 0
		for id := range clients {
			if cfg.Collector.ExtractEnabled(id) {
				extract++
			}
		}
		if extract == 0 {
			scope = "仅采集，不提炼"
		} else if extract < len(clients) {
			scope = fmt.Sprintf("%d 个来源参与提炼 · %s", extract, scope)
		}
	}
	if issues > 0 {
		summary += fmt.Sprintf(" · %d 个异常", issues)
	}
	return fmt.Sprintf("%s · 待整理 %d 条 · %s", summary, ss.PendingCaptures, scope)
}

func sourceState(state string) (string, s.Color) {
	switch state {
	case "unauthorized":
		return "未启用", theme.InkSoft
	case "off":
		return "采集已关闭", theme.InkSoft
	case "waiting":
		return "待检查", theme.Info
	case "scanning":
		return "检查中", theme.Info
	case "unavailable":
		return "目录不可用", theme.Danger
	case "partial":
		return "部分失败", theme.Warning
	case "empty":
		return "未发现会话", theme.InkSoft
	case "ok":
		return "正常", theme.Success
	}
	return "状态未知", theme.Warning
}

func (l *sourceList) sourceChanged(id string) bool {
	root, extract := "collector.root."+id, "collector.extract."+id
	base := l.base.Get()
	return strings.TrimSpace(l.texts[root].Get()) != base[root] || l.extraChanged(id) ||
		l.bools[extract].Get() != (base[extract] == "true")
}

func (l *sourceList) row(d app.SourceSpec) {
	key := "collector.root." + d.ID
	draft := l.texts[key]
	status := ui.NewMemo(func() app.SourceStatus {
		for _, st := range l.m.SyncStatus.Get().Sources {
			if st.Host == d.ID {
				if l.scanning.Get() == d.ID && st.State != "off" && st.State != "unauthorized" {
					st.State = "scanning"
				}
				return st
			}
		}
		return app.SourceStatus{}
	})
	isOpen := func() bool { return l.open.Get() == d.ID }
	ui.Row().Style(kit.Line, s.Gap(8)).Children(func() {
		ui.ButtonBase().Label("管理 "+d.Name).Style(kit.Line, kit.Fill, s.Padding(9, 8), s.Radius(theme.RadiusMD),
			s.Cursor(s.CursorPointer), s.Hover(s.Background(theme.Hover)), s.When(isOpen, s.Background(theme.Muted))).
			OnClick(func() {
				if l.open.Peek() == d.ID {
					l.open.Set("")
				} else {
					l.open.Set(d.ID)
				}
			}).Children(func() {
			ui.Dynamic(func() {
				if isOpen() {
					kit.Icon("ChevronDown", 14)
				} else {
					kit.Icon("ChevronRight", 14)
				}
			})
			kit.ClientIcon(d.ID, 18)
			ui.Text(d.Name).Style(kit.Heading, kit.NoWrap)
			ui.Show(func() bool { return l.m.Config.Get().IsHostDisabled(d.ID) }, func() {
				kit.Tag("Hook 已停用", theme.InkSoft)
			})
			ui.Dynamic(func() {
				path := strings.TrimSpace(draft.Get())
				if l.sourceChanged(d.ID) {
					if path == "" && !l.hasExtraDraft(d.ID) && hasDirectory(l.m.Config.Get(), d.ID) {
						kit.Tag("待移除", theme.Warning)
					} else {
						kit.Tag("待保存", theme.Info)
					}
				}
			})
			ui.Text(func() string {
				st := status.Get()
				if st.CheckedAt == 0 && st.Pending > 0 {
					return fmt.Sprintf("待整理 %d 条", st.Pending)
				}
				if st.CheckedAt == 0 {
					return ""
				}
				return fmt.Sprintf("检查 %s · 待整理 %d 条", kit.Date(st.CheckedAt), st.Pending)
			}).Style(kit.Fill, kit.OneLine, kit.Small, s.TextAlign(s.End))
			ui.DynamicOn(func() string { return status.Get().State }, func(state string) {
				name, tone := sourceState(state)
				if state == "scanning" {
					kit.Spinner(13)
				}
				kit.Tag(name, tone)
			})
		})
		ui.Show(func() bool {
			return strings.TrimSpace(draft.Get()) != "" || l.hasExtraDraft(d.ID)
		}, func() {
			ui.Switch(l.bools["collector.extract."+d.ID], "参与提炼").Label(d.Name + " 参与提炼").
				Tooltip("控制此客户端全部会话目录是否用于提炼记忆，关闭后仍会采集并可检索原文")
		})
	})
	ui.Show(isOpen, func() {
		ui.Column().Style(s.Gap(6), s.Padding(4, 8, 10, 8)).Children(func() {
			l.editor(d, draft)
			ui.Dynamic(func() { l.details(d, status.Get()) })
		})
	})
}

func (l *sourceList) editor(d app.SourceSpec, draft *ui.Signal[string]) {
	ui.Row().Style(kit.Line).Children(func() {
		ui.Text("目录参考  "+d.Example).Style(kit.Small, kit.Fill)
		defaultRoots(d.ID, draft)
	})
	ui.Row().Style(kit.Line).Children(func() {
		ui.TextInput(draft).Placeholder("选择或填入绝对路径").Label("对话来源：" + d.Name).Style(kit.Fill).Tooltip(draft)
		kit.Button("选择", func() {
			path, err := pickSourceDir(d.Name)
			if err != nil {
				kit.Fail(l.c, "选择目录失败", err)
			} else if path != "" {
				draft.Set(path)
			}
		}, kit.ButtonOptions{Small: true}).Label("选择 " + d.Name + " 目录")
		kit.Button("清空", func() { draft.Set("") }, kit.ButtonOptions{Small: true, Variant: kit.Ghost}).
			Disabled(func() bool { return draft.Get() == "" }).Tooltip("清空并保存后停止读取此目录，不删除原始会话")
	})
	if app.SupportsExtraRoots(d.ID) {
		l.extraEditor(d, draft)
	}
}

func (l *sourceList) details(d app.SourceSpec, st app.SourceStatus) {
	switch st.State {
	case "unauthorized", "off", "":
		return
	case "unavailable":
		ui.Text("请检查目录位置和访问权限，再重新扫描。").Style(kit.Small, s.TextColor(theme.Danger))
	case "partial":
		ui.Text("部分记录读取失败。已保留读取进度，可稍后重试。").Style(kit.Small, s.TextColor(theme.Warning))
	case "empty":
		if st.Files > 0 {
			ui.Text("已找到文件，尚未读到可显示的问答。").Style(kit.Small)
		} else {
			ui.Text("未找到支持的会话文件，请核对目录或导出格式。").Style(kit.Small)
		}
	}
	ui.Row().Style(kit.Line).Children(func() {
		added := kit.Date(st.AddedAt)
		if added == "" {
			added = "暂无"
		}
		ui.Text(fmt.Sprintf("上次新增 %s · %d 个文件 · 未归属 %d 条 · %d 项异常", added, st.Files, st.Unassigned, st.Errors)).Style(kit.Small, kit.Fill)
		kit.Button("重新扫描", func() { l.scan(d) }, kit.ButtonOptions{Icon: "RefreshCw", Small: true}).
			Disabled(func() bool { return st.State == "scanning" || l.scanning.Get() != "" || l.dirty() }).
			Tooltip("仅核对此来源的已保存目录。更改设置后请先保存或还原")
	})
}

func (l *sourceList) scan(d app.SourceSpec) {
	l.scanning.Set(d.ID)
	svc := l.m.Svc
	kit.Async(l.c, func() (struct{}, error) {
		return struct{}{}, svc.RescanSource(l.ctx, d.ID)
	}, func(_ struct{}, err error) {
		if l.ctx.Err() != nil {
			return
		}
		l.scanning.Set("")
		l.m.Reload()
		if err != nil {
			kit.Fail(l.c, d.Name+" 扫描未完成", err)
		}
	})
}
