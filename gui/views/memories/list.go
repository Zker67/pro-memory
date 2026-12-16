package memories

import (
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

var flagNames = map[string]string{
	app.FlagExpired: "已过期", app.FlagLowAdoption: "低采纳", app.FlagNeverRecalled: "从未召回", app.FlagVerifiedRecently: "近期复核过",
}

var sortNames = []struct{ key, name string }{
	{app.SortUpdated, "最近更新"}, {app.SortCreated, "创建时间"}, {app.SortRecalled, "最近召回"},
	{app.SortUsed, "采纳次数"}, {app.SortAdoption, "采纳率"}, {app.SortLength, "字数"},
}

// sortName is the label of the sort in effect.
func (p *page) sortName() string {
	switch k := p.sort.Get(); {
	case k == app.SortRelevance && strings.TrimSpace(p.query.Get()) != "":
		return "相关度"
	case k == app.SortDeleted || (k == "" && p.view.Get() == viewTrash):
		return "删除时间"
	case k == "" && strings.TrimSpace(p.query.Get()) != "":
		return "相关度"
	default:
		for _, sn := range sortNames {
			if sn.key == k {
				return sn.name
			}
		}
	}
	return "最近更新"
}

// listPane is the list column.
func (p *page) listPane() {
	m := p.m
	narrow := kit.Narrow(p.c)
	filterOpen := ui.NewSignal(false)
	var filterAnchor ui.Element
	kit.FilterBar(p.query, "筛选当前列表…", p.active, func() {
		filterAnchor = kit.BarButton("ListFilter", "筛选", func() { filterOpen.Set(!filterOpen.Peek()) }, func() int {
			n := len(p.flags.Get())
			if p.realm.Get() != "" {
				n++
			}
			return n
		})
		kit.BarButton("Plus", "新建", func() { m.AddFactOpen.Set(true) }, nil).Tooltip("新建记忆")
	})
	p.filterPopover(filterAnchor, filterOpen)
	kit.ChipBar(p.chip, func() []kit.ChipOption {
		counts := p.counts.Get()
		n := func(v int) func() string { return func() string { return fmt.Sprint(v) } }
		out := []kit.ChipOption{{Key: "", Label: "全部", Count: n(counts.All)}}
		for _, c := range app.Categories {
			if counts.ByCategory[c] > 0 || slices.Contains(p.cats.Get(), c) {
				out = append(out, kit.ChipOption{Key: c, Label: CategoryName(c), Count: n(counts.ByCategory[c])})
			}
		}
		if counts.Trash > 0 || p.view.Get() == viewTrash {
			out = append(out, kit.ChipOption{Key: chipTrash, Label: "回收站", Count: n(counts.Trash)})
		}
		return out
	})
	kit.MetaRow(func() {
		ui.Show(narrow, func() {
			kit.LinkButton("Menu", "目录", func() { p.drawer.Set(true) })
		})
		ui.Text(func() string {
			n := len(p.docs.Get()) + p.total.Get()
			more := ""
			if p.hasMore.Get() {
				more = "+"
			}
			if strings.TrimSpace(p.query.Get()) != "" || p.filtersOn() > 0 {
				return fmt.Sprintf("命中 %d%s 条", n, more)
			}
			return fmt.Sprintf("共 %d%s 条", n, more)
		}).Style(kit.OneLine)
	}, func() {
		ui.Show(func() bool { return p.filtersOn() > 0 || strings.TrimSpace(p.query.Get()) != "" }, func() {
			kit.LinkButton("X", "清除筛选", p.clearFilters)
		})
		ui.Show(func() bool { return factView(p.view.Get()) != "" }, func() {
			kit.LinkButton("SquareCheck", func() string {
				if p.batch.Get() {
					return "退出批量"
				}
				return "批量"
			}, func() {
				p.batch.Set(!p.batch.Peek())
				if !p.batch.Peek() && p.cursor.Peek() != "" {
					p.chosen.Replace(p.cursor.Peek())
				}
			})
		})
		kit.LinkButton("ArrowUpDown", p.sortName, nil).PopoverMenuButton(func(mn *ui.Menu) {
			if strings.TrimSpace(p.query.Peek()) != "" {
				mn.Item("相关度").Radio(p.sort.Peek() == app.SortRelevance || p.sort.Peek() == "").OnClick(func() { p.sort.Set(app.SortRelevance) })
			}
			if p.view.Peek() == viewTrash {
				mn.Item("删除时间").Radio(p.sort.Peek() == app.SortDeleted || p.sort.Peek() == "").OnClick(func() { p.sort.Set(app.SortDeleted) })
			}
			for _, sn := range sortNames {
				mn.Item(sn.name).Radio(p.sort.Peek() == sn.key).OnClick(func() { p.sort.Set(sn.key) })
			}
			mn.Separator()
			mn.Item("从高到低").Radio(!p.asc.Peek()).OnClick(func() { p.asc.Set(false) })
			mn.Item("从低到高").Radio(p.asc.Peek()).OnClick(func() { p.asc.Set(true) })
		})
		kit.IconButton("Ellipsis", "更多", nil, kit.ButtonOptions{Variant: kit.Ghost, Small: true}).PopoverMenuButton(func(mn *ui.Menu) {
			mn.Item("召回预演…").OnClick(func() { m.RecallOpen.Set(true) })
		})
	})
	kit.FilterPills(func() bool { return len(p.flags.Get()) > 0 || p.realm.Get() != "" }, func() {
		ui.Dynamic(func() {
			for _, f := range p.flags.Get() {
				kit.FilterPill("状态："+flagNames[f], func() { p.flags.Set(without(p.flags.Peek(), f)) })
			}
			if r := p.realm.Get(); r != "" {
				kit.FilterPill("场域："+r, func() { p.realm.Set("") })
			}
		})
	})
	ui.Show(func() bool { return p.notice.Get() != "" }, func() {
		ui.Row().Style(kit.Line, s.Padding(8, 12), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Line)).Children(func() {
			kit.Icon("Info", 13).Style(kit.Soft)
			ui.Text(p.notice).Style(kit.Small, kit.Fill)
		})
	})
	ui.Column().Style(kit.Fill, s.Width(s.Fill)).Children(func() {
		ui.Show(func() bool { return p.loading.Get() && len(p.items.Get()) == 0 }, func() { kit.Skeleton(7) }, func() {
			ui.Show(func() bool { return len(p.items.Get()) == 0 }, func() { p.empty() }, func() { p.rows() })
		})
	})
	ui.Show(func() bool { return p.batch.Get() || p.chosen.Len() > 1 }, func() { p.batchBar() })
}

