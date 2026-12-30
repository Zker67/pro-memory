package history

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

var sourceSpecs = app.Sources()

func hostName(id string) string {
	id = app.SourceBase(id)
	for _, spec := range sourceSpecs {
		if spec.ID == id {
			return spec.Name
		}
	}
	return id
}

func projectName(path string) string {
	if path == "" || path == app.HistoryUnassigned {
		return "未归属"
	}
	return filepath.Base(path)
}

func (p *page) sourceSettings() {
	p.configureSource("")
}

func (p *page) sourceState(host string) (string, s.Color) {
	for _, source := range p.m.SyncStatus.Get().Sources {
		if source.Host != host {
			continue
		}
		switch source.State {
		case "unavailable":
			return "不可用", theme.Warning
		case "partial":
			return "有缺口", theme.Warning
		case "empty":
			return "暂无会话", theme.InkMuted
		case "scanning":
			return "采集中", theme.Info
		case "waiting":
			return "待扫描", theme.InkMuted
		case "ok":
			if source.CheckedAt > 0 {
				return kit.Ago(time.Unix(source.CheckedAt, 0)), theme.InkMuted
			}
		}
	}
	return "", theme.InkMuted
}

var dateChoices = []struct {
	days  int
	label string
}{{0, "全部时间"}, {1, "近 24 小时"}, {7, "近 7 天"}, {30, "近 30 天"}, {90, "近 90 天"}}

type activeFilter struct {
	label, tip   string
	lead, remove func()
}

func compactLabel(s string, limit int) string {
	r := []rune(s)
	if len(r) > limit {
		return string(r[:limit-1]) + "…"
	}
	return s
}

func (p *page) activeFilters() []activeFilter {
	var out []activeFilter
	if p.favorites.Get() {
		out = append(out, activeFilter{label: "收藏", remove: func() { p.favorites.Set(false) }})
	}
	if p.includeMirrors.Get() {
		out = append(out, activeFilter{label: "含客户端副本", tip: "同时显示其他客户端保存的同一会话。仅影响查阅，不重复提炼。", lead: func() { kit.Icon("Copy", 13) }, remove: func() { p.includeMirrors.Set(false) }})
	}
	if host := p.host.Get(); host != "" {
		out = append(out, activeFilter{label: hostName(host),
			lead: func() { kit.ClientIcon(app.SourceBase(host), 14) }, remove: func() { p.host.Set("") }})
	}
	if path := p.project.Get(); path != "" {
		out = append(out, activeFilter{label: compactLabel(projectName(path), 20), tip: path,
			lead: func() { kit.Icon("Folder", 13) }, remove: func() { p.project.Set("") }})
	}
	if state := p.archive.Get(); state != "" {
		label := "未归档"
		if state == "archived" {
			label = "已归档"
		}
		out = append(out, activeFilter{label: label, remove: func() { p.archive.Set("") }})
	}
	if days := p.days.Get(); days > 0 {
		for _, d := range dateChoices {
			if days == d.days {
				out = append(out, activeFilter{label: d.label, remove: func() { p.days.Set(0) }})
				break
			}
		}
	}
	if q := strings.TrimSpace(p.query.Get()); q != "" {
		label := compactLabel(strings.Join(strings.Fields(q), " "), 14)
		var tip string
		if label != q {
			tip = q
		}
		out = append(out, activeFilter{label: "搜索「" + label + "」", tip: tip, remove: func() { p.query.Set("") }})
	}
	return out
}

