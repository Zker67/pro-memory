package memories

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/theme"
)

var snapRow = s.Of(s.Gap(2), s.Padding(8, 10), s.Width(s.Fill), s.Cursor(s.CursorPointer), s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.LineMuted),
	s.Hover(s.Background(theme.Hover)))

var snapOn = s.Of(s.Background(theme.Selected), s.TextColor(theme.OnSelected), s.Hover(s.Background(theme.Selected)))

// snapshotsDialog lists the rolling snapshots of the note and diffs the one chosen against the note
// on disk; restoring snapshots the current version first.
func snapshotsDialog(p *notesPane, c *ui.Context) {
	m := p.m
	confirm := ui.NewSignal(false)
	kit.Dialog(p.snapOpen, kit.DialogOptions{
		Title:       "快照历史",
		Description: "每次保存、还原或后台整理改写笔记前都会留一份快照，最多保留最近 5 份。",
		Width:       1240, Height: 720, Dismissable: true,
		Body: func() {
			key := m.Scope.Peek()
			snaps, err := m.Svc.Snapshots(key)
			current, _ := m.Svc.Notes(key)
			if err != nil {
				kit.Empty("OctagonX", "读取快照失败", err.Error())
				return
			}
			if len(snaps) == 0 {
				kit.Empty("History", "还没有快照", "保存一次笔记后，改动前的版本会出现在这里。")
				return
			}
			chosen := ui.NewSignal(snaps[0].Name)
			diffs := map[string]*editor.DiffState{}
			diffFor := func(name string) *editor.DiffState {
				if d, ok := diffs[name]; ok {
					return d
				}
				text, err := m.Svc.ReadSnapshot(key, name)
				if err != nil {
					text = ""
				}
				d := kit.NewDiff("notes.md", text, current.Content, false)
				diffs[name] = d
				return d
			}
			ui.Row().Style(kit.Fill, s.Align(s.Stretch), s.Gap(14)).Children(func() {
				ui.ScrollView().Style(s.Width(300), s.NoShrink(true), s.Gap(0), s.BorderWidth(0, 1, 0, 0), s.BorderColor(theme.Line)).Children(func() {
					for _, sn := range snaps {
						ui.ButtonBase().Label(sn.TakenAt.Format("2006-01-02 15:04:05")).FocusRing(false).
							Style(snapRow, s.When(func() bool { return chosen.Get() == sn.Name }, snapOn)).
							OnClick(func() { chosen.Set(sn.Name) }).Children(func() {
							ui.Text(sn.TakenAt.Format("01-02 15:04:05")).Style(s.FontSize(theme.TextMD), s.FontWeight(s.Medium), s.FontFeatures("tnum"))
							ui.Text(fmt.Sprintf("%s · %d 字节", kit.Ago(sn.TakenAt), sn.Size)).Style(s.FontSize(theme.TextSM), kit.OnRow(func() bool { return chosen.Get() == sn.Name }, theme.InkFaint, theme.OnSelectedMuted))
						})
					}
				})
				ui.Column().Style(kit.Fill, s.Gap(8)).Children(func() {
					ui.Row().Style(kit.Line, s.NoShrink(true)).Children(func() {
						ui.Text("左：快照　右：当前笔记").Style(kit.Small, kit.Fill)
						ui.DynamicOn(chosen.Get, func(name string) {
							d := diffFor(name)
							ui.Text(func() string { return kit.DiffStats(d) }).Style(kit.Meta)
						})
					})
					ui.DynamicOn(chosen.Get, func(name string) { kit.DiffView(diffFor(name)) })
				})
			})
			ui.Row().Style(kit.Line, s.Justify(s.End), s.NoShrink(true)).Children(func() {
				kit.Button("还原此快照", func() { confirm.Set(true) }, kit.ButtonOptions{Variant: kit.Primary, Icon: "RotateCcw"})
			})
			kit.Confirm(confirm, kit.ConfirmOptions{
				Title:        "还原这份快照？",
				Text:         "当前笔记会先存一份快照再被替换；编辑器里未保存的修改会被丢弃。",
				ConfirmLabel: "还原快照",
				OnConfirm: func() {
					doc, err := m.Svc.RestoreSnapshot(key, chosen.Peek(), current.SHA256)
					if err != nil {
						kit.Fail(c, "还原失败", err)
						return
					}
					p.snapOpen.Set(false)
					p.reset(doc, doc.Content)
					m.Reload()
					kit.Done(c, "已还原快照")
				},
			})
		},
	})
}
