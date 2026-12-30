package memories

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (b *nativeWorkbench) listPane() {
	if session := b.fromSession; session != "" {
		kit.LinkButton("Undo2", "返回会话", func() { b.m.Navigate(model.Target{Page: model.PageHistory, View: "resume-history", Item: session}) })
	}
	b.tools()
	b.gaps()
	ui.Show(func() bool { return len(b.result.Get().Items) == 0 }, func() { ui.Dynamic(b.empty) }, b.rows)
}

func (b *nativeWorkbench) tools() {
	submit := func() {
		b.query.Set(strings.TrimSpace(b.draft.Peek()))
		b.revision.Update(func(i int) int { return i + 1 })
	}
	ui.Row().Style(kit.Line, s.Height(40), s.Background(theme.Sheet), s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Line)).Children(func() {
		field := kit.SearchField(b.draft)
		field.Placeholder("搜索原生记忆…").Label("搜索原生记忆").Style(kit.Fill, s.Height(36), s.Background(s.Transparent), s.BorderWidth(0), s.PaddingLeft(30), s.MarginLeft(6))
		field.OnSubmit(submit)
		field.OnTextKey(func(k ui.TextKey) bool {
			if k.Key == ui.KeyEscape && b.draft.Peek() != "" {
				b.draft.Set("")
				return true
			}
			return false
		})
		ui.Shortcut(0, ui.KeySlash, func() { field.Focus(); field.SetTextSelection(0, len(b.draft.Peek())) })
		ui.Watch(b.draft.Get, func(text, _ string) {
			if strings.TrimSpace(text) == "" && b.query.Peek() != "" {
				submit()
			}
		})
		kit.IconButton("ArrowRight", "搜索原生记忆并查询", submit, kit.ButtonOptions{Small: true, Variant: kit.Ghost})
		kit.BarButton("ArrowUpDown", "排序", nil, nil).PopoverMenuButton(func(m *ui.Menu) {
			for _, o := range []struct{ key, name string }{{"", "最近更新"}, {"oldest", "最早更新"}, {"title", "按标题"}} {
				m.Item(o.name).Radio(b.sortBy.Peek() == o.key).OnClick(func() { b.sortBy.Set(o.key) })
			}
		})
	})
	searchDraftHint(b.draft, b.query.Get)
	kit.ChipBar(b.kind, func() []kit.ChipOption {
		return []kit.ChipOption{
			{Key: "memory", Label: "记忆"}, {Key: "summary", Label: "摘要"}, {Key: "instruction", Label: "指令"}, {Key: "document", Label: "文档"}, {Key: "", Label: "全部"},
		}
	})
	dates := []struct {
		days int
		name string
	}{{0, "全部时间"}, {1, "近 24 小时"}, {7, "近 7 天"}, {30, "近 30 天"}, {90, "近 90 天"}}
	kit.MetaRow(func() {
		ui.Show(kit.Narrow(b.c), func() { kit.LinkButton("Menu", "目录", func() { b.drawer.Set(true) }) })
		ui.Text(func() string {
			p := b.result.Get()
			if b.stopped.Get() {
				return "已停止"
			}
			if b.problem.Get() != "" {
				return "查询失败"
			}
			if b.loading.Get() && len(p.Items) == 0 {
				return "读取中…"
			}
			if b.partial() || b.request.ScanOffset > 0 {
				return fmt.Sprintf("已找到 %d 项", p.Total)
			}
			return fmt.Sprintf("%d 项", p.Total)
		}).Style(kit.Fill, kit.OneLine)
	}, func() {
		kit.LinkButton("FolderOpen", "来源", nil).PopoverMenuButton(b.sourceMenu)
		kit.LinkButton("CalendarClock", func() string {
			for _, d := range dates {
				if d.days == b.days.Get() {
					return d.name
				}
			}
			return "全部时间"
		}, nil).PopoverMenuButton(func(m *ui.Menu) {
			for _, d := range dates {
				m.Item(d.name).Radio(d.days == b.days.Peek()).OnClick(func() { b.days.Set(d.days) })
			}
		})
		ui.Show(b.loading.Get, func() {
			kit.IconButton("X", "停止检索", b.stopLoading, kit.ButtonOptions{Small: true, Variant: kit.Ghost})
		}, func() {
			kit.IconButton("RefreshCw", "刷新原生记忆", b.reload, kit.ButtonOptions{Small: true, Variant: kit.Ghost}).Disabled(b.busy.Get)
		})
	})
	b.scopePills()
}