func (p *page) tools() {
	kit.FilterBar(p.query, "搜索会话原文…", p.active, func() {
		kit.BarButton("ArrowUpDown", "排序", nil, nil).PopoverMenuButton(func(m *ui.Menu) {
			for _, o := range []struct{ key, name string }{{"", "最近活跃"}, {"created", "创建时间"}, {"messages", "消息数量"}} {
				m.Item(o.name).Radio(p.sort.Peek() == o.key).OnClick(func() { p.sort.Set(o.key) })
			}
			m.Separator()
			m.Item("降序").Radio(!p.asc.Peek()).OnClick(func() { p.asc.Set(false) })
			m.Item("升序").Radio(p.asc.Peek()).OnClick(func() { p.asc.Set(true) })
		})
	})
	ui.Row().Style(kit.Line, s.Gap(0), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Line)).Children(func() {
		kit.ChipBar(p.archive, func() []kit.ChipOption {
			return []kit.ChipOption{{Key: "", Label: "全部会话"}, {Key: "active", Label: "未归档"}, {Key: "archived", Label: "已归档"}}
		}).Style(kit.Fill, s.NoShrink(false), s.BorderWidth(0))
		ui.Show(kit.Narrow(p.c), func() {
			kit.LinkButton("Plug", p.connectionCount, func() {
				p.discover.Set(true)
				p.drawer.Set(true)
			}).Style(s.MarginRight(6)).Tooltip("查看支持的客户端")
		})
	})
	kit.MetaRow(func() {
		ui.Show(kit.Narrow(p.c), func() { kit.LinkButton("Menu", "目录", func() { p.drawer.Set(true) }) })
		ui.Text(func() string {
			if p.loading.Get() {
				return "查询中…"
			}
			if p.listErr.Get() {
				return "查询失败"
			}
			return fmt.Sprintf("%d 个会话", p.list.Get().Total)
		}).Style(kit.Fill, kit.OneLine)
	}, func() {
		ui.Show(func() bool { return p.list.Get().MirrorSources && !p.includeMirrors.Get() }, func() {
			kit.LinkButton("Copy", "查看副本", func() { p.includeMirrors.Set(true) }).Tooltip("同一会话默认只显示一份。展开其他客户端的副本，可查找其中独有的消息。")
		})
		kit.LinkButton("CalendarClock", func() string {
			for _, o := range dateChoices {
				if p.days.Get() == o.days {
					return o.label
				}
			}
			return ""
		}, nil).PopoverMenuButton(func(m *ui.Menu) {
			for _, o := range dateChoices {
				m.Item(o.label).Radio(p.days.Peek() == o.days).OnClick(func() { p.days.Set(o.days) })
			}
		})
		p.refreshButton()
	})
	filters := ui.NewMemoFunc(p.activeFilters, nil)
	kit.FilterPills(func() bool { return len(filters.Get()) > 0 }, func() {
		ui.Dynamic(func() {
			for _, f := range filters.Get() {
				pill := kit.FilterPillButton(f.label, f.lead, f.remove)
				if f.tip != "" {
					pill.Tooltip(f.tip)
				}
			}
			if len(filters.Get()) > 1 {
				kit.LinkButton("", "清除全部筛选", p.clear)
			}
		})
	})
	ui.Dynamic(func() {
		ss := p.m.SyncStatus.Get()
		if ss.LoadError != "" {
			kit.Notice("TriangleAlert", theme.Warning, func() string { return ss.LoadError }, nil)
			return
		}
		gaps, _ := p.indexStatus()
		if len(gaps) == 0 {
			return
		}
		warning := gaps[0] + " 的记录可能不完整"
		if len(gaps) > 1 {
			warning = fmt.Sprintf("%d 个来源的记录可能不完整", len(gaps))
		}
		kit.Notice("TriangleAlert", theme.Warning, func() string { return warning }, func() {
			kit.LinkButton("", "检查", func() { p.configureSource(p.host.Peek()) })
		})
	})
	p.refreshStatus()
}

func (p *page) indexStatus() (gaps []string, indexing bool) {
	host := p.host.Get()
	for _, src := range p.m.SyncStatus.Get().Sources {
		if host != "" && host != src.Host {
			continue
		}
		switch src.State {
		case "partial", "unavailable":
			gaps = append(gaps, hostName(src.Host))
		case "waiting", "scanning":
			indexing = true
		}
	}
	return gaps, indexing
}

