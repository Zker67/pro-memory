// Package memories is the memory page: the scopes (the global profile and every project, by realm
// and hub) on the left, and for the scope chosen its session-start notes (with their budget, the
// boot index slot, snapshots and conflict-safe saving) and its atomic facts (recall or literal
// search, verify, forget, add).
package memories

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

var headerStyle = s.Of(kit.Line, s.Gap(10), s.Padding(14, 20, 10, 20), s.NoShrink(true), s.MinWidth(0))

// View is the memories page.
func View(m *model.Model) {
	treeWidth := ui.NewSignal[float32](260)
	notes := newNotes(m)
	ui.Split(treeWidth, func() { tree(m, notes) }, func() {
		ui.Column().Style(kit.Fill, s.Height(s.Fill)).Children(func() { workspace(m, notes) })
	}).Reset(260).Style(s.Width(s.Fill), s.Height(s.Fill))
}

func workspace(m *model.Model, notes *notesPane) {
	tab := ui.NewSignal(0)
	ui.Row().Style(headerStyle).Children(func() {
		ui.Column().Style(kit.Fill, s.Gap(3)).Children(func() {
			ui.Row().Style(kit.Line).Children(func() {
				ui.Text(func() string { return m.ScopeName(m.Scope.Get()) }).Style(kit.PageHead, kit.OneLine)
				ui.Dynamic(func() { scopeChips(m, m.Scope.Get()) })
			})
			ui.Text(func() string {
				m.Revision.Get()
				return m.Svc.NotesPath(m.Scope.Get())
			}).Style(kit.Meta, kit.OneLine)
		})
		ui.Segmented(tab, "开场笔记", "原子事实").Label("内容")
	})
	ui.TabPanels(tab, func() { notes.view() }, func() { facts(m) })
}

func scopeChips(m *model.Model, key string) {
	if key == app.GlobalKey {
		kit.Chip("所有项目共享", theme.InkSoft)
		return
	}
	p, ok := m.Project(key)
	if !ok {
		return
	}
	if p.Mode == "repo" {
		kit.Chip("跨机同步", theme.Info)
	}
	switch p.Role {
	case app.RoleHub:
		kit.Chip("Hub", theme.InkSoft)
	case app.RoleReference:
		kit.Chip("参考仓库", theme.InkSoft)
	}
	if p.Realm != "" {
		kit.Chip(p.Realm, theme.InkSoft)
	}
	if p.Status != app.ProjectActive {
		kit.Chip("已归档", theme.Warning)
	}
	if p.Missing {
		kit.Chip("目录不存在", theme.Danger)
	}
}