func (b *nativeWorkbench) gaps() {
	ui.Dynamic(func() {
		p := b.result.Get()
		if b.loading.Get() {
			return
		}
		b.sourceStatus()
		if p.DiscoveryIncomplete {
			kit.Notice("TriangleAlert", theme.Warning, func() string { return "部分来源未能确认" }, func() { kit.LinkButton("RefreshCw", "重试", b.reload) })
		}
		if b.pos.returnSearch != nil {
			kit.LinkButton("Undo2", "返回全部结果", func() {
				*b.pos = *b.pos.returnSearch
				b.activate(b.agent.Peek())
			})
		}
		if p.NextScanOffset > 0 || len(b.pos.previous) > 0 {
			ui.Row().Style(kit.Line, s.Padding(4, 10), s.Wrap(true)).Children(func() {
				ui.Text(fmt.Sprintf("第 %d 批 · 本批匹配 %d 条", len(b.pos.previous)+1, p.Total)).Style(kit.Small, kit.Fill)
				if n := len(b.pos.previous); n > 0 {
					kit.LinkButton("ChevronLeft", "上一批", func() {
						prev := b.pos.previous[n-1]
						b.pos.previous = b.pos.previous[:n-1]
						b.changeBatch(prev)
					})
				}
				if p.NextOffset == 0 && p.NextScanOffset > b.request.ScanOffset {
					kit.LinkButton("ChevronRight", "继续扫描", func() { b.resume(b.source.Peek(), p.NextScanOffset) })
				}
			})
		}
		if p.Unavailable > 0 || p.Skipped > 0 || len(p.NativeGaps) > 0 {
			ui.Column().Style(s.Padding(6, 12), s.Gap(4), s.MaxHeight(126)).Children(func() {
				note := "还有来源未查完，可分别继续扫描"
				if p.Unavailable > 0 || p.Skipped > 0 {
					note = fmt.Sprintf("部分结果未显示 · %d 个来源不可用，跳过 %d 项", p.Unavailable, p.Skipped)
				}
				ui.Text(note).Style(kit.Small, s.Width(s.Fill), s.TextColor(theme.Warning))
				ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(84)).Children(func() {
					for _, gap := range p.NativeGaps {
						g := b.grants[gap.Grant]
						if gap.NextScanOffset > 0 {
							kit.LinkButton("ChevronRight", "继续扫描 "+clientName(gap.Agent)+" · "+nativeLocation(g), func() { b.resume(gap.Grant, gap.NextScanOffset) }).Tooltip(g.Path)
						} else if g.ID != "" {
							kit.LinkButton("RefreshCw", "重试 "+clientName(gap.Agent)+" · "+nativeLocation(g), func() { b.resume(g.ID, 0) }).Tooltip(g.Path)
						}
					}
				})
			})
		}
	})
}

