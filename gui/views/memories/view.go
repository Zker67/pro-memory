package memories

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
)

// View is the memory page.
func View(m *model.Model) {
	p := newPage(m)
	p.notes = newNotes(m)
	p.forgetDialog()
	p.addDialog()
	// Keep the editor, selection and scroll position mounted behind the other memory views.
	nav, list := m.Panes().Panes(pageKey)
	ui.Column().Style(kit.Fill, s.Width(s.Fill)).Hidden(p.sharedOpen.Get).Children(func() {
		kit.Workbench{Label: "记忆", Nav: p.nav, List: p.listPane, Detail: p.detail,
			NavWidth: nav, ListWidth: list, Fullscreen: p.fullscreen, NavDrawer: p.drawer}.View()
	})
	ui.Show(p.sharedOpen.Get, func() { p.panel.view() })
	ui.Watch(m.Page.Get, func(page, _ model.Page) {
		if page != model.PageMemories {
			p.sharedOpen.Set(false)
		}
	})

	ui.Watch(p.chip.Get, func(c, _ string) { p.applyChip(c) })
	ui.Watch(p.q, func(q, prev listQuery) {
		if q.Project != prev.Project {
			// The old scope's pinned document must not be the first row the new list chooses.
			p.docs.Set(nil)
		}
		p.load(q, 0)
		if q.View != prev.View || q.Project != prev.Project || q.Realm != prev.Realm || q.Rev != prev.Rev || q.Text != prev.Text ||
			q.Cats != prev.Cats || q.Flags != prev.Flags {
			p.loadCounts(q)
		}
	})
	// The notes pane follows the document the detail shows.
	ui.Watch(func() string {
		if sub := p.subject.Get(); sub.Doc == docProfile || sub.Doc == docNotes {
			return sub.Scope
		}
		return ""
	}, func(scope, _ string) {
		if scope != "" && m.Scope.Peek() != scope {
			m.Scope.Set(scope)
		}
	})
	ui.Watch(m.Nav.Get, func(t, _ model.Target) {
		if t.Page == model.PageMemories {
			p.navigate(t)
		}
	})
	p.shortcuts()
}

// shortcuts are the page's keys, live while it shows and nothing covers it.
func (p *page) shortcuts() {
	m := p.m
	free := func() bool {
		return p.active() && !m.AddFactOpen.Peek() && !m.SettingsOpen.Peek() && !m.HelpOpen.Peek() && !m.RecallOpen.Peek() &&
			!p.notes.snapOpen.Peek() && !p.notes.conflictOpen.Peek() && !p.forget.open.Peek()
	}
	reading := func() bool { return free() && !p.editing.Peek() && !p.notes.editing.Peek() }
	ui.Shortcut(0, ui.KeyJ, func() {
		if reading() {
			p.move(1)
		}
	})
	ui.Shortcut(0, ui.KeyK, func() {
		if reading() {
			p.move(-1)
		}
	})
	ui.Shortcut(0, ui.KeyE, func() {
		if !reading() {
			return
		}
		if p.subject.Peek().Doc == "" {
			p.startEdit()
		} else if p.subject.Peek().Doc != docIndex {
			p.notes.editing.Set(true)
		}
	})
	ui.Shortcut(0, ui.KeyDelete, func() {
		if reading() && p.subject.Peek().Doc == "" {
			facts := p.chosenFacts()
			if len(facts) > 0 && facts[0].Status != "deleted" {
				p.askForget(facts)
			}
		}
	})
	ui.Shortcut(0, ui.KeyEscape, func() {
		if p.sharedOpen.Peek() && m.Page.Peek() == model.PageMemories {
			p.panel.back()
			return
		}
		if !free() {
			return
		}
		switch {
		case p.editing.Peek():
			if !p.editDirty.Peek() {
				p.editing.Set(false)
			}
		case p.notes.editing.Peek() && !p.notes.dirty.Peek():
			p.notes.editing.Set(false)
		case p.fullscreen.Peek():
			p.fullscreen.Set(false)
		case p.drawer.Peek():
			p.drawer.Set(false)
		case p.batch.Peek() || p.chosen.PeekLen() > 1:
			p.batch.Set(false)
			p.chosen.Replace(p.cursor.Peek())
		}
	})
}
