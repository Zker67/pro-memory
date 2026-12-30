package shell

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/gui/views/memories"
	"github.com/Zker67/pro-memory/pkg/app"
)

var paletteTypes = []struct{ key, label string }{
	{"", "全部"}, {"memory", "记忆"}, {"native", "原生记忆"}, {"history", "历史会话"}, {"project", "项目"}, {"command", "命令"},
}

func sourceIcon(source string) string {
	switch source {
	case "":
		return "Layers"
	case "memory", "fact":
		return "Brain"
	case "profile":
		return "Globe"
	case "native":
		return "BookOpen"
	case "history":
		return "History"
	case "project":
		return "FolderTree"
	default:
		return "Command"
	}
}

func commandRow(it command.Item) paletteRow {
	id, _, _ := strings.Cut(it.ID, ":")
	icon := sourceIcon(id)
	switch id {
	case "unified":
		icon = "Search"
	case "doc":
		icon = "Globe"
	case "add":
		icon = "Plus"
	case "settings", "service-settings", "source-settings":
		icon = "Settings"
	case "sync":
		icon = "ListChecks"
	case "recall":
		icon = "Brain"
	}
	return paletteRow{Item: it, icon: icon}
}

// The full search stays in the same place as asynchronous hits arrive.
// Only an exact command or project takes precedence over it on Enter.
func paletteRows(m *model.Model, q paletteQuery, local []command.Item, data paletteResults) []paletteRow {
	var rows []paletteRow
	appendLocal := func(items []command.Item) {
		for _, it := range items {
			rows = append(rows, commandRow(it))
		}
	}
	if q.localOnly() || q.text == "" && q.source == "" {
		appendLocal(local)
		return rows
	}
	if len(local) > 0 && (strings.EqualFold(local[0].Title, q.text) || strings.EqualFold(local[0].Keywords, q.text)) {
		appendLocal(local[:1])
		local = local[1:]
	}
	pr := memories.CurrentWorkspace(m)
	target := pr.SearchTarget(q.text, q.source, app.SharedFindHit{})
	title := "统一检索"
	if q.text != "" {
		title += "「" + clip(q.text, 32) + "」"
	}
	detail := "查看全部结果与筛选条件"
	if q.source != "" {
		detail = "在完整检索中筛选此来源"
	}
	if data.query == q && !data.loading && q.text != "" && len(data.matches) == 0 && len(data.facts) == 0 {
		detail = "没有匹配片段，可打开完整检索调整范围"
	}
	if data.query == q && data.partial {
		detail = "部分来源不可用，打开完整检索查看"
	}
	if pr.Key == "" && q.source == "history" {
		detail = "请选择项目或在完整检索中切换到全部会话"
	}
	rows = append(rows, paletteRow{Item: command.Item{ID: "search", Title: title, Detail: detail}, icon: "Search", target: &target})
	if data.query == q {
		rows = append(rows, data.matches...)
	}
	n := min(2, len(local))
	appendLocal(local[:n])
	if q.source == "" {
		rows = append(rows, paletteRow{Item: command.Item{ID: "transcript:" + q.text, Title: "在会话原文中查找「" + clip(q.text, 32) + "」", Detail: "会话"}, icon: "History"})
		if data.query == q {
			rows = data.appendFacts(rows, m)
		}
	}
	appendLocal(local[n:])
	return rows
}

