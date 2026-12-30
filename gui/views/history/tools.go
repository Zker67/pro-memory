package history

import (
	"context"
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

// The dialog has no subscription that can start a transcript read. Only
// the explicit menu action launches one request, scoped to the selection.
type toolSummaryDialog struct {
	task    task
	open    *ui.Signal[bool]
	pending *ui.Signal[bool]
	result  *ui.Signal[*app.HistoryToolSummary]
}

func (p *page) mountToolSummary() {
	d := &p.toolDialog
	d.open = ui.NewSignal(false)
	d.pending = ui.NewSignal(false)
	d.result = ui.NewSignal[*app.HistoryToolSummary](nil)
	ui.OnCleanup(d.task.stop)
	ui.Watch(d.open.Get, func(open, _ bool) {
		if !open {
			d.task.stop()
			d.result.Set(nil)
		}
	})
	ui.Watch(p.selected.Get, func(t, prev app.HistoryThread) {
		if t != prev {
			d.open.Set(false)
		}
	})
	ui.Watch(p.request, func(q, prev request) {
		if !q.visible || q.grants != prev.grants || q.filter != prev.filter {
			d.open.Set(false)
		}
	})
	kit.Dialog(d.open, kit.DialogOptions{Title: "工具执行摘要", Width: 480, Height: 300, Dismissable: true,
		Description: "按工具类别统计本次会话，不显示命令、参数和输出。",
		Body: func() {
			ui.ScrollView().Style(kit.Fill, s.Width(s.Fill), s.Gap(10)).Children(func() {
				ui.Dynamic(func() {
					if d.pending.Get() {
						kit.Loading()
						return
					}
					r := d.result.Get()
					if r == nil {
						ui.Text("无法核实原始会话。请检查来源授权，补扫后再试。").Style(kit.Small)
						return
					}
					if r.Calls == 0 {
						ui.Text("未发现可统计的工具调用").Style(kit.Label)
					} else {
						ui.Text(fmt.Sprintf("共 %d 次调用", r.Calls)).Style(kit.Heading)
						for _, row := range r.Groups {
							ui.Row().Style(kit.Line).Children(func() {
								ui.Text(row.Label).Style(kit.Label, kit.Fill)
								ui.Text(fmt.Sprintf("%d 次", row.Calls)).Style(kit.Label)
								ui.Text(fmt.Sprintf("成功 %d", row.Succeeded)).Style(kit.Small)
								if row.Failed > 0 {
									kit.Tag(fmt.Sprintf("失败 %d", row.Failed), theme.Danger)
								}
								if n := row.Calls - row.Succeeded - row.Failed; n > 0 {
									ui.Text(fmt.Sprintf("未知 %d", n)).Style(kit.Small)
								}
							})
						}
					}
					if r.Partial {
						ui.Text("仅统计可核对的部分记录。").Style(kit.Small)
					}
					if r.Unknown > 0 {
						ui.Text("没有明确执行结果的调用标为未知。").Style(kit.Small)
					}
				})
			})
		}})
}

func (p *page) toolSummary(t app.HistoryThread) {
	if !app.HistoryToolsSupported(t.Host) || t.Session == "" || t != p.selected.Peek() || !p.active() {
		return
	}
	d := &p.toolDialog
	d.result.Set(nil)
	d.pending.Set(true)
	d.open.Set(true)
	run(&d.task, p.c, 0, func(ctx context.Context) (app.HistoryToolSummary, error) {
		return p.m.Svc.HistoryTools(ctx, t)
	}, func(r app.HistoryToolSummary, err error) {
		if !d.open.Peek() || t != p.selected.Peek() || !p.active() {
			d.open.Set(false)
			return
		}
		if err == nil {
			d.result.Set(&r)
		}
		d.pending.Set(false)
	})
}
