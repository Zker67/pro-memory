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
	"job_dropped":         "已手动丢弃",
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

func logWhen(e app.SyncLogEntry) string {
	if t, err := time.Parse(time.RFC3339, e.Timestamp); err == nil {
		return t.Local().Format("01-02 15:04:05")
	}
	return e.Timestamp
}

func logText(e app.SyncLogEntry) string {
	return fmt.Sprintf("%s [%s] %s %s %s", e.Timestamp, e.Level, e.Kind, e.Project, e.Detail)
}

// captureDetail shows a capture waiting for the next sync.
func (p *page) captureDetail(c app.PendingCapture) {
	m := p.m
	kit.PaneHead(func() {
		ui.Text(clip(c.Text, 80)).Style(kit.HeadTitle)
	}, func() {
		p.syncButton(false)
	}, func() {
		ui.Row().Style(kit.Line, s.Gap(10), s.Wrap(true)).Children(func() {
			kit.Tag("待整理捕获", theme.InkSoft)
			kit.MetaItem("Folder", c.ProjectName)
			kit.MetaItem("Bot", c.Host)
			kit.MetaItem("Clock", kit.Ago(time.Unix(c.CreatedAt, 0)))
		})
	})
	ui.ScrollView().Style(kit.PaneBody).Children(func() {
		ui.Text(c.Text).Style(kit.Body, s.LineHeight(1.7)).Selectable()
		ui.Show(func() bool { return m.SyncStatus.Get().LLMError != "" }, func() {
			kit.Notice("TriangleAlert", theme.Warning, func() string { return "整理模型还没准备好，这条会一直排队" }, func() {
				kit.Button("打开设置", func() { m.SettingsOpen.Set(true) }, kit.ButtonOptions{Small: true})
			})
		})
	})
}

// jobDetail shows a staged consolidation batch.
func (p *page) jobDetail(j app.SyncJobInfo) {
	kit.PaneHead(func() {
		title := fmt.Sprintf("批次 #%d", j.ID)
		ui.Text(title).Style(kit.HeadTitle)
	}, func() {
		if j.Paused {
			kit.Button("丢弃此批…", func() { p.askDrop(j) }, kit.ButtonOptions{Variant: kit.Danger, Icon: "Trash2"})
		}
		p.syncButton(j.Paused)
	}, func() {
		ui.Row().Style(kit.Line, s.Gap(10), s.Wrap(true)).Children(func() {
			if j.Paused {
				kit.Tag("已挂起", theme.Warning)
			} else {
				kit.Tag("排队中", theme.InkSoft)
			}
			kit.MetaItem("ScrollText", fmt.Sprintf("%d 条消息", j.Messages))
			kit.MetaItem("RotateCcw", fmt.Sprintf("失败 %d 次", j.Failures))
			if j.RetryAt > 0 {
				kit.MetaItem("Clock", "下次重试 "+time.Unix(j.RetryAt, 0).Format("01-02 15:04"))
			}
		})
	})
	ui.ScrollView().Style(kit.PaneBody).Children(func() {
		if len(j.Projects) > 0 {
			kit.SectionHead("涉及项目", nil, nil)
			ui.Text(strings.Join(j.Projects, "、")).Style(kit.Small)
		}
		if j.Preview != "" {
			kit.SectionHead("首条消息", nil, nil)
			ui.Text(j.Preview).Style(kit.Body, s.LineHeight(1.7)).Selectable()
		}
		if j.CursorID > 0 {
			ui.Text(fmt.Sprintf("来源 %s · 游标 %d", j.Source, j.CursorID)).Style(kit.Faint)
		} else {
			ui.Text("来源：" + j.Source).Style(kit.Faint)
		}
		if j.Paused {
			kit.Notice("TriangleAlert", theme.Warning, func() string { return "连续失败后已挂起，恢复后会再试一次" }, nil)
		}
	})
}

