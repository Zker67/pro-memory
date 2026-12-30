package memories

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

// Each trace belongs to one project, even when the fact is global.
// A batch reference is context, never an assertion of exact attribution.
func (w *sharedScope) showTrace(in app.SharedTraceInput) {
	reverse := in.Session != ""
	title := "记忆来源"
	if reverse {
		title = "这段会话关联的记忆"
		if in.MessageID > 0 {
			title = "这条消息关联的记忆"
		}
	}
	ui.Row().Style(kit.Line, s.Padding(12, 18), s.Gap(12)).Children(func() {
		ui.Text(title).Style(kit.Title, kit.Fill)
		if reverse {
			kit.LinkButton("Undo2", "回到原话", func() { w.openMessage(in.Session, in.MessageID, 0) })
			if in.MessageID > 0 {
				kit.Button("查看整段会话的关联", func() { in.MessageID = 0; w.trace.Set(in) }, kit.ButtonOptions{Small: true})
			}
		}
		if w.tab.Peek() == sharedFind || w.factsOpen.Peek() {
			kit.Button("返回列表", func() { w.trace.Set(app.SharedTraceInput{}) }, kit.ButtonOptions{Small: true})
		}
	})
	if w.key == "" {
		kit.EmptyState("Folder", "请选择原始证据所在的项目", nil)
		return
	}
	offset := ui.NewSignal(0)
	sharedLoad(func() app.SharedTraceInput { q := in; q.Limit = findLimit; q.Offset = offset.Get(); return q }, w.api.Trace, func(page app.SharedTracePage) {
		if page.Unavailable > 0 {
			ui.Text(fmt.Sprintf("%d 项来源已变更或不可用", page.Unavailable)).Style(kit.Small, s.TextColor(theme.Warning), s.Padding(4, 18))
		}
		if len(page.Items) == 0 && page.NextOffset == 0 && offset.Peek() == 0 {
			kit.EmptyState("Search", "当前项目没有可核实的关联记录", nil)
			return
		}
		selected := ui.NewSignal(-1)
		sharedSplit(func() {
			ui.ScrollView().Style(kit.Fill, s.Padding(8), s.Gap(4)).Children(func() {
				for i, hit := range page.Items {
					sub := "原话"
					if hit.Kind == "batch" {
						sub = "同批提炼材料"
					} else if hit.Kind == "native" {
						sub = "原生记忆"
					}
					sharedRow(hit.Snippet, clientName(hit.Agent)+" · "+sub, hit.Agent, func() bool { return selected.Get() == i }, func() { selected.Set(i) })
				}
			})
			resultPager(offset.Peek(), len(page.Items), findLimit, page.NextOffset, func(n int) { offset.Set(n) })
		}, func() {
			ui.DynamicOn(selected.Get, func(i int) {
				if i < 0 {
					kit.EmptyState("Link2", "选择一项查看详情", nil)
					return
				}
				hit := page.Items[i]
				if hit.Kind == "batch" {
					ui.Text("来自同一提炼批次，具体依据需结合原文核对。").Style(kit.Small, s.Padding(14, 20, 0), s.Width(s.Fill))
				}
				if reverse {
					w.result(app.SharedFindHit{Source: "fact", ID: hit.ID}, nil)
					return
				}
				if hit.Kind == "native" {
					// The first bounded passage includes the title and kind. Avoid
					// opening the same document once just to obtain metadata.
					w.result(app.SharedFindHit{Source: "native", Agent: hit.Agent, Version: hit.Version, CharOffset: hit.CharOffset, Grant: hit.Grant, Ref: hit.Ref}, func() { selected.Set(-1) })
					return
				}
				ui.ScrollView().Style(kit.Fill, s.Padding(20), s.Gap(14)).Children(func() {
					sharedBlock(clientName(hit.Agent), hit.Snippet)
					kit.Button("打开原会话", func() { w.openMessage(hit.Session, hit.MessageID, hit.CharOffset) }, kit.ButtonOptions{Icon: "History", Variant: kit.Primary})
				})
			})
		})
	})
}
