package history

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/theme"
)

func (p *page) copy(text string) {
	p.c.WriteClipboard(text)
	kit.Note(p.c, "已复制")
}

func (p *page) detail() {
	ui.Show(func() bool { return p.selected.Get().Session != "" }, func() {
		p.header()
		ui.Show(func() bool { return p.branchReturn.Get().offset >= 0 }, func() {
			kit.Notice("Split", theme.Info, func() string { return "正在查看分支起点" }, func() {
				kit.LinkButton("Undo2", "返回原处", func() {
					p.returnBranch()
				})
			})
		})
		ui.Show(p.readErr.Get, func() {
			kit.EmptyState("TriangleAlert", "无法读取这段会话，请重试或检查来源授权", func() {
				kit.Button("重试", func() { p.read(0, position{}, 0, true) }, small)
				kit.Button("查看对话来源", func() { p.configureSource(p.selected.Peek().Host) }, small)
			})
		}, func() {
			// Keep the reader attached as the visible range changes.
			ui.Show(func() bool { return len(p.text.Get().Messages) > 0 }, p.reader, func() {
				ui.Show(func() bool { return p.prompts.Get() && !p.reading.Get() }, func() {
					kit.Empty("PenLine", "没有我的提问", "此会话没有本人直接发出的消息")
				}, func() { kit.Loading() })
			})
		})
	}, func() {
		ui.Dynamic(func() {
			cfg := p.m.Config.Get()
			clients := p.clients.Get()
			if hint := cfg.Collector.MigrationHint(); hint != "" && cfg.Service.Enabled && !clients.unknown && len(clients.active) == 0 {
				kit.Empty("History", "切换到本机会话采集", hint)
				return
			}
			kit.Empty("BookOpenText", "会话详情", "选择一个会话，阅读已收录的问答")
		})
	})
}

func (p *page) header() {
	current := p.selected.Get
	// Only link to a known, exact project root. A folder name alone can
	// describe several unrelated workspaces or reference repositories.
	scope := ui.NewMemo(func() string {
		path := filepath.Clean(current().Project)
		if !filepath.IsAbs(path) {
			return ""
		}
		for _, project := range p.m.Projects.Get() {
			root := filepath.Clean(project.Root)
			if path == root || runtime.GOOS == "windows" && strings.EqualFold(path, root) {
				return project.Key
			}
		}
		return ""
	})
	ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(10, 20), s.Gap(8), s.NoShrink(true),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Line)).Children(func() {
		ui.Row().Style(readerWidth, kit.Line, s.Gap(3)).Children(func() {
			title := func() string { return current().Title }
			ui.Text(title).Style(kit.HeadTitle, kit.Fill, kit.OneLine).Selectable().TooltipTruncated()
			p.flagButtons()
			p.actionButton()
			ui.Show(func() bool { return scope.Get() != "" }, func() {
				kit.IconButton("Link2", "查看会话关联记忆", func() { p.openTrace(0) }, small)
				kit.IconButton("Brain", "查看项目记忆", func() {
					if key := scope.Peek(); key != "" {
						p.m.OpenScope(key)
					}
				}, small)
			})
			kit.IconButton("Copy", "复制会话 ID", func() { p.copy(p.selected.Peek().Session) }, small)
			kit.IconButton("FileText", "切换原文与排版", func() { p.raw.Set(!p.raw.Peek()) }, small).
				Checked(p.raw.Get).Style(s.When(p.raw.Get, s.Background(theme.Selected)))
			ui.Show(p.full.Get, func() {
				kit.IconButton("Minimize2", "退出全屏", func() { p.full.Set(false) }, small)
			}, func() {
				kit.IconButton("Maximize2", "全屏阅读", func() { p.full.Set(true) }, small)
			})
		})
		ui.Dynamic(func() { readerFacts(current()) })
		p.relationBar()
		ui.Show(func() bool { return p.actions.Get().RetentionWarning != "" }, func() {
			kit.Notice("TriangleAlert", theme.Warning, func() string { return p.actions.Get().RetentionWarning }, nil).Style(readerWidth)
		})
		p.findBar()
	})
}