func paletteDialog(panel ui.Element, m *model.Model, pal *command.State, catalog func() paletteCatalog, run func(string)) {
	panel.Label(pal.Label).Style(s.Width(pal.Width), s.MaxWidth(s.Percent(96)), s.Height(pal.Height), s.MaxHeight(s.Percent(94)), s.Padding(0), s.Gap(0), s.Radius(theme.RadiusXL), s.Background(theme.Paper), s.Overflow(s.Clip), s.Font(theme.Font))
	filter := ui.NewSignal("")
	query := ui.NewMemo(func() paletteQuery { return parsePalette(pal.Query.Get(), filter.Get()) })
	local := ui.NewMemoFunc(func() []command.Item { return catalog().local(query.Get()) }, slices.Equal)
	results := watchResults(m, pal.Open, query.Get)
	rows := ui.NewMemoFunc(func() []paletteRow { return paletteRows(m, query.Get(), local.Get(), results.Get()) }, nil)
	chosen := ui.NewSignal("")
	choose := func(id string) {
		if !pal.Open.Peek() {
			return
		}
		for _, it := range ui.Untrack(rows.Get) {
			if it.ID == id && !it.Disabled {
				pal.Open.Set(false)
				if it.target != nil {
					m.Navigate(*it.target)
				} else {
					run(id)
				}
				return
			}
		}
	}

	var input *ui.TextInputElement
	ui.Row().Style(kit.Line, s.Padding(0, 18), s.Height(58), s.NoShrink(true), s.Gap(10)).Children(func() {
		kit.Icon("Search", 18).Style(kit.Soft)
		input = ui.TextInput(pal.Query).Placeholder(pal.Placeholder).OnSubmit(func() { choose(chosen.Peek()) })
		input.Label("搜索").Role(ui.RoleComboBox).Focus()
		input.AutoComplete(ui.AutoCompleteList).HasPopup(ui.PopupListBox)
		input.FocusRing(false).Style(kit.Fill, s.Padding(0, 0, 1, 0), s.Height(38), s.FontSize(theme.TextLG), s.BorderWidth(0), s.Background(theme.Paper))
		ui.Show(func() bool { return results.Get().loading }, func() { kit.Spinner(14) })
		kit.Kbd("Esc")
	})
	// Explicit choices replace typed shortcuts but keep the actual words.
	setType := func(source string) {
		q := ui.Untrack(query.Get)
		if q.source != filter.Peek() {
			pal.Query.Set(q.text)
		}
		filter.Set(source)
		input.Focus()
	}
	paletteTabs(query.Get, setType)
	ui.Box().Style(kit.Divider)
	list := paletteList(rows, chosen, input, choose, pal.EmptyText)
	paletteKeys(panel, list, rows.Get, query.Get, chosen, setType)
	ui.Box().Style(kit.Divider)
	paletteFooter(m, query.Get)
}

func paletteTabs(query func() paletteQuery, setType func(string)) {
	ui.Row().Style(kit.Line, s.Gap(3), s.Padding(0, 12, 10), s.NoShrink(true)).Children(func() {
		for _, tab := range paletteTypes {
			on := func() bool { return query().source == tab.key }
			ui.ButtonBase().Label("筛选："+tab.label).FocusRing(false).Checked(on).Style(kit.Line, s.Gap(6), s.Height(30), s.Padding(0, 12), s.Radius(theme.RadiusMD), s.Cursor(s.CursorPointer), s.TextColor(theme.InkSoft), s.FontSize(theme.TextMD),
				s.Hover(s.Background(theme.Hover), s.TextColor(theme.Ink)), s.When(on, s.Background(theme.Selected), s.TextColor(theme.Ink), s.FontWeight(s.Semibold))).
				OnClick(func() { setType(tab.key) }).Children(func() {
				kit.Icon(sourceIcon(tab.key), 15)
				ui.Text(tab.label).Style(kit.NoWrap)
			})
		}
	})
}