func without(list []string, v string) []string {
	return slices.DeleteFunc(slices.Clone(list), func(x string) bool { return x == v })
}

func (p *page) empty() {
	ui.Dynamic(p.emptyState)
}

func (p *page) emptyState() {
	switch {
	case p.view.Get() == viewTrash && p.filtersOn() == 0 && strings.TrimSpace(p.query.Get()) == "":
		kit.EmptyState("Trash2", "回收站是空的", nil)
	case p.filtersOn() > 0 || strings.TrimSpace(p.query.Get()) != "":
		kit.EmptyState("Search", "没有匹配的记忆", func() {
			kit.Button("清除筛选", p.clearFilters, kit.ButtonOptions{Small: true, Icon: "X"})
		})
	default:
		kit.EmptyState("Brain", "这里还没有记忆", func() {
			kit.Button("新建记忆", func() { p.m.AddFactOpen.Set(true) }, kit.ButtonOptions{Small: true, Icon: "Plus"})
		})
	}
}

// rows is the list itself.
func (p *page) rows() {
	l := ui.List(p.items, func(it item) string { return it.Key }, func(it item, r ui.ListRow) {
		p.row(it, r)
	}).Select(p.cursor).SelectMany(p.chosen).Label("记忆列表")
	l.Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
	kit.ChosenRows(l)
	l.EndReached(func(int) {
		if p.hasMore.Peek() && !p.loading.Peek() {
			p.load(ui.Untrack(p.q), len(p.facts.Peek()))
		}
	})
	p.list = l
	ui.Watch(p.cursor.Get, func(key, _ string) {
		if key == "" {
			return
		}
		for _, it := range p.items.Peek() {
			if it.Key == key {
				if p.subject.Peek().Key != key {
					if p.editing.Peek() && !p.leaveEdit() {
						return
					}
					p.subject.Set(it)
				}
				return
			}
		}
	})
}

