package memories

import (
	"errors"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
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
	// editing shows the editor (a draft always does).
	editing *ui.Signal[bool]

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
		editing:      ui.NewSignal(false),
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
		p.editing.Set(p.dirty.Peek())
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
	p.editing.Set(false)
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
