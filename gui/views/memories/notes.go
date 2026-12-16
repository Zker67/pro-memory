package memories

import (
	"errors"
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

// stashed is an unsaved draft kept while another scope is shown.
type stashed struct {
	base app.NotesDoc
	text string
}

// notesPane edits the notes of the scope chosen. Drafts of other scopes wait in stash, so switching
// scopes never loses an edit; a draft is saved only against the version it started from.
type notesPane struct {
	m     *model.Model
	doc   *ui.Signal[app.NotesDoc] // the version on disk the draft started from
	buf   *editor.Buffer
	st    *editor.State
	draft *ui.Memo[string]
	dirty *ui.Memo[bool]
	// resets moves as the app replaces the buffer's text, which the editor's own version may not
	// tell before the editor shows.
	resets *ui.Signal[int]
	stash  *ui.Signal[map[string]stashed]
	// latest is the version on disk when it moved under an unsaved draft (stale).
	latest *ui.Signal[app.NotesDoc]
	stale  *ui.Signal[bool]
	mode   *ui.Signal[int] // 0 edit, 1 edit and preview, 2 preview
	index  *ui.Signal[bool]

	conflictOpen *ui.Signal[bool]
	conflict     *editor.DiffState
	snapOpen     *ui.Signal[bool]
}

func norm(text string) string { return strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n")) }

func newNotes(m *model.Model) *notesPane {
	buf := editor.NewBuffer("")
	buf.SetLanguage(editor.LanguageFor("notes.md"))
	p := &notesPane{
		m:            m,
		doc:          ui.NewSignalFunc(app.NotesDoc{}, nil),
		buf:          buf,
		st:           &editor.State{Buffer: buf, SoftWrap: true, Font: kit.CodeFont, NoFolding: true, NoIndentGuides: true, WrapIndent: editor.WrapIndentNone},
		stash:        ui.NewSignalFunc(map[string]stashed{}, nil),
		latest:       ui.NewSignalFunc(app.NotesDoc{}, nil),
		stale:        ui.NewSignal(false),
		mode:         ui.NewSignal(0),
		index:        ui.NewSignal(false),
		conflictOpen: ui.NewSignal(false),
		snapOpen:     ui.NewSignal(false),
		resets:       ui.NewSignal(0),
	}
	p.draft = ui.NewMemo(func() string {
		p.resets.Get()
		p.st.Version()
		return p.buf.String()
	})
	p.dirty = ui.NewMemo(func() bool { return norm(p.draft.Get()) != norm(p.doc.Get().Content) })
	ui.Watch(p.dirty.Get, func(d, _ bool) { m.NotesDirty.Set(d) })
	ui.Watch(m.Scope.Get, func(key, prev string) {
		if prev != "" && prev != key && p.dirty.Peek() {
			next := map[string]stashed{}
			for k, v := range p.stash.Peek() {
				next[k] = v
			}
			next[prev] = stashed{base: p.doc.Peek(), text: p.draft.Peek()}
			p.stash.Set(next)
		}
		p.load(key)
	})
	ui.Watch(m.Revision.Get, func(_, _ int) { p.refresh() })
	return p
}

func (p *notesPane) hasDraft(key string) bool {
	if key == p.m.Scope.Get() {
		return p.dirty.Get()
	}
	_, ok := p.stash.Get()[key]
	return ok
}

func (p *notesPane) reset(doc app.NotesDoc, text string) {
	p.doc.Set(doc)
	if norm(p.buf.String()) != norm(text) {
		p.setText(text)
	}
	p.stale.Set(false)
}

func (p *notesPane) setText(text string) {
	p.buf.Reset(text)
	p.resets.Update(func(n int) int { return n + 1 })
}

func (p *notesPane) load(key string) {
	if st, ok := p.stash.Peek()[key]; ok {
		next := map[string]stashed{}
		for k, v := range p.stash.Peek() {
			if k != key {
				next[k] = v
			}
		}
		p.stash.Set(next)
		p.reset(st.base, st.text)
		p.refresh()
		return
	}
	doc, err := p.m.Svc.Notes(key)
	if err != nil {
		kit.Fail(ui.Current(), "读取笔记失败", err)
	}
	p.reset(doc, doc.Content)
}

// refresh follows the disk: a clean editor takes the new version, a dirty one is marked stale.
func (p *notesPane) refresh() {
	key := p.m.Scope.Peek()
	latest, err := p.m.Svc.Notes(key)
	if err != nil || latest.SHA256 == p.doc.Peek().SHA256 {
		return
	}
	if !p.dirty.Peek() {
		p.reset(latest, latest.Content)
		return
	}
	p.latest.Set(latest)
	p.stale.Set(true)
}

func (p *notesPane) save(force bool, text string) {
	c := ui.Current()
	key := p.m.Scope.Peek()
	measure := p.m.Svc.MeasureNotes(key, text)
	saved, err := p.m.Svc.SaveNotes(key, text, p.doc.Peek().SHA256, force)
	var ce *app.ConflictError
	switch {
	case errors.As(err, &ce):
		p.openConflict(ce.Latest, text)
		return
	case err != nil:
		kit.Fail(c, "保存失败", err)
		return
	}
	p.conflictOpen.Set(false)
	p.reset(saved, saved.Content)
	p.m.Reload()
	if measure.Truncated {
		c.AddToast(ui.Toast{Title: "已保存", Description: "超出行数或字节预算的部分已按上限截断", Type: "warning"})
		return
	}
	kit.Done(c, "已保存", "改动前的版本已存入快照")
}

func (p *notesPane) openConflict(latest app.NotesDoc, mine string) {
	p.latest.Set(latest)
	p.conflict = kit.NewDiff("notes.md", latest.Content, mine, true)
	p.conflictOpen.Set(true)
}

func (p *notesPane) view() {
	m := p.m
	c := ui.Current()
	measure := ui.NewMemoFunc(func() app.Measure { return m.Svc.MeasureNotes(m.Scope.Get(), p.draft.Get()) }, nil)
	// compact folds the history button to its icon when the window is too narrow for the toolbar.
	compact := ui.NewMemoFunc(func() bool { return c.Size().Get().Width < 1060 }, nil)
	ui.Shortcut(ui.Cmd, ui.KeyS, func() {
		if m.Page.Peek() == model.PageMemories && p.dirty.Peek() {
			p.save(false, p.draft.Peek())
		}
	})

	ui.Column().Style(kit.Fill, s.Padding(0, 20, 16, 20), s.Gap(10)).Children(func() {
		// Toolbar: budget, layout, history, save.
		ui.Row().Style(kit.Line, s.NoShrink(true), s.Wrap(true), s.GapY(6)).Children(func() {
			budget(measure)
			ui.Box().Style(s.Grow(1))
			ui.Segmented(p.mode, "编辑", "分栏", "预览").Label("笔记视图")
			kit.Button("快照历史", func() { p.snapOpen.Set(true) }, kit.ButtonOptions{Icon: "History"}).Hidden(compact)
			kit.IconButton("History", "快照历史", func() { p.snapOpen.Set(true) }, kit.ButtonOptions{Variant: kit.Secondary}).
				Hidden(func() bool { return !compact.Get() })
			kit.Button(func() string {
				if p.dirty.Get() {
					return "保存 ●"
				}
				return "已保存"
			}, func() { p.save(false, p.draft.Peek()) }, kit.ButtonOptions{Variant: kit.Primary, Icon: "Save", Tip: "保存（Ctrl+S）"}).
				Disabled(func() bool { return !p.dirty.Get() })
		})
		ui.Show(p.stale, func() {
			ui.Row().Style(kit.Line, s.Padding(8, 12), s.Radius(theme.RadiusMD), s.Background(theme.Tint(theme.Warning, 0.1)), s.NoShrink(true)).Children(func() {
				kit.Icon("TriangleAlert", 15).Style(s.TextColor(theme.Warning))
				ui.Text("这份笔记在你编辑时被后台整理更新了，保存前请先对比。").Style(kit.Fill, s.FontSize(theme.TextMD))
				kit.Button("对比差异", func() { p.openConflict(p.latest.Peek(), p.draft.Peek()) }, kit.ButtonOptions{Small: true})
				kit.Button("载入最新", func() { latest := p.latest.Peek(); p.reset(latest, latest.Content) }, kit.ButtonOptions{Small: true, Variant: kit.Ghost})
			})
		})
		// Editor and preview.
		ui.Row().Style(kit.Fill, s.Align(s.Stretch), s.Gap(12)).Children(func() {
			ui.Column().Style(kit.Fill, s.BorderWidth(1), s.BorderColor(theme.Line), s.Radius(theme.RadiusMD), s.Overflow(s.Clip), s.Background(theme.Sheet)).
				Hidden(func() bool { return p.mode.Get() == 2 }).Children(func() {
				editor.View(p.st).Label("笔记").Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0))
			})
			ui.ScrollView().Style(kit.Fill, s.Padding(14, 18), s.BorderWidth(1), s.BorderColor(theme.Line), s.Radius(theme.RadiusMD), s.Background(theme.Sheet)).
				Hidden(func() bool { return p.mode.Get() == 0 }).Children(func() {
				ui.Show(func() bool { return norm(p.draft.Get()) == "" }, func() {
					ui.Text("还没有内容").Style(kit.Faint)
				}, func() {
					markdown.View(p.draft.Get, nil)
				})
			})
		})
		bootIndex(p)
	})
	conflictDialog(p)
	snapshotsDialog(p, c)
}

