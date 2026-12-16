package tidy

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

var kindNames = map[string]string{
	"llm_error":           "模型调用失败",
	"parse_error":         "模型输出无法解析",
	"output_truncated":    "输出被截断",
	"quota_error":         "额度不足",
	"context_length":      "输入超长",
	"content_rejection":   "内容审核拒绝",
	"llm_param_downgrade": "参数降级重试",
	"low_signal_skip":     "无有效信号",
	"batch_ok":            "整理完成",
}

func kindName(k string) string {
	if n, ok := kindNames[k]; ok {
		return n
	}
	if k == "" {
		return "记录"
	}
	return k
}

func levelTone(level string) s.Color {
	switch level {
	case "error":
		return theme.Danger
	case "warn":
		return theme.Warning
	}
	return theme.InkSoft
}

// syncPanel shows the consolidation queues, runs a sync, and lists sync.log.
func syncPanel(m *model.Model) {
	c := ui.Current()
	level := ui.NewSignal(0) // 0 all, 1 warnings and errors, 2 errors
	entries := ui.NewSignalFunc[[]app.SyncLogEntry](nil, nil)
	ui.Watch(m.Revision.Get, func(_, _ int) {
		kit.Async(c, func() ([]app.SyncLogEntry, error) { return m.Svc.SyncLog(100) }, func(e []app.SyncLogEntry, err error) {
			if err == nil {
				entries.Set(e)
			}
		})
	})
	shown := ui.NewMemoFunc(func() []app.SyncLogEntry {
		var out []app.SyncLogEntry
		for _, e := range entries.Get() {
			switch level.Get() {
			case 1:
				if e.Level == "info" {
					continue
				}
			case 2:
				if e.Level != "error" {
					continue
				}
			}
			out = append(out, e)
		}
		return out
	}, nil)
	run := func(retry bool) {
		m.StartSync(c, retry, func(out string, err error) {
			switch {
			case err != nil:
				kit.Fail(c, "整理没有完成", fmt.Errorf("%s", model.HumanError(err)))
			case strings.Contains(out, "No new signal"):
				kit.Note(c, "没有新的对话需要整理")
			default:
				kit.Done(c, "整理完成", "新的记忆已写入")
			}
		})
	}
	busy := func() bool { return m.SyncBusy.Get() != "" || m.SyncStatus.Get().Running }

	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(theme.Paper)).Children(func() {
		ui.Column().Style(s.Padding(16, 18, 12, 18), s.Gap(14), s.NoShrink(true)).Children(func() {
			ui.Row().Style(kit.Line).Children(func() {
				ui.Text("后台整理").Style(kit.Title, kit.Fill)
				ui.Show(busy, func() {
					kit.Spinner(14)
					ui.Text("进行中").Style(kit.Small)
				})
			})
			ui.Row().Style(s.Gap(18), s.Wrap(true), s.GapY(10)).Children(func() {
				kit.Stat(func() string { return fmt.Sprint(m.SyncStatus.Get().PendingCaptures) }, "待处理采集", theme.Ink)
				kit.Stat(func() string { return fmt.Sprint(m.SyncStatus.Get().PendingJobs) }, "待整理批次", theme.Ink)
				kit.Stat(func() string { return fmt.Sprint(m.SyncStatus.Get().PausedJobs) }, "挂起批次", theme.Warning)
				kit.Stat(func() string { return kit.Ago(m.SyncStatus.Get().LastSyncAt) }, "上次整理", theme.Ink)
			})
			ui.Show(func() bool { return m.SyncStatus.Get().LLMError != "" }, func() {
				ui.Row().Style(kit.Line, kit.Well).Children(func() {
					kit.Icon("Info", 14).Style(kit.Soft)
					ui.Text(func() string {
						return "整理模型未就绪：" + model.HumanError(fmt.Errorf("%s", m.SyncStatus.Get().LLMError))
					}).Style(kit.Small, kit.Fill)
				})
			})
			ui.Show(func() bool { return m.SyncStatus.Get().LastError != "" }, func() {
				ui.Column().Style(kit.Well, s.Gap(4), s.Background(theme.Tint(theme.Danger, 0.08))).Children(func() {
					ui.Text(func() string { return "最近一次失败 · " + kit.Ago(m.SyncStatus.Get().LastErrorAt) }).Style(kit.Label, s.TextColor(theme.Danger))
					ui.Text(func() string { return m.SyncStatus.Get().LastError }).Style(kit.Small, s.MaxLines(4))
				})
			})
			ui.Row().Style(kit.Line).Children(func() {
				kit.Button(func() string {
					if m.SyncBusy.Get() == "sync" {
						return "正在整理…"
					}
					return "立即整理"
				}, func() { run(false) }, kit.ButtonOptions{Variant: kit.Primary, Icon: "RefreshCw"}).
					Disabled(func() bool { return busy() || m.SyncStatus.Get().LLMError != "" })
				kit.Button("恢复挂起批次", func() { run(true) }, kit.ButtonOptions{Icon: "RotateCcw"}).
					Disabled(func() bool { return busy() || m.SyncStatus.Get().PausedJobs == 0 || m.SyncStatus.Get().LLMError != "" })
				ui.Show(func() bool { return m.SyncBusy.Get() != "" }, func() {
					kit.Button("停止", func() {
						if m.SyncCancel != nil {
							m.SyncCancel()
						}
					}, kit.ButtonOptions{Variant: kit.Ghost})
				})
			})
		})
		ui.Box().Style(kit.Divider)
		ui.Row().Style(kit.Line, s.Padding(10, 18), s.NoShrink(true)).Children(func() {
			ui.Text("整理日志").Style(kit.Heading, kit.Fill)
			ui.Segmented(level, "全部", "警告", "错误").Label("日志级别")
		})
		ui.Show(func() bool { return len(shown.Get()) == 0 }, func() {
			kit.Empty("FileText", "暂无日志", "")
		}, func() {
			ui.List(shown, func(e app.SyncLogEntry) string { return e.Timestamp + e.Kind + e.ProjectKey + e.Detail }, func(e app.SyncLogEntry, _ ui.ListRow) {
				logRow(c, e)
			}).Label("整理日志").Style(kit.Fill, s.Padding(0, 10, 10, 10))
		})
	})
}

