package shell

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/gui/views/memories"
	"github.com/Zker67/pro-memory/gui/views/settings"
	"github.com/Zker67/pro-memory/pkg/app"
)

// search is the palette of Ctrl+K: with nothing typed, the actions, pages, views and recent projects;
// as the user types, the memories matching it (searched off the main thread), the projects, and last
// a quick capture of what was typed.
func search(m *model.Model, pal *command.State) {
	c := ui.Current()
	hits := ui.NewSignalFunc[[]app.Fact](nil, nil)
	hitsFor := ui.NewSignal("")
	var cancel func()
	seq := 0
	ui.Watch(pal.Query.Get, func(q, _ string) {
		if cancel != nil {
			cancel()
			cancel = nil
		}
		q = strings.TrimSpace(q)
		if q == "" || app.ExactQueryProblem(q) != "" {
			hits.Set(nil)
			hitsFor.Set(q)
			return
		}
		cancel = c.After(250*time.Millisecond, func() {
			cancel = nil
			seq++
			mine := seq
			kit.Async(c, func() (app.FactPage, error) {
				return m.Svc.QueryFacts(context.Background(), app.FactQuery{View: app.ViewAll, Text: q, Sort: app.SortRelevance, Limit: 15})
			}, func(p app.FactPage, err error) {
				if mine != seq || err != nil {
					return
				}
				hits.Set(p.Facts)
				hitsFor.Set(q)
			})
		})
	})

	items := ui.NewMemoFunc(func() []command.Item {
		q := strings.TrimSpace(pal.Query.Get())
		var out []command.Item
		busy := m.SyncBusy.Get() != ""
		svcEnabled := m.ServiceStatus.Get().Enabled
		svcTitle := "关闭记忆服务"
		if !svcEnabled {
			svcTitle = "启动记忆服务"
		}
		actions := []command.Item{
			{ID: "add", Title: "新建记忆", Detail: "操作", Keywords: "add new fact 新建 记下"},
			{ID: "toggle-service", Title: svcTitle, Detail: "服务 · 全局启停宿主注入与后台整理", Keywords: "service stop start toggle 关闭 启动 服务"},
			{ID: "service-settings", Title: "服务与宿主设置", Detail: "设置 · 开机自启与按 Agent 开关", Keywords: "service host claude codex autostart 开机 自启 宿主"},
			{ID: "sync", Title: "立即整理", Detail: "操作 · 把新对话提炼进记忆", Keywords: "sync consolidate", Disabled: busy},
			{ID: "retry", Title: "恢复挂起批次", Detail: "操作", Keywords: "retry failed paused", Disabled: busy},
			{ID: "sweep", Title: "重新体检", Detail: "操作", Keywords: "hygiene inspect sweep"},
			{ID: "recall", Title: "召回预演", Detail: "操作 · 模拟一次提问会注入哪些记忆", Keywords: "recall explain preview trace"},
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
		if q == "" {
			out = append(out, actions...)
			out = append(out, pages...)
			if len(projects) > 8 {
				projects = projects[:8]
			}
			return append(out, projects...)
		}
		if hitsFor.Get() == q {
			for _, f := range hits.Get() {
				out = append(out, command.Item{ID: "fact:" + f.ID, Title: clip(f.Content, 60),
					Detail:   "记忆 · " + memories.CategoryName(f.Category) + " · " + m.ScopeName(scopeOf(f)) + " · " + kit.Ago(time.Unix(f.UpdatedAt, 0)),
					Keywords: q + " " + f.Tags})
			}
		}
		out = append(out, projects...)
		out = append(out, pages...)
		return append(out, actions...)
	}, nil)

	command.Palette(pal, items, func(id string) {
		var page int
		switch {
		case id == "add":
			m.Page.Set(model.PageMemories)
			m.AddFactOpen.Set(true)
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
			m.StartSync(c, id == "retry", func(_ string, err error) {
				if err != nil {
					kit.Fail(c, "整理没有完成", fmt.Errorf("%s", model.HumanError(err)))
					return
				}
				kit.Done(c, "整理完成")
			})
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
	})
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