// budget shows the lines and bytes the draft takes of the note's caps.
func budget(measure *ui.Memo[app.Measure]) {
	chip := func(text func() string, over func() bool) {
		ui.Row().Style(s.Height(26), s.Padding(0, 10), s.Radius(999), s.Gap(6), s.NoShrink(true),
			s.Background(func() s.Color {
				if over() {
					return theme.Tint(theme.Warning, 0.14)
				}
				return theme.Muted
			})).Children(func() {
			ui.Text(text).Style(kit.Meta, s.FontSize(theme.TextSM), s.TextColor(func() s.Color {
				if over() {
					return theme.Warning
				}
				return theme.InkSoft
			}))
		})
	}
	chip(func() string {
		ms := measure.Get()
		return fmt.Sprintf("行 %d / %d", ms.Lines, ms.MaxLines)
	}, func() bool { ms := measure.Get(); return ms.Lines > ms.MaxLines })
	chip(func() string {
		ms := measure.Get()
		return fmt.Sprintf("字节 %d / %d", ms.Bytes, ms.MaxBytes)
	}, func() bool { ms := measure.Get(); return ms.Bytes > ms.MaxBytes })
	ui.Show(func() bool { return measure.Get().Truncated }, func() {
		ui.Text("超出部分保存时会被截断").Style(kit.Small, s.TextColor(theme.Warning), kit.NoWrap)
	})
}