func logRow(c *ui.Context, e app.SyncLogEntry) {
	when := e.Timestamp
	if t, err := time.Parse(time.RFC3339, e.Timestamp); err == nil {
		when = t.Local().Format("01-02 15:04:05")
	}
	el := ui.Column().Style(s.Gap(3), s.Padding(8), s.Radius(theme.RadiusMD), s.Hover(s.Background(theme.Hover))).Children(func() {
		ui.Row().Style(kit.Line, s.Gap(6)).Children(func() {
			ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(levelTone(e.Level)), s.NoShrink(true))
			ui.Text(kindName(e.Kind)).Style(s.FontSize(theme.TextMD), s.FontWeight(s.Medium), s.TextColor(levelTone(e.Level)), kit.NoWrap)
			if e.Project != "" {
				ui.Text(e.Project).Style(kit.Small, kit.OneLine, kit.Fill)
			} else {
				ui.Box().Style(s.Grow(1))
			}
			ui.Text(when).Style(kit.Meta, kit.NoWrap)
		})
		if e.Detail != "" {
			ui.Text(e.Detail).Style(kit.Small, s.MaxLines(3))
		}
		if e.Messages > 0 {
			ui.Text(fmt.Sprintf("%d 条消息 · %s", e.Messages, e.Mode)).Style(kit.Faint)
		}
	})
	el.ContextMenu(func(menu *ui.Menu) {
		menu.Item("复制详情").OnClick(func() {
			c.WriteClipboard(fmt.Sprintf("%s [%s] %s %s %s", e.Timestamp, e.Level, e.Kind, e.Project, e.Detail))
		})
	})
}
