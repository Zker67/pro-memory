package shell

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/gui/views/settings"
	"github.com/Zker67/pro-memory/pkg/app"
)

// The title bar and Ctrl+K share one palette for results, projects and actions.
func search(m *model.Model, pal *command.State) {
	c := ui.Current()
	ui.Watch(pal.Open.Get, func(open, _ bool) {
		if !open {
			pal.Query.Set("")
		}
	})
	ui.Dialog(pal.Open, func(panel ui.Element) {
		catalog := ui.NewMemoFunc(func() paletteCatalog { return paletteCommands(m) }, nil)
		paletteDialog(panel, m, pal, catalog.Get, func(id string) { runCommand(c, m, id) })
	})
}

type paletteCatalog struct {
	quick, commands, projects []command.Item
}

func paletteCommands(m *model.Model) paletteCatalog {
	busy := m.SyncBlocked()
	svcEnabled := m.ServiceStatus.Get().Enabled
	svcTitle := "关闭记忆服务"
	if !svcEnabled {
		svcTitle = "启动记忆服务"
	}
	quick := []command.Item{
		{ID: "add", Title: "新建记忆", Detail: "操作", Keywords: "add new fact 新建 记下"},
		{ID: "sync", Title: "立即整理", Detail: "操作 · 把新对话提炼进记忆", Keywords: "sync consolidate", Disabled: busy},
		{ID: "recall", Title: "召回预演", Detail: "操作 · 模拟一次提问会注入哪些记忆", Keywords: "recall explain preview trace"},
	}
	actions := []command.Item{
		{ID: "toggle-service", Title: svcTitle, Detail: "服务 · 全局启停宿主注入与后台整理", Keywords: "service stop start toggle 关闭 启动 服务"},
		{ID: "source-settings", Title: "设置对话来源", Detail: "设置 · 选择会话目录和提炼范围", Keywords: "会话来源 采集 目录 conversation history sources"},
		{ID: "service-settings", Title: "服务与宿主设置", Detail: "设置 · 开机自启与按 Agent 开关", Keywords: "service host claude codex autostart 开机 自启 宿主"},
		{ID: "retry", Title: "恢复挂起批次", Detail: "跳过待核对批次", Keywords: "retry failed paused", Disabled: busy || m.SyncStatus.Get().RetryableJobs() == 0},
		{ID: "sweep", Title: "重新体检", Detail: "操作", Keywords: "hygiene inspect sweep"},
		{ID: "scan", Title: "扫描目录登记项目", Detail: "操作", Keywords: "scan projects register"},
		{ID: "settings", Title: "设置", Detail: "操作", Keywords: "settings preferences config", Shortcut: command.Shortcut{Mods: ui.Cmd, Key: ui.KeyComma}},
		{ID: "help", Title: "使用说明", Detail: "操作", Keywords: "help guide", Shortcut: command.Shortcut{Key: ui.KeyF1}},
		{ID: "theme", Title: "切换外观", Detail: "操作 · 跟随系统 / 浅色 / 深色", Keywords: "theme dark light"},
	}
	pages := []command.Item{}
	for i, name := range model.PageNames {
		pages = append(pages, command.Item{ID: fmt.Sprintf("page:%d", i), Title: name, Detail: "页面", Keywords: "page go",
			Shortcut: command.Shortcut{Mods: ui.Cmd, Key: ui.Key1 + ui.Key(i)}})
	}
	pages = append(pages,
		command.Item{ID: "doc:profile", Title: "全局档案", Detail: "记忆 · 开场常驻", Keywords: "global profile"},
		command.Item{ID: "view:trash", Title: "回收站", Detail: "记忆", Keywords: "trash forgotten deleted"},
		command.Item{ID: "organize:log", Title: "整理日志", Detail: "整理", Keywords: "sync log"},
	)
	var projects []command.Item
	for _, p := range m.Projects.Get() {
		if p.Status != app.ProjectActive {
			continue
		}
		projects = append(projects, command.Item{ID: "project:" + p.Key, Title: p.Name, Detail: "项目 · " + p.Root,
			Keywords: p.Aliases + " " + p.Realm + " " + p.Key})
	}
	unified := command.Item{ID: "unified:", Title: "统一检索", Detail: "记忆、原生记忆与历史会话", Keywords: "unified", Shortcut: command.Shortcut{Mods: ui.Cmd | ui.Shift, Key: ui.KeyF}}
	native := command.Item{ID: "native", Title: "原生记忆", Detail: "按客户端查看记忆与指令", Keywords: "native"}
	return paletteCatalog{quick: append([]command.Item{unified, native}, quick...), commands: append(actions, pages...), projects: projects}
}