// bootIndex previews, read-only, the catalog of further facts SessionStart adds after the notes.
func bootIndex(p *notesPane) {
	m := p.m
	text := ui.NewMemo(func() string {
		if !p.index.Get() {
			return ""
		}
		m.Revision.Get()
		return m.Svc.BootIndex(m.Scope.Get(), p.draft.Get())
	})
	ui.Column().Style(s.NoShrink(true), s.Gap(6)).Hidden(func() bool { return m.Scope.Get() == app.GlobalKey }).Children(func() {
		ui.ButtonBase().Label("开场索引槽").FocusRing(false).Style(kit.Line, s.Gap(6), s.Height(26), s.Cursor(s.CursorPointer), kit.Soft, s.Hover(s.TextColor(theme.Ink))).
			OnClick(func() { p.index.Set(!p.index.Peek()) }).Children(func() {
			kit.Icon("ChevronRight", 14).Style(s.Dynamic(func() s.Attr {
				if p.index.Get() {
					return s.Rotate(90)
				}
				return s.Attr{}
			}))
			ui.Text("开场索引槽").Style(kit.Label).Tooltip("笔记之外，开场时额外列给 Agent 的事实")
			ui.Text(func() string {
				t := text.Get()
				if t == "" {
					return "当前为空"
				}
				return fmt.Sprintf("%d 行 · %d 字节", strings.Count(strings.TrimSpace(t), "\n")+1, len(t))
			}).Style(kit.Faint)
		})
		ui.Show(func() bool { return p.index.Get() && text.Get() != "" }, func() {
			ui.ScrollView().Style(kit.Well, s.MaxHeight(150)).Children(func() {
				ui.Text(text).Style(kit.Mono, s.TextColor(theme.InkSoft), s.LineHeight(1.5))
			})
		})
	})
}

func conflictDialog(p *notesPane) {
	kit.Dialog(p.conflictOpen, kit.DialogOptions{
		Title:       "笔记在你编辑时被更新了",
		Description: "左边是磁盘上的最新版，右边是你的草稿，可以直接在右边改好再保存。",
		Width:       960, Height: 620,
		Body: func() {
			if p.conflict == nil {
				return
			}
			d := p.conflict
			ui.Text(func() string { return kit.DiffStats(d) }).Style(kit.Meta)
			kit.DiffView(d)
		},
		Footer: func() {
			kit.Button("放弃我的修改", func() {
				latest := p.latest.Peek()
				p.conflictOpen.Set(false)
				p.reset(latest, latest.Content)
			}, kit.ButtonOptions{Variant: kit.Ghost})
			kit.Button("用右侧内容保存", func() {
				if p.conflict == nil {
					return
				}
				text := p.conflict.New.String()
				p.setText(text)
				p.doc.Set(p.latest.Peek())
				p.save(false, text)
			}, kit.ButtonOptions{Variant: kit.Primary})
		},
	})
}