// row is one row of the list: a document or a fact.
func (p *page) row(it item, r ui.ListRow) {
	chosen := r.Selected
	muted := func(c s.Color) s.Attr { return kit.OnRow(chosen, c, theme.OnSelectedMuted) }
	if it.Doc == "" {
		f := it.Fact
		facts := func() []app.Fact {
			if p.chosen.PeekHas(it.Key) && p.chosen.PeekLen() > 1 {
				return p.chosenFacts()
			}
			return []app.Fact{f}
		}
		r.Element().ContextMenu(func(mn *ui.Menu) { p.factMenu(mn, facts()) })
	}
	ui.Row().Style(s.Align(s.Start), s.Gap(10), s.Width(s.Fill)).Children(func() {
		ui.Show(func() bool { return p.batch.Get() && it.Doc == "" }, func() {
			ui.ButtonBase().Label("选择").FocusRing(false).Style(s.Width(16), s.Height(16), s.MarginTop(2), s.NoShrink(true), s.BorderWidth(1),
				s.BorderColor(func() s.Color {
					if chosen() {
						return theme.OnSelected
					}
					return theme.LineStrong
				}), s.Align(s.Center), s.Justify(s.Center)).OnClick(func() { p.chosen.Toggle(it.Key) }).Children(func() {
				ui.Show(func() bool { return p.chosen.Has(it.Key) }, func() { kit.Icon("Check", 12) })
			})
		})
		switch it.Doc {
		case "":
			kit.RowIcon(categoryIcon(it.Fact.Category), categoryTone(it.Fact.Category))
		case docIndex:
			kit.RowIcon("Bookmark", theme.Info)
		case docProfile:
			kit.RowIcon("Globe", theme.Info)
		default:
			kit.RowIcon("FileText", theme.Info)
		}
		ui.Column().Style(kit.Fill, s.Gap(4)).Children(func() {
			if it.Doc != "" {
				p.docRow(it, chosen, muted)
				return
			}
			p.factRow(it.Fact, chosen, muted)
		})
	})
}

func (p *page) docRow(it item, chosen func() bool, muted func(s.Color) s.Attr) {
	ui.Row().Style(kit.Line, s.Gap(8)).Children(func() {
		ui.Text(it.Name).Style(s.FontSize(theme.TextBase), s.FontWeight(s.Medium), kit.Fill, kit.OneLine)
	})
	ui.Row().Style(kit.Line, s.Gap(5), s.FontSize(theme.TextSM)).Children(func() {
		label := "全文常驻"
		if it.Doc == docIndex {
			label = "目录常驻"
		}
		meta := label
		if it.MaxLines > 0 {
			meta += fmt.Sprintf(" · %d/%d 行 · %s", it.Lines, it.MaxLines, kib(it.Bytes))
		} else {
			meta += fmt.Sprintf(" · %d 行", it.Lines)
		}
		ui.Text(meta).Style(kit.OneLine, s.TextColor(func() s.Color {
			switch {
			case chosen():
				return theme.OnSelectedMuted
			case it.MaxLines > 0 && it.Lines > it.MaxLines:
				return theme.Warning
			}
			return theme.InkMuted
		}))
	})
}

func (p *page) factRow(f app.Fact, chosen func() bool, muted func(s.Color) s.Attr) {
	m := p.m
	ui.Text(f.Content).Style(s.FontSize(theme.TextBase), s.LineHeight(1.5), s.MaxLines(2), s.Width(s.Fill))
	ui.Row().Style(kit.Line, s.Gap(5), s.FontSize(theme.TextSM), s.MinWidth(0)).Children(func() {
		parts := []string{CategoryName(f.Category)}
		if p.project.Peek() == "" {
			parts = append(parts, m.ScopeName(scopeOf(f)))
		}
		parts = append(parts, ago(f.UpdatedAt))
		ui.Text(strings.Join(parts, " · ")).Style(kit.NoWrap, muted(theme.InkMuted))
		if f.Status == app.StatusDeleted {
			ui.Text("· 遗忘于 "+ago(f.DeletedAt)).Style(kit.NoWrap, muted(theme.InkMuted))
		}
		if f.IsExpiredPlanned(nowUnix()) {
			ui.Text("· 已过期").Style(kit.NoWrap, kit.OnRow(chosen, theme.Warning, theme.OnSelected))
		}
		if f.RecalledCount >= 5 && f.UsedCount == 0 {
			ui.Text("· 低采纳").Style(kit.NoWrap, muted(theme.InkMuted))
		}
		ui.Show(func() bool { return len(m.Pending.Get().ByFact[f.ID]) > 0 }, func() {
			ui.Text(func() string { return fmt.Sprintf("· 待处理 %d", len(m.Pending.Get().ByFact[f.ID])) }).
				Style(kit.NoWrap, kit.OnRow(chosen, theme.Danger, theme.OnSelected))
		})
		if f.RecalledCount > 0 {
			ui.Text(fmt.Sprintf("· 采纳 %d / 注入 %d", f.UsedCount, f.RecalledCount)).Style(kit.OneLine, muted(theme.InkFaint))
		}
	})
}