func (cat paletteCatalog) local(q paletteQuery) []command.Item {
	if q.source == "project" {
		return rankPalette(cat.projects, q.text)
	}
	if q.source != "" && q.source != "command" {
		return nil
	}
	items := append(cat.quick[:len(cat.quick):len(cat.quick)], cat.commands...)
	if q.source == "command" {
		return rankPalette(items, q.text)
	}
	if q.text == "" {
		out := append(cat.quick[:len(cat.quick):len(cat.quick)], cat.projects[:min(8, len(cat.projects))]...)
		return append(out, cat.commands...)
	}
	return rankPalette(append(items, cat.projects...), q.text)
}

func runCommand(c *ui.Context, m *model.Model, id string) {
	var page int
	switch {
	case id == "add":
		go2(m, model.PageMemories)
		m.AddFactOpen.Set(true)
	case id == "native":
		openLibrary(m, "native", "")
	case strings.HasPrefix(id, "unified:"):
		openLibrary(m, "unified", strings.TrimPrefix(id, "unified:"))
	case strings.HasPrefix(id, "transcript:"):
		m.Navigate(model.Target{Page: model.PageHistory, Query: strings.TrimPrefix(id, "transcript:")})
	case strings.HasPrefix(id, "fact:"):
		m.Navigate(model.Target{Page: model.PageMemories, Item: id[len("fact:"):]})
	case strings.HasPrefix(id, "project:"):
		m.Navigate(model.Target{Page: model.PageProjects, Item: id[len("project:"):]})
	case strings.HasPrefix(id, "view:"):
		m.Navigate(model.Target{Page: model.PageMemories, View: id[len("view:"):], AllProjects: true})
	case id == "doc:profile":
		m.Navigate(model.Target{Page: model.PageMemories, View: "boot", Item: model.DocProfile})
	case id == "organize:log":
		m.Navigate(model.Target{Page: model.PageOrganize, View: "log"})
	case id == "sync" || id == "retry":
		m.StartSync(c, id == "retry")
	case id == "sweep":
		m.Reload()
		m.Navigate(model.Target{Page: model.PageOrganize, View: "all"})
	case id == "recall":
		m.RecallOpen.Set(true)
	case id == "scan":
		go2(m, model.PageProjects)
		m.ScanOpen.Set(true)
	case id == "toggle-service":
		next := !m.ServiceStatus.Peek().Enabled
		kit.Async(c, func() (app.ServiceStatus, error) {
			return m.Svc.SetServiceEnabled(next)
		}, func(_ app.ServiceStatus, err error) {
			if err != nil {
				kit.Fail(c, "切换服务状态失败", err)
				return
			}
			m.Reload()
			if next {
				kit.Done(c, "记忆服务已启动")
			} else {
				kit.Done(c, "记忆服务已关闭")
			}
		})
	case id == "source-settings":
		m.OpenSourceSettings("")
	case id == "service-settings":
		m.OpenSettings(settings.TabServiceHooks)
	case id == "settings":
		m.SettingsOpen.Set(true)
	case id == "help":
		m.HelpOpen.Set(true)
	case id == "theme":
		next := map[string]string{theme.ModeSystem: theme.ModeLight, theme.ModeLight: theme.ModeDark, theme.ModeDark: theme.ModeSystem}
		m.Mode.Set(next[m.Mode.Peek()])
		m.SavePrefs()
	default:
		if _, err := fmt.Sscanf(id, "page:%d", &page); err == nil {
			go2(m, model.Page(page))
		}
	}
}

// scopeOf is a fact's scope key: its project, or the global profile.
func scopeOf(f app.Fact) string {
	if f.Scope == "global" || f.ProjectKey == "" {
		return app.GlobalKey
	}
	return f.ProjectKey
}

// clip cuts text to n characters on one line.
func clip(text string, n int) string {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) <= n {
		return text
	}
	r := []rune(text)
	return string(r[:n]) + "…"
}
