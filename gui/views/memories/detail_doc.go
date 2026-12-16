package memories

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

// autoTip says where the session-start notes come from.
const autoTip = "增删改记忆或后台整理后，这份笔记会按记忆重新生成；手改的内容会先存进快照"

// docDetail shows a session-start document: the global profile or a project's notes (read, edited
// in place, with snapshots), or a project's boot index (read only).
func (p *page) docDetail(doc, scope string) {
	if doc == docIndex {
		p.indexDetail(scope)
		return
	}
	n := p.notes
	ui.Show(func() bool { return n.editing.Get() || n.dirty.Get() }, func() { p.notesEdit(doc, scope) }, func() { p.notesRead(doc, scope) })
}

func (p *page) docTitle(doc, scope string) string {
	if doc == docProfile {
		return "全局档案"
	}
	return p.m.ScopeName(scope) + " 开场笔记"
}

func (p *page) notesRead(doc, scope string) {
	m := p.m
	n := p.notes
	measure := ui.NewMemoFunc(func() app.Measure { return m.Svc.MeasureNotes(scope, n.doc.Get().Content) }, nil)
	kit.PaneHead(func() {
		ui.Text(p.docTitle(doc, scope)).Style(kit.HeadTitle)
	}, func() {
		kit.Button("编辑", func() { n.editing.Set(true) }, kit.ButtonOptions{Variant: kit.Primary, Icon: "Pencil", Tip: "编辑（E）"})
		kit.Button("快照历史", func() { n.snapOpen.Set(true) }, kit.ButtonOptions{Icon: "History"})
		if doc == docNotes {
			kit.Button("整理", nil, kit.ButtonOptions{Icon: "WandSparkles"}).PopoverMenuButton(func(mn *ui.Menu) {
				mn.Item("生成瘦身提案").OnClick(func() { m.Navigate(model.Target{Page: model.PageOrganize, View: "slim", Project: scope}) })
				mn.Item("体检这个项目").OnClick(func() { m.Navigate(model.Target{Page: model.PageOrganize, View: "all", Project: scope}) })
			})
		}
		p.fullscreenButton()
	}, func() {
		ui.Row().Style(kit.Line, s.Gap(10), s.Wrap(true), s.GapY(6)).Children(func() {
			kit.InlineChip("Pin", "全文常驻", true).Tooltip("每次会话开场直接注入")
			ui.Text(func() string {
				ms := measure.Get()
				return fmt.Sprintf("%d / %d 行 · %d / %d 字节", ms.Lines, ms.MaxLines, ms.Bytes, ms.MaxBytes)
			}).Style(kit.Meta, s.TextColor(func() s.Color {
				if ms := measure.Get(); ms.Lines > ms.MaxLines || ms.Bytes > ms.MaxBytes {
					return theme.Warning
				}
				return theme.InkMuted
			}))
			kit.Tag("自动生成", theme.InkSoft).Tooltip(autoTip)
			kit.CopyID("路径", func() string { return shortPath(m.Svc.NotesPath(scope)) }, func() string { return m.Svc.NotesPath(scope) })
		})
	})
	ui.Show(n.stale, func() {
		ui.Row().Style(s.Padding(10, 24, 0, 24), s.NoShrink(true)).Children(func() {
			kit.Notice("RefreshCw", theme.Info, func() string { return "这份笔记刚被后台更新" }, func() {
				kit.Button("载入最新", func() { latest := n.latest.Peek(); n.reset(latest, latest.Content) }, kit.ButtonOptions{Small: true})
			})
		})
	})
	body := ui.ScrollView()
	body.Style(kit.PaneBody, s.Gap(14)).Children(func() {
		ui.DynamicOn(func() string { return n.doc.Get().Content }, func(content string) {
			if strings.TrimSpace(content) == "" {
				kit.EmptyState("FileText", "还没有内容", func() {
					kit.Button("编辑", func() { n.editing.Set(true) }, kit.ButtonOptions{Small: true, Icon: "Pencil"})
				})
				return
			}
			parts := sections(content)
			refs := make([]ui.Element, len(parts))
			if hs := headings(content); len(hs) >= 2 {
				tocOpen := ui.NewSignal(false)
				ui.Column().Style(s.Gap(6), s.Padding(8, 10), s.BorderWidth(1), s.BorderColor(theme.Line), s.Radius(theme.RadiusMD), s.Background(theme.Sheet)).Children(func() {
					ui.ButtonBase().Label("小节目录").FocusRing(false).Style(kit.Line, s.Gap(6), s.Cursor(s.CursorPointer)).
						OnClick(func() { tocOpen.Set(!tocOpen.Peek()) }).Children(func() {
						kit.Icon("ChevronRight", 13).Style(s.Dynamic(func() s.Attr {
							if tocOpen.Get() {
								return s.Rotate(90)
							}
							return s.Attr{}
						}))
						kit.Icon("ListTree", 13).Style(kit.Soft)
						ui.Text(fmt.Sprintf("小节目录 %d", len(hs))).Style(kit.Label)
					})
					ui.Show(tocOpen.Get, func() {
						ui.Row().Style(s.Wrap(true), s.Gap(4), s.GapY(2)).Children(func() {
							offset := len(parts) - len(hs)
							for i, h := range hs {
								kit.LinkButton("", h, func() {
									if el := refs[i+offset]; el.Valid() {
										el.ScrollIntoView(ui.ScrollIntoViewOptions{})
									}
								}).Style(s.Width(s.Percent(48)))
							}
						})
					})
				})
			}
			ui.Column().Style(s.Gap(4), s.MaxWidth(820)).Children(func() {
				for i, part := range parts {
					ui.Column().Ref(&refs[i]).Children(func() { markdown.View(part, nil) })
				}
			})
		})
		if doc == docNotes {
			p.bootIndexSection(scope)
		}
	})
	conflictDialog(n)
	snapshotsDialog(n, p.c)
}

