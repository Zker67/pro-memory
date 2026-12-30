package history

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

var readerWidth = s.Of(s.Width(s.Fill), s.MinWidth(0), s.MaxWidth(720))

// Only show values carried by this conversation. Reader labels never probe a
// project directory or a running client's settings to fill in missing data.
func readerFacts(t app.HistoryThread) {
	ui.Row().Style(readerWidth, kit.Line, s.Gap(7)).Children(func() {
		kit.ClientMeta(app.SourceBase(t.Host), hostName(t.Host))
		var facts []string
		if t.Model != "" {
			facts = append(facts, t.Model)
		}
		if t.Source != "" {
			facts = append(facts, t.Source)
		}
		if t.GitBranch != "" {
			facts = append(facts, "分支 "+t.GitBranch)
		}
		if t.Tokens > 0 {
			facts = append(facts, fmt.Sprintf("%d tokens", t.Tokens))
		}
		if len(facts) > 0 {
			ui.Text("· "+strings.Join(facts, " · ")).Style(kit.Small, kit.Fill, kit.OneLine).TooltipTruncated()
		} else {
			ui.Box().Style(kit.Fill)
		}
		if t.Archived {
			kit.MetaItem("Archive", "已归档")
		}
		ui.Text(fmt.Sprintf("%d 条消息", t.Count)).Style(kit.Small, kit.NoWrap)
	})
	row := ui.Row().Style(readerWidth, kit.Line, s.Gap(5))
	size := row.Size()
	row.Children(func() {
		kit.Icon("Folder", 13).Style(kit.Soft)
		path := t.Project
		if path == "" {
			path = app.HistoryUnassigned
		}
		ui.Text(func() string {
			if size.Get().Width < 420 {
				return projectName(path)
			}
			return path
		}).Style(kit.Small, kit.OneLine, kit.Fill).Tooltip(path).Selectable()
		if t.Incomplete {
			kit.Tag("记录不完整", theme.Warning).Tooltip("仅显示来源中可读的消息，部分上下文可能缺失")
		}
		var dates, exact []string
		add := func(name string, ts int64) {
			if ts > 0 {
				dates = append(dates, name+kit.Date(ts))
				exact = append(exact, name+time.Unix(ts, 0).Format("2006-01-02 15:04:05"))
			}
		}
		add("创建 ", t.FirstTS)
		if t.LastTS != t.FirstTS {
			add("更新 ", t.LastTS)
		}
		if len(dates) > 0 {
			ui.Text(func() string {
				if size.Get().Width < 420 {
					return dates[len(dates)-1]
				}
				return strings.Join(dates, " · ")
			}).Style(kit.Faint, kit.NoWrap).Tooltip(strings.Join(exact, "\n"))
		}
	})
}

func (p *page) turn(row turnRow) {
	msg, first := row.msg, row.focused
	user := msg.Role == "user"
	ui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center)).Children(func() {
		card := ui.Column().Style(readerWidth, s.Gap(5), s.NoShrink(true))
		if msg.Match {
			// Keep the target visible even for a hit in Markdown syntax, or
			// when the last turn cannot scroll all the way to the top.
			tint := float32(0.06)
			if first {
				tint = 0.13
			}
			card.Style(s.Background(theme.Warning.Alpha(tint)), s.Radius(theme.RadiusLG), s.Padding(7, 10, 10, 10))
		}
		card.Style(s.When(func() bool { return p.flash.Get() == msg.ID && msg.ID != 0 }, s.Background(theme.Warning.Alpha(0.15)), s.Radius(theme.RadiusLG)))
		card.Children(func() {
			p.turnHead(msg, user, row.ordinal)
			if row.ordinal > 0 {
				p.promptBody(msg, first)
				return
			}
			if user {
				ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Justify(s.End)).Children(func() {
					ui.Column().Style(s.MaxWidth(540), s.MinWidth(0), s.Padding(10, 13),
						s.Background(theme.Selected), s.Radius(theme.RadiusLG)).Children(func() {
						p.turnBody(msg, first)
					})
				})
			} else {
				p.turnBody(msg, first)
			}
		})
	})
}