func (p *page) flagButtons() {
	favorite := func() bool { return p.selected.Get().Favorite }
	pinned := func() bool { return p.selected.Get().Pinned }
	save := func(favorite bool) func() {
		return func() {
			t := p.selected.Peek()
			if t.Session == "" || p.saving.Peek() {
				return
			}
			if favorite {
				p.setFlags(t, !t.Favorite, t.Pinned)
			} else {
				p.setFlags(t, t.Favorite, !t.Pinned)
			}
		}
	}
	ui.Show(favorite, func() {
		kit.IconButton("Star", "取消收藏", save(true), small).Checked(favorite).Disabled(p.saving.Get).
			Style(s.TextColor(theme.Warning), s.Background(theme.Warning.Alpha(0.1)))
	}, func() {
		kit.IconButton("Star", "收藏会话", save(true), small).Disabled(p.saving.Get)
	})
	ui.Show(pinned, func() {
		kit.IconButton("Pin", "取消置顶", save(false), small).Checked(pinned).Disabled(p.saving.Get).
			Style(s.TextColor(theme.Info), s.Background(theme.Info.Alpha(0.1)))
	}, func() {
		kit.IconButton("Pin", "置顶会话", save(false), small).Disabled(p.saving.Get)
	})
}

func (p *page) findBar() {
	text := p.text.Get
	goHit := func(next bool) {
		id := p.text.Peek().PrevHit
		if next {
			id = p.text.Peek().NextHit
		}
		if id > 0 && !p.reading.Peek() {
			p.read(id, position{}, 0, false)
		}
	}
	ui.Row().Style(readerWidth, kit.Line, s.Gap(4), s.NoShrink(true)).Children(func() {
		ui.Show(p.prompts.Get, func() {
			// A newly mounted tooltip under the stationary pointer would
			// consume the first Escape before the reader could handle it.
			kit.LinkButton("Undo2", "完整会话", func() { p.togglePrompts(0) })
		}, func() {
			kit.LinkButton("ListFilter", "只看我的提问", func() { p.togglePrompts(0) }).Tooltip("只看本人提问，按 Esc 返回完整会话")
		})
		input := kit.SearchField(p.within).Placeholder("在会话中查找…")
		input.Label("在会话中查找").Style(kit.Fill, s.Height(29), s.FontSize(theme.TextMD))
		input.OnTextKey(func(k ui.TextKey) bool {
			switch k.Key {
			case ui.KeyEnter:
				goHit(k.Mods&ui.Shift == 0)
				return true
			case ui.KeyEscape:
				if p.within.Peek() != "" {
					p.within.Set("")
					return true
				}
			}
			return false
		})
		ui.Shortcut(ui.Cmd, ui.KeyF, func() {
			if p.active() {
				input.Focus()
				input.SetTextSelection(0, len(p.within.Peek()))
			}
		})
		ui.Show(p.reading.Get, func() { kit.Spinner(13) })
		ui.Show(func() bool { return strings.TrimSpace(p.within.Get()) != "" }, func() {
			ui.Text(func() string {
				t := text()
				if p.reading.Get() || p.readErr.Get() {
					return ""
				}
				if t.Hits == 0 {
					// A separate in-session search examines message bodies only.
					if q := strings.TrimSpace(p.query.Get()); !p.prompts.Get() && q != "" && q == strings.TrimSpace(p.within.Get()) && p.selected.Get().Hits == 0 {
						return "仅标题匹配"
					}
					return "无匹配"
				}
				if t.HitIndex == 0 {
					return fmt.Sprintf("共 %d 条", t.Hits)
				}
				return fmt.Sprintf("%d / %d", t.HitIndex, t.Hits)
			}).Style(kit.Meta, kit.NoWrap)
			kit.IconButton("ChevronUp", "上一条命中", func() { goHit(false) }, small).
				Disabled(func() bool { return p.reading.Get() || text().PrevHit == 0 })
			kit.IconButton("ChevronDown", "下一条命中", func() { goHit(true) }, small).
				Disabled(func() bool { return p.reading.Get() || text().NextHit == 0 })
		})
	})
}

var footer = s.Of(kit.Line, s.Padding(7, 10), s.NoShrink(true), s.Background(theme.Rail), s.BorderWidth(1, 0, 0, 0), s.BorderColor(theme.Line))

func pageBar(text func() string, prev, next func(), first, last func() bool) {
	ui.Row().Style(footer).Children(func() {
		kit.LinkButton("", "上一页", prev).Disabled(first)
		ui.Text(text).Style(kit.Meta, kit.OneLine, kit.Fill, s.TextAlign(s.Center))
		kit.LinkButton("", "下一页", next).Disabled(last)
	})
}