func (p *page) notesEdit(doc, scope string) {
	m := p.m
	n := p.notes
	measure := ui.NewMemoFunc(func() app.Measure { return m.Svc.MeasureNotes(scope, n.draft.Get()) }, nil)
	ui.Shortcut(ui.Cmd, ui.KeyS, func() {
		if p.active() && n.dirty.Peek() && !n.snapOpen.Peek() && !n.conflictOpen.Peek() {
			n.save(false, n.draft.Peek())
		}
	})
	kit.EditHead(func() string { return "编辑中 · " + p.docTitle(doc, scope) }, func() {
		ui.Segmented(n.mode, "编辑", "分栏", "预览").Label("笔记视图")
		p.fullscreenButton()
		kit.Button("退出编辑", func() {
			if n.dirty.Peek() {
				kit.Note(p.c, "先保存或放弃改动")
				return
			}
			n.editing.Set(false)
		}, kit.ButtonOptions{Small: true, Variant: kit.Ghost})
	})
	ui.Show(n.stale, func() {
		ui.Row().Style(s.Padding(10, 24, 0, 24), s.NoShrink(true)).Children(func() {
			kit.Notice("TriangleAlert", theme.Warning, func() string { return "你编辑时这份笔记被后台更新了，保存前先对比" }, func() {
				kit.Button("对比", func() { n.openConflict(n.latest.Peek(), n.draft.Peek()) }, kit.ButtonOptions{Small: true})
				kit.Button("放弃草稿并载入最新", func() { latest := n.latest.Peek(); n.reset(latest, latest.Content) }, kit.ButtonOptions{Small: true, Variant: kit.Ghost})
			})
		})
	})
	ui.Row().Style(kit.Fill, s.Align(s.Stretch), s.Gap(12), s.Padding(14, 24)).Children(func() {
		ui.Column().Style(kit.Fill, s.BorderWidth(1), s.BorderColor(theme.Line), s.Radius(theme.RadiusMD), s.Overflow(s.Clip), s.Background(theme.Sheet)).
			Hidden(func() bool { return n.mode.Get() == 2 }).Children(func() {
			ui.Row().Style(kit.Line, s.Height(30), s.Padding(0, 10), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Line)).Children(func() {
				ui.Text("Markdown 源码").Style(kit.Label, kit.Fill)
				ui.Text(func() string { ms := measure.Get(); return fmt.Sprintf("%d 行 · %d 字节", ms.Lines, ms.Bytes) }).Style(kit.Meta)
			})
			editor.View(n.st).Label("笔记").Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0))
		})
		ui.ScrollView().Style(kit.Fill, s.Padding(14, 18), s.BorderWidth(1), s.BorderColor(theme.Line), s.Background(theme.Paper)).
			Hidden(func() bool { return n.mode.Get() == 0 }).Children(func() {
			ui.Show(func() bool { return norm(n.draft.Get()) == "" }, func() {
				ui.Text("还没有内容").Style(kit.Faint)
			}, func() {
				markdown.View(n.draft.Get, nil)
			})
		})
	})
	kit.SaveBar(func() string {
		ms := measure.Get()
		status := "没有改动"
		if n.dirty.Get() {
			status = "有未保存的改动"
		}
		status += fmt.Sprintf(" · %d / %d 行", ms.Lines, ms.MaxLines)
		if ms.Truncated {
			status += " · 超出部分保存时会被截断"
		}
		return status
	}, n.dirty.Get, func() {
		doc := n.doc.Peek()
		n.reset(doc, doc.Content)
		n.editing.Set(false)
	}, func() { n.save(false, n.draft.Peek()) }, nil)
	conflictDialog(n)
	snapshotsDialog(n, p.c)
}