// dropState is the batch the drop confirmation is about.
type dropState struct {
	open *ui.Signal[bool]
	job  app.SyncJobInfo
}

func (p *page) askDrop(j app.SyncJobInfo) {
	p.drop.job = j
	p.drop.open.Set(true)
}

// dropDialog confirms dropping a paused batch.
func (p *page) dropDialog() {
	p.drop = &dropState{open: ui.NewSignal(false)}
	kit.Confirm(p.drop.open, kit.ConfirmOptions{
		Title:        "丢弃这批消息？",
		Text:         "丢弃后这些消息不再整理，也无法恢复。",
		ConfirmLabel: "丢弃此批",
		Destructive:  true,
		Body: func() {
			if preview := p.drop.job.Preview; preview != "" {
				ui.Column().Style(kit.Well).Children(func() {
					ui.Text(preview).Style(kit.Body, s.MaxLines(4))
				})
			}
		},
		OnConfirm: func() { p.doDrop(p.drop.job.ID) },
	})
}

func (p *page) doDrop(id int64) {
	c, m := p.c, p.m
	kit.Async(c, func() (app.SyncJobInfo, error) { return m.Svc.DropPausedSyncJob(id) }, func(_ app.SyncJobInfo, err error) {
		if err != nil {
			kit.Fail(c, "没有丢弃", err)
			return
		}
		m.Reload()
		kit.Done(c, "已丢弃")
	})
}

// logDetail shows a sync.log entry.
func (p *page) logDetail(e app.SyncLogEntry) {
	kit.PaneHead(func() {
		ui.Text(kindName(e.Kind)).Style(kit.HeadTitle, s.TextColor(levelTone(e.Level)))
	}, func() {
		kit.Button("复制详情", func() { p.c.WriteClipboard(logText(e)); kit.Note(p.c, "已复制") }, kit.ButtonOptions{Icon: "Copy"})
	}, func() {
		ui.Row().Style(kit.Line, s.Gap(10), s.Wrap(true)).Children(func() {
			kit.Tag(e.Level, levelTone(e.Level))
			if e.Project != "" {
				kit.MetaItem("Folder", e.Project)
			}
			kit.MetaItem("Clock", logWhen(e))
			if e.Messages > 0 {
				kit.MetaItem("ScrollText", fmt.Sprintf("%d 条消息", e.Messages))
			}
			if e.Mode != "" {
				kit.MetaItem("Activity", e.Mode)
			}
		})
	})
	ui.ScrollView().Style(kit.PaneBody).Children(func() {
		if e.Detail != "" {
			ui.Text(e.Detail).Style(kit.Mono, s.LineHeight(1.6)).Selectable()
		}
		if e.Source != "" {
			ui.Text(fmt.Sprintf("来源 %s · 游标 %d", e.Source, e.CursorID)).Style(kit.Faint)
		}
	})
}

// syncButton runs a sync (retry resumes paused batches).
func (p *page) syncButton(retry bool) {
	m := p.m
	label := "立即整理"
	if retry {
		label = "恢复挂起"
	}
	kit.Button(func() string {
		if m.SyncBusy.Get() != "" {
			return "整理中…"
		}
		return label
	}, func() { p.runSync(retry) }, kit.ButtonOptions{Variant: kit.Primary, Icon: "Play"}).Disabled(func() bool { return m.SyncBusy.Get() != "" })
}

func (p *page) runSync(retry bool) {
	c := p.c
	p.m.StartSync(c, retry, func(_ string, err error) {
		if err != nil {
			kit.Fail(c, "整理没有完成", fmt.Errorf("%s", model.HumanError(err)))
			return
		}
		kit.Done(c, "整理完成")
	})
}

func clip(text string, n int) string {
	text = strings.Join(strings.Fields(text), " ")
	r := []rune(text)
	if len(r) <= n {
		return text
	}
	return string(r[:n]) + "…"
}
