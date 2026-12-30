package memories

import (
	"context"
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/pkg/app"
)

// This is the same session-start document the existing workbench edits.
// Facts and project exceptions are shown separately, never grafted onto it.
func (w *sharedScope) profile() { w.profileAt(0) }
func (w *sharedScope) profileAt(start int) {
	ui.Row().Style(kit.Line, s.Wrap(true), s.Padding(16, 22)).Children(func() {
		ui.Column().Style(kit.Fill, s.Gap(4)).Children(func() {
			ui.Text("全局档案").Style(kit.Title)
			ui.Text("所有项目共用的开场记忆").Style(kit.Small)
		})
		kit.Button("在工作台编辑", func() {
			w.m.Navigate(model.Target{Page: model.PageMemories, Project: app.GlobalKey, Item: model.DocProfile})
		}, kit.ButtonOptions{Icon: "Pencil"})
		kit.Button("查看事实明细", func() { w.factsOpen.Set(true); w.tab.Set(sharedActive) }, kit.ButtonOptions{Icon: "ListTree"})
	})
	offset := ui.NewSignal(start)
	const chunk = 4096
	sharedLoad(offset.Get, func(ctx context.Context, start int) (app.SharedProfilePage, error) {
		return w.api.GlobalProfile(ctx, start, chunk)
	}, func(profile app.SharedProfilePage) {
		if !profile.Available || profile.Body == "" {
			kit.EmptyState("FileText", "当前没有可注入的全局档案", nil)
			return
		}
		ui.ScrollView().Style(kit.Fill, s.Padding(0, 22, 18)).Children(func() {
			ui.Column().Style(kit.Card, s.Width(s.Fill), s.Gap(6)).Children(func() {
				for _, part := range sections(profile.Body) {
					markdown.View(part, nil)
				}
			})
		})
		ui.Row().Style(kit.Line, s.Padding(8, 22, 16)).Children(func() {
			state := "全局注入已关闭"
			if profile.InjectionEnabled {
				state = "开场注入已开启，具体以各客户端设置为准"
			}
			ui.Text(fmt.Sprintf("共 %d 字 · %s", profile.TotalChars, state)).Style(kit.Small, kit.Fill)
			if offset.Peek() > 0 {
				kit.Button("上一段", func() { offset.Set(max(0, offset.Peek()-chunk)) })
			}
			if profile.NextChar > offset.Peek() {
				kit.Button("下一段", func() { offset.Set(profile.NextChar) })
			}
		})
	})
}