func (b *nativeWorkbench) empty() {
	if b.loading.Get() {
		kit.Skeleton(5)
		return
	}
	retry := func() { kit.Button("刷新来源", b.reload, kit.ButtonOptions{Small: true, Icon: "RefreshCw"}) }
	if b.stopped.Get() {
		kit.EmptyState("Search", "检索已停止", func() { kit.LinkButton("RefreshCw", "重新检索", func() { b.fetch(b.request, false) }) })
		return
	}
	if err := b.problem.Get(); err != "" {
		kit.EmptyState("TriangleAlert", err, retry)
		return
	}
	agent := b.agent.Get()
	if agent != "" && b.statusMessage(agent) != "" {
		kit.EmptyState("BookOpen", "当前没有可展示的匹配项", func() { kit.LinkButton("FolderOpen", "管理来源", func() { b.selectTab(sharedGrants) }) })
		return
	}
	if len(b.grants) == 0 || agent != "" && !slices.ContainsFunc(b.cfg.Grants, func(g app.SharedGrant) bool { return g.Agent == agent }) {
		if agent != "" && slices.ContainsFunc(b.cfg.Hidden, func(g app.SharedGrant) bool { return g.Agent == agent }) {
			kit.EmptyState("EyeOff", clientName(agent)+" 的来源已隐藏", func() { kit.LinkButton("FolderOpen", "管理来源", func() { b.selectTab(sharedGrants) }) })
			return
		}
		if agent != "" && slices.ContainsFunc(b.cfg.Disconnected, func(g app.SharedGrant) bool { return g.Agent == agent }) {
			kit.EmptyState("FolderOpen", clientName(agent)+" 的来源已断开", func() { kit.LinkButton("FolderOpen", "管理来源", func() { b.selectTab(sharedGrants) }) })
			return
		}
		if agent == "grok_bot" || agent == "doubao" {
			kit.EmptyState("FileText", "尚未确认 "+clientName(agent)+" 的本地记忆格式，可添加只读参考文档", b.addButton)
			return
		}
		if b.result.Get().DiscoveryIncomplete {
			kit.EmptyState("TriangleAlert", "尚未找到可确认的资料", retry)
			return
		}
		msg := "尚未发现可用的原生记忆来源"
		if agent != "" {
			msg = "未发现 " + clientName(agent) + " 的原生记忆或指令"
		}
		kit.EmptyState("BookOpen", msg, func() { retry(); b.addButton() })
		return
	}
	p := b.result.Get()
	if p.Counts["all"] > 0 {
		note := fmt.Sprintf("没有此类内容，其他类型有 %d 项", p.Counts["all"])
		if b.partial() {
			note = fmt.Sprintf("其他类型已找到 %d 项", p.Counts["all"])
		} else if p.Counts["instruction"] == p.Counts["all"] {
			note = fmt.Sprintf("当前范围仅找到 %d 份指令", p.Counts["all"])
		}
		kit.EmptyState("FileText", note, func() {
			for _, kind := range []string{"memory", "summary", "instruction", "document"} {
				if p.Counts[kind] > 0 {
					kit.LinkButton("ChevronRight", "查看"+nativeKind(kind), func() { b.kind.Set(kind) })
				}
			}
		})
		return
	}
	if b.partial() {
		kit.EmptyState("Search", "本批未找到匹配项，仍有来源未查完", retry)
		return
	}
	if b.query.Get() != "" || b.days.Get() != 0 {
		kit.EmptyState("Search", "没有匹配的记忆", func() { kit.LinkButton("X", "清除筛选", b.clear) })
		return
	}
	kit.EmptyState("BookOpen", "此来源暂无可见记录", retry)
}

func nativeDay(ts int64, now time.Time) string {
	if ts <= 0 {
		return "时间未知"
	}
	d := time.Unix(ts, 0).Local()
	switch d.Format("2006-01-02") {
	case now.Format("2006-01-02"):
		return "今天"
	case now.AddDate(0, 0, -1).Format("2006-01-02"):
		return "昨天"
	}
	return d.Format("2006 年 1 月 2 日")
}