func tagList(tags string) []string {
	var out []string
	for t := range strings.SplitSeq(tags, ",") {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// batchBar acts on the rows chosen.
func (p *page) batchBar() {
	kit.BatchBar(func() string { return fmt.Sprintf("已选 %d 条", p.chosen.Len()) }, func() {
		ui.Show(func() bool { return p.view.Get() == viewTrash }, func() {
			kit.Button("恢复", func() { p.restore(ids(p.chosenFacts()), false) }, kit.ButtonOptions{Small: true, Icon: "Undo2"})
		}, func() {
			kit.Button("复核续期", func() { p.verify(p.chosenFacts()) }, kit.ButtonOptions{Small: true, Icon: "BadgeCheck"})
			kit.Button("改分类", nil, kit.ButtonOptions{Small: true}).PopoverMenuButton(func(mn *ui.Menu) {
				for _, c := range app.Categories {
					mn.Item(CategoryName(c)).OnClick(func() { p.recategorize(p.chosenFacts(), c) })
				}
			})
			kit.Button("移动到", nil, kit.ButtonOptions{Small: true}).PopoverMenuButton(func(mn *ui.Menu) { p.ownerItems(mn, p.chosenFacts()) })
			kit.Button("遗忘…", func() { p.askForget(p.chosenFacts()) }, kit.ButtonOptions{Small: true, Variant: kit.Danger})
		})
		kit.IconButton("X", "取消选择", func() {
			p.batch.Set(false)
			p.chosen.Replace(p.cursor.Peek())
		}, kit.ButtonOptions{Small: true})
	})
}

// filterPopover is the panel of 筛选: states and realms (the categories are the chips).
func (p *page) filterPopover(anchor ui.Element, open *ui.Signal[bool]) {
	m := p.m
	ui.PopoverBase(anchor, open, func(panel ui.Element) {
		panel.Style(kit.PopoverPanel, s.Width(360), s.Padding(0), s.Gap(0))
		ui.Row().Style(kit.Line, s.Padding(10, 12), s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Line)).Children(func() {
			ui.Text("筛选").Style(kit.Heading, kit.Fill)
			kit.LinkButton("", "清除", func() { p.flags.Set(nil); p.realm.Set("") })
		})
		ui.Column().Style(s.Padding(10, 12, 12, 12), s.Gap(12)).Children(func() {
			group := func(title string, fn func()) {
				ui.Column().Style(s.Gap(6)).Children(func() {
					ui.Text(title).Style(kit.Label)
					ui.Row().Style(s.Wrap(true), s.Gap(6), s.GapY(6)).Children(fn)
				})
			}
			group("状态", func() {
				for _, f := range []string{app.FlagExpired, app.FlagLowAdoption, app.FlagNeverRecalled, app.FlagVerifiedRecently} {
					chip(flagNames[f], func() bool { return slices.Contains(p.flags.Get(), f) }, func() {
						if slices.Contains(p.flags.Peek(), f) {
							p.flags.Set(without(p.flags.Peek(), f))
						} else {
							p.flags.Set(append(slices.Clone(p.flags.Peek()), f))
						}
					})
				}
			})
			ui.Show(func() bool { return len(m.Realms()) > 0 }, func() {
				group("场域", func() {
					ui.Dynamic(func() {
						for _, r := range m.Realms() {
							chip(r, func() bool { return p.realm.Get() == r }, func() {
								if p.realm.Peek() == r {
									p.realm.Set("")
								} else {
									p.realm.Set(r)
								}
							})
						}
					})
				})
			})
		})
	}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 4})
}

// chip is a toggle in the filter panel: inverted while on.
func chip(label string, on func() bool, toggle func()) {
	ui.ButtonBase().Label(label).FocusRing(false).Style(kit.Line, s.Height(24), s.Padding(0, 8), s.FontSize(theme.TextSM), s.Cursor(s.CursorPointer),
		s.BorderWidth(1), s.BorderColor(theme.Line), s.Background(theme.Sheet), s.TextColor(theme.InkSoft),
		s.Hover(s.BorderColor(theme.LineStrong), s.TextColor(theme.Ink)),
		s.Radius(999), s.When(on, s.Background(theme.Selected), s.TextColor(theme.Ink), s.BorderColor(theme.LineStrong), s.FontWeight(s.Semibold))).
		Checked(on).OnClick(toggle).Children(func() { ui.Text(label).Style(kit.NoWrap) })
}

func nowUnix() int64 { return time.Now().Unix() }
