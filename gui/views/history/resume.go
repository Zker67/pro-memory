package history

import (
	"context"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

type resumeDialog struct {
	task       task
	open, busy *ui.Signal[bool]
	index      *ui.Signal[int]
	menu       *ui.Signal[*app.HistoryResumeMenu]
}

func (p *page) mountResume() {
	d := &p.resumeDialog
	d.open = ui.NewSignal(false)
	d.busy = ui.NewSignal(false)
	d.menu = ui.NewSignal[*app.HistoryResumeMenu](nil)
	d.index = ui.NewSignal(0)
	ui.OnCleanup(d.task.stop)
	ui.Watch(d.open.Get, func(open, _ bool) {
		if !open {
			d.task.stop()
			d.menu.Set(nil)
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
	kit.Dialog(d.open, kit.DialogOptions{Title: "选择续聊方式", Width: 490, Height: 420, Dismissable: true,
		Body: func() {
			ui.ScrollView().Style(kit.Fill, s.Width(s.Fill), s.Gap(10)).Children(func() { ui.Dynamic(p.resumeBody) })
		},
		Footer: func() {
			kit.Button("取消", func() { d.open.Set(false) })
			kit.Button("确认打开", p.launchResume, kit.ButtonOptions{Variant: kit.Primary}).Disabled(func() bool {
				m := d.menu.Get()
				return d.busy.Get() || m == nil || d.index.Get() >= len(m.Choices)
			})
		},
	})
}

func (p *page) chooseResume() {
	t := p.selected.Peek()
	if t.Session == "" || !p.active() {
		return
	}
	d := &p.resumeDialog
	d.busy.Set(true)
	d.menu.Set(nil)
	d.open.Set(true)
	run(&d.task, p.c, 0, func(ctx context.Context) (app.HistoryResumeMenu, error) {
		return p.m.Svc.HistoryResume(ctx, t)
	}, func(m app.HistoryResumeMenu, err error) {
		if !d.open.Peek() || p.selected.Peek() != t || !p.active() {
			d.open.Set(false)
			return
		}
		if err == nil {
			d.index.Set(m.Preferred(p.m.ResumePreference(m.Key)))
			d.menu.Set(&m)
		}
		d.busy.Set(false)
	})
}

func (p *page) resumeBody() {
	d := &p.resumeDialog
	if d.busy.Get() {
		kit.Loading()
		return
	}
	m := d.menu.Get()
	if m == nil {
		ui.Text("来源已变化，请重新核对后再试。").Style(kit.Small)
		return
	}
	if m.Project != "" {
		ui.Text(m.Project).Style(kit.Label, kit.OneLine).Selectable().TooltipTruncated()
	}
	if m.Notice != "" {
		ui.Text(m.Notice).Style(kit.Small)
	}
	for i, dst := range m.Choices {
		selected := func() bool { return d.index.Get() == i }
		ui.ButtonBase().Label(dst.Label).Checked(selected).OnClick(func() { d.index.Set(i) }).
			Style(kit.Line, s.Width(s.Fill), s.Radius(theme.RadiusMD), s.Padding(8, 10),
				s.BorderWidth(1), s.BorderColor(theme.Line), s.When(selected, s.Background(theme.Selected))).
			Children(func() {
				ui.Column().Style(kit.Fill, s.Gap(3)).Children(func() {
					ui.Text(dst.Label).Style(kit.Label)
					ui.Text(dst.Detail).Style(kit.Small)
				})
				ui.Show(selected, func() { kit.Icon("Check", 16) })
			})
	}
	t := p.selected.Peek()
	if m.Command != "" {
		ui.Text(m.Command).Style(kit.Small, kit.OneLine).Selectable().TooltipTruncated()
	}
	ui.Row().Style(kit.Line).Children(func() {
		if m.Command != "" {
			kit.LinkButton("Copy", "复制续聊命令", func() {
				d.open.Set(false)
				p.copyAction(t, "续聊命令已复制，请在原项目目录运行", func(a app.HistoryActions) string { return a.ResumeCommand })
			})
		}
		if m.Link != "" {
			kit.LinkButton("Link", "复制续聊链接", func() {
				d.open.Set(false)
				p.copyAction(t, "续聊链接已复制", func(a app.HistoryActions) string { return a.ResumeLink })
			})
		}
	})
}

func (p *page) launchResume() {
	d := &p.resumeDialog
	m, i, t := d.menu.Peek(), d.index.Peek(), p.selected.Peek()
	if !d.open.Peek() || d.busy.Peek() || !p.active() || m == nil || i < 0 || i >= len(m.Choices) {
		return
	}
	choice := m.Choices[i]
	d.busy.Set(true)
	run(&d.task, p.c, 0, func(ctx context.Context) (string, error) {
		return p.m.Svc.ResumeHistory(ctx, t, choice)
	}, func(clipboard string, err error) {
		d.open.Set(false)
		if t != p.selected.Peek() || !p.active() {
			return
		}
		if err != nil {
			kit.Note(p.c, "无法打开，请检查来源和客户端后重试")
			p.loadActions(t)
			return
		}
		p.m.RememberResume(m.Key, choice.ID, choice.Desktop)
		p.m.SavePrefs()
		if clipboard != "" {
			p.c.WriteClipboard(clipboard)
			kit.Note(p.c, "续聊命令已复制，请粘贴到 IDE 内置终端")
		} else {
			kit.Note(p.c, "已向 "+choice.Label+" 发送打开请求")
		}
	})
}