func (b *nativeWorkbench) rows() {
	if b.request.Offset > 0 {
		kit.LinkButton("ChevronUp", "前面的条目", func() {
			in := b.request
			in.Revision = b.result.Peek().Revision
			in.Offset = max(0, in.Offset-nativeLimit)
			b.fetch(in, false)
		})
	}
	today := time.Now()
	type titleKey struct{ agent, owner, title string }
	duplicates := ui.NewMemoFunc(func() map[titleKey]int {
		items := b.result.Get().Items
		counts := make(map[titleKey]int, len(items))
		for _, item := range items {
			counts[titleKey{item.Agent, item.ProjectKey, item.Title}]++
		}
		return counts
	}, nil)
	l := ui.List(func() []app.SharedNativeItem { return b.result.Get().Items }, func(i app.SharedNativeItem) string { return i.Ref }, func(item app.SharedNativeItem, row ui.ListRow) {
		ui.Dynamic(func() {
			i := row.Index()
			if b.sortBy.Get() == "title" {
				return
			}
			d := nativeDay(item.UpdatedAt, today)
			items := b.result.Get().Items
			if i > 0 && i <= len(items) && nativeDay(items[i-1].UpdatedAt, today) == d {
				return
			}
			ui.Text(d).Style(kit.Label, s.Width(s.Fill), s.Height(26), s.Padding(5, 14), s.Background(theme.Sheet), s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Line))
		})
		ui.Column().Style(s.Width(s.Fill), s.Padding(10, 14), s.Gap(5)).Children(func() {
			ui.Row().Style(kit.Line, s.Gap(8)).Children(func() {
				ui.Text(item.Title).Style(kit.Body, kit.OneLine, kit.Fill, s.FontWeight(s.Semibold)).TooltipTruncated()
				if item.UpdatedAt > 0 {
					ui.Text(time.Unix(item.UpdatedAt, 0).Local().Format("15:04")).Style(kit.Faint, kit.NoWrap).Tooltip(sharedTime(item.UpdatedAt))
				}
			})
			if item.Snippet != "" {
				ui.Text(shortShared(item.Snippet, 92)).Style(kit.Small, s.Width(s.Fill)).HighlightText(&ui.TextHighlight{Terms: func() []string { return []string{b.query.Get()} }})
			}
			ui.Row().Style(kit.Line, s.Gap(5)).Children(func() {
				kit.ClientIcon(item.Agent, 14)
				ui.Text(func() string {
					label := clientName(item.Agent) + " · " + b.projectName(item.ProjectKey)
					if duplicates.Get()[titleKey{item.Agent, item.ProjectKey, item.Title}] > 1 {
						if g, ok := b.grants[item.Grant]; ok {
							label += " · " + sourceLocation(g.Path)
						}
					}
					return label
				}).Style(kit.Small, kit.OneLine, kit.Fill).TooltipTruncated()
				kind := nativeKind(item.Kind)
				if item.HasMemory && item.Kind == "summary" {
					kind = "记忆与摘要"
				}
				if item.Snippet == "" && b.query.Peek() != "" {
					kind = "标题命中 · " + kind
				}
				ui.Text(kind).Style(kit.Faint, kit.NoWrap).Tooltip(b.grants[item.Grant].Path)
			})
		})
	}).Select(b.selected).RowLabel(func(item app.SharedNativeItem) string { return item.Title }).Label("原生记忆列表")
	l.Style(kit.Fill, s.Width(s.Fill))
	kit.ChosenRows(l).RowStyle(s.Of(kit.ListRowStyle, s.Padding(0), s.Gap(0)))
	l.OnActivate(func(item app.SharedNativeItem) { b.selected.Set(item.Ref) })
	l.EndReached(func(int) { b.more() })
	if ref := b.selected.Peek(); ref != "" {
		if i := slices.IndexFunc(b.result.Peek().Items, func(item app.SharedNativeItem) bool { return item.Ref == ref }); i >= 0 {
			l.ScrollTo(i, 0)
		}
	}
	ui.Show(func() bool { return b.result.Get().NextOffset > 0 }, func() {
		ui.Row().Style(kit.Line, s.Padding(4, 10), s.BorderWidth(1, 0, 0, 0), s.BorderColor(theme.Line)).Children(func() {
			ui.Text(func() string {
				return fmt.Sprintf("%d / %d", b.request.Offset+len(b.result.Get().Items), b.result.Get().Total)
			}).Style(kit.Small, kit.Fill)
			kit.LinkButton("ChevronDown", "加载更多", b.more).Disabled(b.loading.Get)
		})
	})
}

func (b *nativeWorkbench) statusMessage(agent string) string {
	var status string
	switch agent {
	case "codex":
		status = b.cfg.CodexStatus
	case "grok":
		status = b.cfg.GrokStatus
	}
	switch status {
	case "uncertain":
		return "暂时无法确认 " + clientName(agent) + " 正在使用的记忆位置"
	case "unavailable":
		return clientName(agent) + " 当前记忆位置不可用"
	}
	return ""
}

func (b *nativeWorkbench) sourceStatus() {
	for _, agent := range []string{"codex", "grok"} {
		if a := b.agent.Get(); a != "" && a != agent {
			continue
		}
		note := b.statusMessage(agent)
		if note == "" {
			continue
		}
		kit.Notice("TriangleAlert", theme.Warning, func() string { return note }, func() {
			kit.LinkButton("RefreshCw", "重新检测", b.reload)
		})
	}
}