func paletteList(rows *ui.Memo[[]paletteRow], chosen *ui.Signal[string], input *ui.TextInputElement, choose func(string), empty string) *ui.ListElement[paletteRow, string] {
	list := ui.List(rows, func(it paletteRow) string { return it.ID }, func(it paletteRow, r ui.ListRow) {
		r.Element().OnClick(func() { choose(it.ID) }).Disabled(it.Disabled).Description(it.Detail)
		ui.Effect(func() {
			if r.Selected() {
				input.ActiveDescendant(r.Element())
			}
		})
		if it.agent != "" {
			kit.ClientIcon(it.agent, 17)
		} else {
			kit.Icon(it.icon, 17).Style(kit.Soft)
		}
		ui.Column().Style(kit.Fill, s.Gap(2)).Children(func() {
			ui.Text(it.Title).Style(kit.OneLine, s.FontSize(theme.TextBase), s.FontWeight(s.Medium), s.TextColor(theme.Ink))
			ui.Text(it.Detail).Style(kit.OneLine, s.FontSize(theme.TextSM), kit.Soft)
		})
		if it.Shortcut.Key != ui.KeyUnknown {
			kit.Kbd(ui.ShortcutText(it.Shortcut.Mods, it.Shortcut.Key))
		}
	}).Select(chosen).RowLabel(func(it paletteRow) string { return it.Title }).Label("搜索结果")
	input.Controls(list.Element)
	list.Style(kit.Fill, s.Width(s.Fill), s.Padding(6, 8), s.Background(theme.Paper))
	kit.ChosenRows(list).RowHeight(48).RowStyle(s.Of(kit.Line, s.Gap(12), s.Padding(0, 12), s.Radius(theme.RadiusMD), s.Cursor(s.CursorPointer), s.Hover(s.Background(theme.Hover)), s.Checked(s.Background(theme.Selected))))
	ui.Show(func() bool { return len(rows.Get()) == 0 }, func() {
		ui.Text(empty).Style(kit.Small, s.AlignSelf(s.Center), s.MarginBottom(18))
	})
	return list
}

func paletteKeys(panel ui.Element, list *ui.ListElement[paletteRow, string], rows func() []paletteRow, query func() paletteQuery, chosen *ui.Signal[string], setType func(string)) {
	// Preserve keyboard selection through background updates, never across
	// a change of type or keyword. Skip unavailable actions in both directions.
	var previous paletteQuery
	ui.WatchFunc(rows, func(items, _ []paletteRow) {
		q := ui.Untrack(query)
		if q == previous && slices.ContainsFunc(items, func(it paletteRow) bool { return it.ID == chosen.Peek() && !it.Disabled }) {
			return
		}
		previous = q
		chosen.Set("")
		for i, it := range items {
			if !it.Disabled {
				chosen.Set(it.ID)
				list.ScrollTo(i, 0)
				break
			}
		}
	}, nil)
	panel.OnKey(func(k ui.KeyEvent) bool {
		if k.Key == ui.KeyTab && k.Mods&^ui.Shift == 0 {
			src := ui.Untrack(query).source
			for i, tab := range paletteTypes {
				if tab.key == src {
					delta := 1
					if k.Mods == ui.Shift {
						delta = -1
					}
					setType(paletteTypes[(i+delta+len(paletteTypes))%len(paletteTypes)].key)
					break
				}
			}
			return true
		}
		if k.Mods != 0 {
			return false
		}
		dir, steps := 1, 1
		switch k.Key {
		case ui.KeyUp:
			dir = -1
		case ui.KeyDown:
		case ui.KeyPageUp:
			dir, steps = -1, 7
		case ui.KeyPageDown:
			steps = 7
		default:
			return false
		}
		items := ui.Untrack(rows)
		i := slices.IndexFunc(items, func(it paletteRow) bool { return it.ID == chosen.Peek() })
		next := -1
		for i += dir; i >= 0 && i < len(items) && steps > 0; i += dir {
			if !items[i].Disabled {
				next = i
				steps--
			}
		}
		if next >= 0 {
			chosen.Set(items[next].ID)
			list.ScrollTo(next, 0)
		}
		return true
	})
}

func paletteFooter(m *model.Model, query func() paletteQuery) {
	ui.Row().Style(kit.Line, s.Padding(0, 16), s.Height(40), s.NoShrink(true), s.Background(theme.Ground)).Children(func() {
		ui.Text(func() string {
			q := query()
			if q.localOnly() || q.source == "" && q.text == "" {
				return "> 命令　# 项目"
			}
			if pr := memories.CurrentWorkspace(m); pr.Key != "" {
				return "当前项目 · " + pr.Name
			}
			return "仅全局 · 不含历史会话"
		}).Style(kit.Small, kit.Fill, kit.OneLine)
		for _, hint := range [][2]string{{"Tab", "切换类型"}, {"↑ ↓", "选择"}, {"Enter", "打开"}} {
			kit.Kbd(hint[0])
			ui.Text(hint[1]).Style(kit.Small)
		}
	})
}