var small = kit.ButtonOptions{Small: true, Variant: kit.Ghost}

func (p *page) listPane() {
	p.tools()
	ui.Column().Style(kit.Fill, s.Width(s.Fill)).Children(func() {
		ui.Show(func() bool { return len(p.list.Get().Threads) == 0 }, func() {
			ui.Dynamic(p.empty)
		}, func() {
			today := localCalendar(p.c)
			l := ui.List(func() []app.HistoryThread { return p.list.Get().Threads }, func(t app.HistoryThread) app.HistoryThread { return t },
				func(t app.HistoryThread, r ui.ListRow) {
					p.groupHeading(r, today)
					p.row(t, r)
				}).
				Select(p.selected).RowLabel(func(t app.HistoryThread) string { return t.Title }).Label("会话列表")
			l.Style(kit.Fill, s.Width(s.Fill))
			// After reordering, keep the chosen row visible even when its
			// value and the page number did not change.
			ui.Watch(func() int {
				page := p.list.Get()
				t := p.selected.Peek()
				for i, row := range page.Threads {
					if row.Session == t.Session && row.Host == t.Host {
						return i
					}
				}
				return -1
			}, func(index, _ int) {
				if index >= 0 {
					l.ScrollTo(index, 0)
				}
			})
			// The calendar heading spans the pane and keeps its own background
			// when the row immediately beneath it is selected.
			kit.ChosenRows(l).RowStyle(s.Of(kit.ListRowStyle, s.Padding(0), s.Gap(0)))
		})
	})
	ui.Show(func() bool { return p.list.Get().Total > threadLimit }, func() {
		pageBar(func() string {
			page := p.list.Get()
			return fmt.Sprintf("%d–%d / %d", page.Offset+1, page.Offset+len(page.Threads), page.Total)
		}, func() { p.goPage(p.list.Peek().Offset - threadLimit) }, func() { p.goPage(p.list.Peek().Offset + threadLimit) },
			func() bool { return p.list.Get().Offset == 0 }, func() bool { return p.list.Get().Offset+threadLimit >= p.list.Get().Total })
	})
}

func (p *page) empty() {
	cfg := p.m.Config.Get()
	gaps, indexing := p.indexStatus()
	filtered := strings.TrimSpace(p.query.Get()) != "" || p.days.Get() != 0 || p.project.Get() != "" || p.archive.Get() != "" || p.favorites.Get()
	var note string
	switch {
	case p.loading.Get():
		kit.Skeleton(5)
		return
	case p.listErr.Get():
		kit.EmptyState("TriangleAlert", "会话列表读取失败", func() {
			kit.Button("重新加载", func() { p.load(ui.Untrack(p.request), 0) }, small)
		})
		return
	case p.clients.Get().unknown:
		note = "无法确认来源授权"
	case !cfg.Service.Enabled:
		note = "记忆服务已关闭"
	case cfg.Collector.Mode == "off":
		note = "会话采集已关闭"
	case len(p.clients.Get().active) == 0:
		note = "还没有启用对话来源"
	case len(gaps) > 0:
		note = "来源读取不完整，暂时无法确认结果"
	case indexing || p.refreshing.Get():
		note = "正在建立会话索引…"
	case p.favorites.Get() && p.list.Get().FavoriteCount == 0:
		kit.EmptyState("Star", "还没有收藏会话", func() {
			kit.Button("查看全部会话", p.clear, small)
		})
		return
	case filtered:
		title := "没有匹配的会话"
		if p.list.Get().MirrorSources && !p.includeMirrors.Get() {
			title = "没有匹配的会话，可查看客户端副本"
		}
		kit.EmptyState("Search", title, func() { kit.Button("清除筛选", p.clear, small) })
		return
	case p.list.Get().MirrorSources && !p.includeMirrors.Get() && p.host.Get() != "":
		note = "同一会话默认只显示一份，可查看副本"
	default:
		note = "尚未收录会话"
	}
	kit.EmptyState("Inbox", note, func() {
		if filtered {
			kit.Button("清除筛选", p.clear, small)
		}
		kit.Button("设置对话来源", func() { p.configureSource(p.host.Peek()) }, kit.ButtonOptions{Icon: "Plug", Small: true})
	})
}

