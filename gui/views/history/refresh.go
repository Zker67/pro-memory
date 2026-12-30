package history

import (
	"context"
	"errors"
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

func (p *page) refreshButton() {
	disabled := func() bool {
		if p.refreshing.Get() || len(p.clients.Get().active) == 0 {
			return true
		}
		for _, src := range p.m.SyncStatus.Get().Sources {
			if src.State == "scanning" {
				return true
			}
		}
		return false
	}
	var disposed bool
	ui.OnCleanup(func() { disposed = true })
	ui.Watch(func() string { return p.clients.Get().grants }, func(_, _ string) {
		if p.refreshCancel != nil {
			p.refreshCancel()
			p.progress.Set("正在停止补扫…")
		}
	})
	refresh := func() {
		if !p.active() || ui.Untrack(disabled) {
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		p.refreshCancel = cancel
		p.refreshing.Set(true)
		p.progress.Set("正在核对会话来源…")
		host, grants := p.host.Peek(), p.clients.Peek().grants
		kit.Async(p.c, func() (app.RefreshResult, error) {
			return p.m.Svc.RefreshSources(ctx, host, func(info app.SourceProgress) {
				p.c.Post(func() {
					if ctx.Err() == nil && !disposed && p.clients.Peek().grants == grants {
						p.progress.Set(fmt.Sprintf("正在补扫 %s · %d/%d", hostName(info.Host), info.Index, info.Total))
					}
				})
			})
		}, func(result app.RefreshResult, err error) {
			defer cancel()
			if disposed {
				return
			}
			p.refreshCancel = nil
			p.refreshing.Set(false)
			p.progress.Set("")
			// The revision drives the normal query, preserving the reader's
			// current view even if they navigated while the worker ran.
			p.m.Reload()
			if p.clients.Peek().grants != grants || !p.active() {
				return
			}
			switch {
			case ctx.Err() != nil:
				kit.Note(p.c, "已停止补扫", "已收录的消息会保留")
			case errors.Is(err, app.ErrScanBusy):
				kit.Note(p.c, "已有补扫在进行")
			case err != nil:
				kit.Fail(p.c, "会话刷新未完成", err)
			case len(result.Failed) > 0:
				detail := hostName(result.Failed[0]) + " 未能完整读取"
				if len(result.Failed) > 1 {
					detail = fmt.Sprintf("%d 个来源未能完整读取", len(result.Failed))
				}
				kit.Note(p.c, "部分会话刷新失败", detail+"，请检查对话来源")
			default:
				kit.Done(p.c, "会话已刷新", fmt.Sprintf("已核对 %d 个来源，新增 %d 条消息", result.Sources, result.Added))
			}
		})
	}
	ui.Shortcut(ui.Cmd, ui.KeyR, refresh)
	kit.IconButton("RefreshCw", "刷新会话列表", refresh, small).Disabled(disabled).
		Tooltip("增量补扫当前客户端或全部已授权来源 (Ctrl+R)")
}

func (p *page) refreshStatus() {
	ui.Dynamic(func() {
		manual := p.refreshing.Get()
		var label string
		if !manual {
			var count int
			for _, src := range p.m.SyncStatus.Get().Sources {
				if src.State == "scanning" && (p.host.Get() == "" || p.host.Get() == src.Host) {
					count++
					label = "正在核对 " + hostName(src.Host)
				}
			}
			if count == 0 {
				return
			}
			if count > 1 {
				label = fmt.Sprintf("正在核对 %d 个来源", count)
			}
		}
		ui.Row().Style(kit.Line, s.Padding(5, 10), s.NoShrink(true), s.Background(theme.Muted)).Children(func() {
			kit.Spinner(13)
			if manual {
				ui.Text(p.progress).Style(kit.Small, kit.Fill, kit.OneLine).Tooltip(p.progress)
				kit.LinkButton("", "停止补扫", func() {
					if p.refreshCancel != nil {
						p.refreshCancel()
						p.progress.Set("正在停止补扫…")
					}
				})
			} else {
				ui.Text(label).Style(kit.Small, kit.Fill, kit.OneLine)
			}
		})
	})
}
