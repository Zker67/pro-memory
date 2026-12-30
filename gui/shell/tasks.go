package shell

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/gui/views/settings"
	"github.com/Zker67/pro-memory/pkg/app"
)

// spin is the icon name of the running state, drawn as a turning spinner.
const spin = "spin"

// stateIcon draws a state's icon: the spinner while running.
func stateIcon(look taskState, n float32) ui.Element {
	if look.icon == spin {
		return ui.Spinner().Style(s.Width(n), s.Height(n), s.TextColor(look.tone), s.NoShrink(true))
	}
	return kit.Icon(look.icon, n).Style(s.TextColor(look.tone))
}

// taskState is the background consolidation as the indicator shows it.
type taskState struct {
	icon, text string
	tone       s.Color
	count      int64
}

func taskLook(m *model.Model) taskState {
	if !m.ServiceStatus.Get().Enabled {
		return taskState{"Power", "服务已关闭", theme.Warning, 0}
	}
	ss := m.SyncStatus.Get()
	if ss.LoadError != "" {
		return taskState{"TriangleAlert", ss.LoadError, theme.Danger, 0}
	}
	switch {
	case m.SyncBusy.Get() != "" || ss.Running:
		return taskState{spin, "正在整理", theme.Info, ss.PendingJobs}
	case ss.ReviewJobs > 0:
		return taskState{"TriangleAlert", fmt.Sprintf("%d 个批次待核对", ss.ReviewJobs), theme.Warning, ss.PausedJobs}
	case ss.PausedJobs > 0:
		return taskState{"TriangleAlert", fmt.Sprintf("%d 个批次挂起", ss.PausedJobs), theme.Warning, ss.PausedJobs}
	case ss.LastError != "" && ss.LastErrorAt.After(ss.LastSyncAt):
		return taskState{"OctagonX", "上次整理失败", theme.Danger, 0}
	case ss.PendingCaptures > 0 && ss.PendingJobs > 0:
		return taskState{"CircleDashed", fmt.Sprintf("%d 条消息 · %d 个批次", ss.PendingCaptures, ss.PendingJobs), theme.InkSoft, 0}
	case ss.PendingJobs > 0:
		return taskState{"CircleDashed", fmt.Sprintf("%d 个批次待整理", ss.PendingJobs), theme.InkSoft, ss.PendingJobs}
	case ss.PendingCaptures > 0:
		return taskState{"CircleDashed", fmt.Sprintf("%d 条消息待整理", ss.PendingCaptures), theme.InkSoft, ss.PendingCaptures}
	}
	cfg := m.Config.Get()
	if cfg.Collector.Mode == "off" {
		return taskState{"CircleDashed", "会话采集已关闭", theme.InkFaint, 0}
	}
	if len(cfg.Collector.ActiveRoots()) == 0 {
		return taskState{"CircleDashed", "尚未启用会话来源", theme.InkFaint, 0}
	}
	for _, src := range ss.Sources {
		if src.State == "partial" || src.State == "unavailable" {
			return taskState{"TriangleAlert", "会话来源有异常", theme.Warning, 0}
		}
	}
	if len(cfg.Collector.ExtractRoots()) == 0 {
		return taskState{"CircleDashed", "仅采集会话，未启用提炼", theme.InkFaint, 0}
	}
	return taskState{"CircleDashed", "暂无待整理消息", theme.InkFaint, 0}
}