// bootIndexSection shows, folded, the catalog of further facts the session start adds after the notes.
func (p *page) bootIndexSection(scope string) {
	m := p.m
	n := p.notes
	idx := ui.NewMemo(func() string { return m.Svc.BootIndex(scope, n.doc.Get().Content) })
	open := ui.NewSignal(false)
	ui.Show(func() bool { return strings.TrimSpace(idx.Get()) != "" }, func() {
		ui.Column().Style(s.Gap(10), s.MaxWidth(820), s.MarginTop(8), s.PaddingTop(14), s.BorderWidth(1, 0, 0, 0), s.BorderColor(theme.Line)).Children(func() {
			ui.ButtonBase().Label("开场索引").FocusRing(false).Style(kit.Line, s.Gap(6), s.Cursor(s.CursorPointer)).
				Tooltip("笔记之后，开场时额外列给 Agent 的事实目录").OnClick(func() { open.Set(!open.Peek()) }).Children(func() {
				kit.Icon("ChevronRight", 14).Style(kit.Soft, s.Dynamic(func() s.Attr {
					if open.Get() {
						return s.Rotate(90)
					}
					return s.Attr{}
				}))
				kit.Icon("Bookmark", 14).Style(kit.Soft)
				ui.Text("开场索引").Style(s.FontSize(theme.TextMD), s.FontWeight(s.Semibold))
				ui.Text(func() string { return fmt.Sprintf("%d 行", strings.Count(strings.TrimSpace(idx.Get()), "\n")+1) }).Style(kit.Meta)
			})
			ui.Show(open.Get, func() {
				ui.Text(idx).Style(kit.Mono, s.LineHeight(1.7), s.TextColor(theme.InkSoft), s.Padding(10, 12), s.Radius(theme.RadiusMD),
					s.Background(theme.Muted)).Selectable()
			})
		})
	})
}

// indexDetail previews, read-only, the catalog of further facts the session start adds after the notes.
func (p *page) indexDetail(scope string) {
	m := p.m
	text := ui.NewMemo(func() string { return p.subject.Get().Content })
	kit.PaneHead(func() {
		ui.Text("开场索引 · " + m.ScopeName(scope)).Style(kit.HeadTitle)
	}, func() {
		kit.Button("复制", func() { p.c.WriteClipboard(text.Peek()); kit.Note(p.c, "已复制") }, kit.ButtonOptions{Icon: "Copy"})
		p.fullscreenButton()
	}, func() {
		ui.Row().Style(kit.Line, s.Gap(10)).Children(func() {
			kit.InlineChip("Bookmark", "目录常驻", true).Tooltip("笔记之外，开场时额外列给 Agent 的事实目录")
			ui.Text(func() string { return fmt.Sprintf("%d 行 · %d 字节", p.subject.Get().Lines, p.subject.Get().Bytes) }).Style(kit.Meta)
		})
	})
	ui.ScrollView().Style(kit.PaneBody).Children(func() {
		ui.Text(text).Style(kit.Mono, s.LineHeight(1.7), s.TextColor(theme.InkSoft)).Selectable()
	})
}

func shortPath(path string) string {
	if len(path) <= 48 {
		return path
	}
	return "…" + path[len(path)-46:]
}