func (p *page) turnHead(msg app.HistoryMessage, user bool, ordinal int) {
	ui.Row().Style(kit.Line, s.Width(s.Fill), s.Gap(7)).Unselectable().Children(func() {
		inherited := msg.Owner != "" && msg.Owner != p.selected.Peek().Session
		switch {
		case ordinal > 0:
			ui.Text(fmt.Sprintf("提问 %d", ordinal)).Style(kit.Heading, kit.OneLine)
		case user:
			ui.Box().Style(kit.Fill)
			sender := "你"
			if msg.Subagent {
				sender = "子任务指令"
			} else if inherited {
				sender = "继承的提问"
			}
			ui.Text(sender).Style(kit.Heading, kit.OneLine)
		default:
			ui.Dynamic(func() { kit.ClientIcon(app.SourceBase(p.selected.Get().Host), 16) })
			ui.Text(func() string { return hostName(p.selected.Get().Host) }).Style(kit.Heading, kit.OneLine)
			if msg.Subagent {
				kit.Tag("子任务", theme.Info)
			}
		}
		p.turnRelations(msg, inherited)
		if msg.TS > 0 {
			ui.Text(time.Unix(msg.TS, 0).Format("2006-01-02 15:04")).Style(kit.Meta, kit.NoWrap)
		}
		if ordinal > 0 {
			ui.Box().Style(kit.Fill)
			kit.LinkButton("Undo2", "查看上下文", func() { p.togglePrompts(msg.ID) })
		} else if msg.ParentID > 0 {
			kit.IconButton("Split", "查看父消息", func() {
				p.seekBranch(msg.ParentID)
			}, small)
		}
		if !user {
			ui.Box().Style(kit.Fill)
		}
		if p.selected.Peek().Project != "" && p.selected.Peek().Project != app.HistoryUnassigned {
			kit.IconButton("Link2", "查看消息关联记忆", func() { p.openTrace(msg.ID) }, small)
		}
		kit.IconButton("Copy", "复制消息", func() { p.copy(msg.Body) }, small)
	})
}

// Stop as soon as the preview fills. The copy action always uses the full
// prompt, and a matching message stays expanded so its hit remains visible.
func (p *page) promptBody(msg app.HistoryMessage, first bool) {
	if !msg.Match {
		count, lines := 0, 1
		for end, r := range msg.Body {
			if count == 360 || (r == '\n' && lines == 6) {
				expanded := ui.NewSignal(false)
				ui.Show(expanded.Get, func() {
					p.turnBody(msg, first)
					kit.LinkButton("ChevronUp", "收起全文", func() { expanded.Set(false) })
				}, func() {
					ui.Text(msg.Body[:end]+"…").Style(kit.Body, s.LineHeight(1.65), s.MinWidth(0))
					kit.LinkButton("ChevronDown", "展开全文", func() { expanded.Set(true) })
				})
				return
			}
			count++
			if r == '\n' {
				lines++
			}
		}
	}
	p.turnBody(msg, first)
}

// A transcript is untrusted. Only copy link destinations, never follow links,
// resolve embedded files, or fetch remote images. Keep large blocks as text.
func (p *page) turnBody(msg app.HistoryMessage, first bool) {
	if msg.ID == p.passage.id && p.passage.offset > 0 {
		text := []rune(msg.Body)
		start := p.passage.offset
		if start < len(text) {
			expanded := ui.NewSignal(false)
			ui.Show(expanded.Get, func() { p.wholeTurn(msg, first) }, func() {
				ui.Text(fmt.Sprintf("原话定位 · 从第 %d 字开始", start+1)).Style(kit.Small)
				ui.Text(string(text[start:min(len(text), start+900)])).Style(kit.Body, s.LineHeight(1.65), s.MinWidth(0))
				kit.LinkButton("ChevronDown", "查看整条消息", func() { expanded.Set(true) })
			})
			return
		}
	}
	p.wholeTurn(msg, first)
}

func (p *page) wholeTurn(msg app.HistoryMessage, first bool) {
	var highlight *ui.TextHighlight
	if msg.Match {
		highlight = &ui.TextHighlight{Terms: func() []string { return []string{strings.TrimSpace(p.within.Get())} }}
		if first {
			highlight.Current = func() int { return 0 }
		}
	}
	ui.Show(func() bool { return p.raw.Get() || len(msg.Body) > 64<<10 }, func() {
		ui.Text(msg.Body).Style(kit.Body, s.LineHeight(1.65), s.MinWidth(0)).HighlightText(highlight)
	}, func() {
		markdown.View(msg.Body, &markdown.Options{
			PreserveLineBreaks: true, WrapCode: true, ShareSelection: true,
			OnLink: func(url string) { p.copy(url) },
		}).HighlightText(highlight)
		if highlight != nil {
			// A match may be in a destination URL or Markdown delimiter.
			ui.Show(func() bool { return highlight.Count() == 0 }, func() {
				kit.LinkButton("FileText", "查看原文中的匹配", func() { p.raw.Set(true) })
			})
		}
	})
}