// tasks is the background task indicator: what the consolidation is doing, and a panel with its
// queues, its last run and its actions.
func tasks(m *model.Model) {
	c := ui.Current()
	open := ui.NewSignal(false)
	svcBusy := ui.NewSignal(false)
	look := ui.NewMemoFunc(func() taskState { return taskLook(m) }, nil)
	toggleService := func(enable bool) {
		if svcBusy.Peek() {
			return
		}
		svcBusy.Set(true)
		kit.Async(c, func() (app.ServiceStatus, error) {
			return m.Svc.SetServiceEnabled(enable)
		}, func(_ app.ServiceStatus, err error) {
			svcBusy.Set(false)
			if err != nil {
				kit.Fail(c, "切换服务状态失败", err)
				return
			}
			m.Reload()
			if enable {
				kit.Done(c, "记忆服务已启动")
			} else {
				kit.Done(c, "记忆服务已关闭")
			}
		})
	}
	var anchor ui.Element
	anchor = ui.ButtonBase().Label(func() string { return look.Get().text }).FocusRing(false).
		Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(5), s.Height(28), s.Padding(0, 8), s.Cursor(s.CursorPointer),
			s.TextColor(func() s.Color { return look.Get().tone }), s.Radius(theme.RadiusMD), s.Hover(s.Background(theme.Hover)),
			s.When(open.Get, s.Background(theme.Pressed))).
		Tooltip(func() string { return look.Get().text }).OnClick(func() { open.Set(!open.Peek()) }).Children(func() {
		ui.Dynamic(func() {
			status := look.Get()
			if status.icon == "CircleDashed" {
				status.icon = "Activity"
			}
			stateIcon(status, 16)
		})
		ui.Show(func() bool { return look.Get().count > 0 }, func() {
			ui.Text(func() string { return fmt.Sprint(look.Get().count) }).Style(s.Font(theme.Mono), s.FontSize(theme.TextSM), kit.NoWrap)
		})
	})
	ui.PopoverBase(anchor, open, func(panel ui.Element) {
		panel.Style(kit.PopoverPanel, s.Width(420), s.Padding(0), s.Gap(0))
		ui.Row().Style(kit.Line, s.Padding(12, 14), s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Line)).Children(func() {
			ui.Dynamic(func() { stateIcon(look.Get(), 15) })
			ui.Text(func() string { return look.Get().text }).Style(kit.Heading, kit.Fill)
			ui.Text(func() string { return "上次整理 " + kit.Ago(m.SyncStatus.Get().LastSyncAt) }).Style(kit.Faint, kit.NoWrap)
		})
		ui.Row().Style(kit.Line, s.Gap(8), s.Padding(10, 14), s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Line)).Children(func() {
			ui.Column().Style(kit.Fill, s.Gap(2)).Children(func() {
				ui.Row().Style(kit.Line, s.Gap(6)).Children(func() {
					ui.Text("记忆服务").Style(s.FontSize(theme.TextMD), s.FontWeight(s.Medium))
					ui.Dynamic(func() {
						if m.ServiceStatus.Get().Enabled {
							kit.Chip("运行中", theme.Success)
						} else {
							kit.Chip("已关闭", theme.InkSoft)
						}
					})
				})
				ui.Text(func() string {
					st := m.ServiceStatus.Get()
					if !st.Enabled {
						return "已暂停 Hook、会话采集与后台整理"
					}
					if st.BackgroundRunning {
						phase := "正在整理"
						if st.BackgroundState == "waiting" {
							phase = "等待空闲"
						}
						return fmt.Sprintf("后台进程 PID %d · %s", st.BackgroundPID, phase)
					}
					if n := len(m.Config.Get().Hosts.Disabled); n > 0 {
						return fmt.Sprintf("已停用 %d 个宿主的 Hook", n)
					}
					return "未单独停用宿主 Hook"
				}).Style(kit.Meta, kit.OneLine)
			})
			ui.Dynamic(func() {
				if m.ServiceStatus.Get().Enabled {
					kit.Button("关闭服务", func() { toggleService(false) }, kit.ButtonOptions{Small: true, Icon: "Power", Variant: kit.Ghost}).Disabled(svcBusy)
				} else {
					kit.Button("启动服务", func() { toggleService(true) }, kit.ButtonOptions{Small: true, Icon: "Power", Variant: kit.Primary}).Disabled(svcBusy)
				}
			})
		})
		ui.Column().Style(s.Padding(10, 14), s.Gap(6)).Children(func() {
			line := func(label string, v func() int64) {
				ui.Row().Style(kit.Spread).Children(func() {
					ui.Text(label).Style(kit.Small)
					ui.Text(func() string {
						if m.SyncStatus.Get().LoadError != "" {
							return "—"
						}
						return fmt.Sprint(v())
					}).Style(s.Font(theme.Mono), s.FontSize(theme.TextSM), s.TextColor(theme.Ink))
				})
			}
			ui.Show(func() bool { return m.SyncStatus.Get().LoadError != "" }, func() {
				kit.Button("重新读取状态", m.Reload, kit.ButtonOptions{Small: true})
			})
			line("待整理消息", func() int64 { return m.SyncStatus.Get().PendingCaptures })
			line("待处理批次", func() int64 { return m.SyncStatus.Get().PendingJobs })
			line("挂起批次", func() int64 { return m.SyncStatus.Get().PausedJobs })
			ui.Show(func() bool {
				for _, src := range m.SyncStatus.Get().Sources {
					if src.State == "partial" || src.State == "unavailable" {
						return true
					}
				}
				return false
			}, func() {
				kit.Button("检查异常来源", func() { open.Set(false); m.OpenSourceSettings("") }, kit.ButtonOptions{Small: true, Icon: "TriangleAlert"})
			})
			ui.Show(func() bool { return m.SyncStatus.Get().ReviewJobs > 0 }, func() {
				line("其中待核对（跳过重试）", func() int64 { return m.SyncStatus.Get().ReviewJobs })
			})
			ui.Show(func() bool { return m.SyncStatus.Get().LastError != "" }, func() {
				ui.Text(func() string {
					ss := m.SyncStatus.Get()
					return kit.Ago(ss.LastErrorAt) + "：" + model.HumanError(fmt.Errorf("%s", ss.LastError))
				}).Style(kit.Small, s.TextColor(theme.Danger), s.MaxLines(4))
			})
			ui.Show(func() bool { return m.SyncStatus.Get().LLMError != "" }, func() {
				ui.Text(func() string {
					return "整理模型：" + model.HumanError(fmt.Errorf("%s", m.SyncStatus.Get().LLMError))
				}).
					Style(kit.Small, s.TextColor(theme.Warning), s.MaxLines(3))
			})
		})
		ui.Row().Style(kit.Line, s.Gap(6), s.Padding(10, 14), s.BorderWidth(1, 0, 0, 0), s.BorderColor(theme.Line)).Children(func() {
			run := func(retry bool) {
				m.StartSync(c, retry)
			}
			kit.Button(func() string {
				if m.SyncBusy.Get() != "" {
					return "整理中…"
				}
				return "立即整理"
			}, func() { run(false) }, kit.ButtonOptions{Variant: kit.Primary, Icon: "Play", Small: true}).
				Disabled(func() bool { return m.SyncBlocked() })
			kit.Button("恢复挂起", func() { run(true) }, kit.ButtonOptions{Small: true, Icon: "RotateCcw"}).
				Disabled(func() bool { return m.SyncBlocked() || m.SyncStatus.Get().RetryableJobs() == 0 })
			ui.Show(func() bool { return m.SyncBusy.Get() != "" }, func() {
				kit.Button("取消", func() {
					if m.SyncCancel != nil {
						m.SyncCancel()
					}
				}, kit.ButtonOptions{Small: true, Variant: kit.Ghost})
			})
			ui.Box().Style(s.Grow(1))
			kit.Button("服务与宿主", func() {
				open.Set(false)
				m.OpenSettings(settings.TabServiceHooks)
			}, kit.ButtonOptions{Small: true, Variant: kit.Ghost})
			kit.Button("查看日志", func() {
				open.Set(false)
				m.Navigate(model.Target{Page: model.PageOrganize, View: "log"})
			}, kit.ButtonOptions{Small: true, Variant: kit.Ghost})
		})
	}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 6})
}
