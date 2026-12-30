package history

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/pkg/app"
)

func (p *page) setActions(a app.HistoryActions, err error) {
	if err != nil {
		a = app.HistoryActions{SourceStatus: "来源暂不可用"}
	} else if a.SourceStatus == "" {
		a.SourceStatus = "暂无来源信息"
	}
	p.actions.Set(a)
}

// Inspect one selected source only after rapid keyboard navigation settles.
func (p *page) loadActions(t app.HistoryThread) {
	p.actions.Set(app.HistoryActions{})
	run(&p.actionTask, p.c, 120*time.Millisecond, func(ctx context.Context) (app.HistoryActions, error) {
		return p.m.Svc.HistoryActions(ctx, t)
	}, p.setActions)
}

func (p *page) actionButton() {
	ui.Show(func() bool {
		a := p.actions.Get()
		return a.ResumeCommand != "" || a.ResumeLink != ""
	}, func() {
		kit.IconButton("Play", "选择续聊方式", p.chooseResume, small)
	})
	kit.IconButton("Ellipsis", "会话操作", nil, small).
		Disabled(func() bool { return p.actions.Get().SourceStatus == "" }).
		PopoverMenuButton(func(menu *ui.Menu) {
			t, a := p.selected.Peek(), p.actions.Peek()
			if app.SourceBase(t.Host) == "codex" {
				menu.Item("查看关联原生记忆").OnClick(func() { p.openNative(t) })
				menu.Separator()
			}
			if app.HistoryToolsSupported(t.Host) {
				menu.Item("查看工具摘要").OnClick(func() { p.toolSummary(t) })
				menu.Separator()
			}
			menu.Item(a.SourceStatus).Disabled(true)
			item := func(label, note string, value func(app.HistoryActions) string) {
				if value(a) != "" {
					menu.Item(label).OnClick(func() { p.copyAction(t, note, value) })
				}
			}
			item("复制续聊命令", "续聊命令已复制，请在原项目目录运行", func(a app.HistoryActions) string { return a.ResumeCommand })
			item("复制续聊链接", "续聊链接已复制", func(a app.HistoryActions) string { return a.ResumeLink })
			item("复制来源路径", "来源路径已复制", func(a app.HistoryActions) string { return a.SourcePath })
		})
}

// A menu can outlive an authorization or a source file. Recheck on click,
// keeping clipboard-only actions separate from explicit launches.
func (p *page) copyAction(t app.HistoryThread, note string, value func(app.HistoryActions) string) {
	if t != p.selected.Peek() {
		return
	}
	run(&p.copyTask, p.c, 0, func(ctx context.Context) (app.HistoryActions, error) {
		return p.m.Svc.HistoryActions(ctx, t)
	}, func(a app.HistoryActions, err error) {
		if t != p.selected.Peek() || !p.active() {
			return
		}
		p.setActions(a, err)
		text := value(p.actions.Peek())
		if text == "" {
			kit.Note(p.c, "来源已变化，无法复制")
			return
		}
		p.c.WriteClipboard(text)
		kit.Note(p.c, note)
	})
}