func (p *page) row(t app.HistoryThread, r ui.ListRow) {
	r.Element().ContextMenu(func(menu *ui.Menu) {
		star, pin := "收藏会话", "置顶会话"
		if t.Favorite {
			star = "取消收藏"
		}
		if t.Pinned {
			pin = "取消置顶"
		}
		menu.Item(star).Disabled(p.saving.Peek()).OnClick(func() { p.setFlags(t, !t.Favorite, t.Pinned) })
		menu.Item(pin).Disabled(p.saving.Peek()).OnClick(func() { p.setFlags(t, t.Favorite, !t.Pinned) })
		menu.Separator()
		menu.Item("查看同项目会话").OnClick(func() { p.project.Set(t.Project); p.host.Set("") })
		menu.Item("只看 " + hostName(t.Host)).OnClick(func() { p.host.Set(app.SourceBase(t.Host)) })
		menu.Separator()
		menu.Item("复制会话 ID").OnClick(func() { p.copy(t.Session) })
	})
	ui.Column().Style(s.Width(s.Fill), s.Padding(11, 14), s.Gap(5)).Children(func() {
		p.rowContent(t)
	})
}

// Only strip balanced inline markup from the compact preview. Keep exact
// search snippets and code operators, so even punctuation hits remain visible.
var previewMarkup = regexp.MustCompile("`([^`]+)`|\\*\\*([^*]+)\\*\\*")

func previewText(t app.HistoryThread) string {
	if t.Hits > 0 || !strings.ContainsAny(t.Snippet, "`*") {
		return t.Snippet
	}
	return previewMarkup.ReplaceAllString(t.Snippet, "$1$2")
}

func (p *page) rowContent(t app.HistoryThread) {
	mark := func() []string { return []string{strings.TrimSpace(p.query.Get())} }
	ui.Row().Style(kit.Line, s.Gap(5)).Children(func() {
		if t.Pinned {
			kit.Icon("Pin", 13).Style(kit.Soft).Tooltip("已置顶")
		}
		if t.Favorite {
			kit.Icon("Star", 13).Style(s.TextColor(theme.Warning)).Tooltip("已收藏")
		}
		if t.Archived {
			kit.Icon("Archive", 13).Style(kit.Soft).Tooltip("已归档")
		}
		ui.Text(t.Title).Style(kit.Fill, kit.Heading, kit.OneLine).HighlightText(&ui.TextHighlight{Terms: mark}).TooltipTruncated()
		ui.Text(func() string { return kit.Date(sessionTime(t, p.sort.Get())) }).Style(kit.Faint, kit.NoWrap)
	})
	if t.Snippet != "" && t.Snippet != t.Title {
		ui.Text(previewText(t)).Style(kit.Small, s.MaxLines(2)).HighlightText(&ui.TextHighlight{Terms: mark})
	}
	ui.Row().Style(kit.Line, s.FontSize(theme.TextSM), s.TextColor(theme.InkMuted), s.Gap(5)).Children(func() {
		kit.ClientMeta(app.SourceBase(t.Host), hostName(t.Host))
		ui.Text("· "+projectName(t.Project)).Style(kit.Fill, kit.OneLine).Tooltip(t.Project)
		if t.Incomplete {
			kit.Icon("TriangleAlert", 13).Style(s.TextColor(theme.Warning)).Tooltip("记录不完整")
		}
		ui.Text(func() string {
			switch {
			case t.Hits > 0:
				return fmt.Sprintf("命中 %d 条", t.Hits)
			case strings.TrimSpace(p.query.Get()) != "":
				return "标题匹配"
			default:
				return fmt.Sprintf("%d 条", t.Count)
			}
		}).Style(kit.NoWrap)
	})
}
