package settings

import (
	"encoding/json"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

// HostNames are the agent hosts as shown.
var HostNames = map[string]string{
	"claude": "Claude Code", "codex": "Codex", "antigravity": "Antigravity", "gemini": "Gemini CLI", "cursor": "Cursor", "factory": "Factory Droid",
}

type hostState int

const (
	hostMissing hostState = iota
	hostNotInstalled
	hostPartial
	hostInstalled
	hostNeedsReview
	hostBroken
)

func stateOf(h app.HostStatus) hostState {
	switch {
	case h.Host == "codex" && h.Installed && h.Detail != "":
		return hostNeedsReview
	case h.Installed:
		return hostInstalled
	case strings.HasPrefix(h.Detail, "invalid JSON"):
		return hostBroken
	case strings.HasPrefix(h.Detail, "partial install"):
		return hostPartial
	case h.Exists:
		return hostNotInstalled
	}
	return hostMissing
}

// pending is the preview waiting for the user's confirmation.
type pending struct {
	host    string
	install bool
	pv      app.HookPreview
	diff    *editor.DiffState
}

func hooks(m *model.Model) {
	c := ui.Current()
	statuses := ui.NewSignalFunc(m.Svc.HookStatus(), nil)
	cli := ui.NewSignal("")
	cliErr := ui.NewSignal("")
	refresh := func() {
		statuses.Set(m.Svc.HookStatus())
		if p, err := m.Svc.CLIPath(); err != nil {
			cliErr.Set(model.HumanError(err))
		} else {
			cli.Set(p)
		}
	}
	ui.Watch(m.Revision.Get, func(_, _ int) { refresh() })
	open := ui.NewSignal(false)
	var cur *pending

	preview := func(host string, install bool) {
		pv, err := m.Svc.PreviewHook(host, install)
		if err != nil {
			kit.Fail(c, "无法预览 "+HostNames[host], err)
			return
		}
		if !pv.Changed {
			kit.Note(c, HostNames[host]+" 的配置已是目标状态", "不需要改动")
			return
		}
		cur = &pending{host: host, install: install, pv: pv, diff: kit.NewDiff("settings.json", pv.Before, pv.After, false)}
		open.Set(true)
	}

	scroll(func() {
		card("宿主 Hook", func() {
			ui.Row().Style(kit.Line, kit.Well, s.Margin(4, 0, 8, 0)).Children(func() {
				kit.Icon("Command", 14).Style(kit.Soft)
				ui.Text(func() string {
					if e := cliErr.Get(); e != "" {
						return e
					}
					return "Hook 将调用：" + cli.Get()
				}).Style(kit.Small, kit.Fill, kit.OneLine)
			})
			ui.For(func() []app.HostStatus { return statuses.Get() }, func(h app.HostStatus) string { return h.Host + h.Detail + boolStr(h.Installed) + boolStr(h.Exists) }, func(h app.HostStatus) {
				hostRow(h, cliErr, preview)
			})
		})
	})

	kit.Dialog(open, kit.DialogOptions{
		Title:       "确认修改宿主配置",
		Description: "左边是现在的配置文件，右边是写入后的样子；写入前会把原文件另存为 .bak。",
		Width:       1000, Height: 640,
		Body: func() {
			if cur == nil {
				return
			}
			p := cur
			ui.Row().Style(kit.Line, s.NoShrink(true)).Children(func() {
				ui.Text(HostNames[p.host]).Style(kit.Heading)
				ui.Text(p.pv.Path).Style(kit.Meta, kit.OneLine, kit.Fill)
				ui.Text(func() string { return kit.DiffStats(p.diff) }).Style(kit.Meta)
			})
			kit.DiffView(p.diff)
		},
		Footer: func() {
			kit.Button("取消", func() { open.Set(false) })
			kit.Button(func() string {
				if cur != nil && !cur.install {
					return "确认移除 Hook"
				}
				return "确认写入配置"
			}, func() {
				p := cur
				open.Set(false)
				if p == nil {
					return
				}
				if err := m.Svc.ApplyHook(p.host, p.install); err != nil {
					kit.Fail(c, "写入失败", err)
					return
				}
				refresh()
				if p.install && p.host == "codex" {
					kit.Note(c, "Codex Hook 配置已写入", "在 Codex 的 /hooks 中审核变更，确认信任后新建会话")
				} else if p.install {
					kit.Done(c, HostNames[p.host]+" 已接入", "重启该 Agent 后生效")
				} else {
					kit.Done(c, "已从 "+HostNames[p.host]+" 移除 Hook")
				}
			}, kit.ButtonOptions{Variant: kit.Primary})
		},
	})
}

func boolStr(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func hostRow(h app.HostStatus, cliErr *ui.Signal[string], preview func(string, bool)) {
	st := stateOf(h)
	ui.Row().Style(rowStyle).Children(func() {
		ui.Column().Style(labelCol).Children(func() {
			ui.Row().Style(kit.Line, s.Gap(8)).Children(func() {
				ui.Text(HostNames[h.Host]).Style(s.FontSize(14), s.FontWeight(s.Medium))
				switch st {
				case hostInstalled:
					kit.Chip("已安装", theme.Success)
				case hostNeedsReview:
					kit.Chip("需检查信任设置", theme.Warning)
				case hostPartial:
					kit.Chip("配置需更新", theme.Warning)
				case hostBroken:
					kit.Chip("配置无法解析", theme.Danger)
				case hostNotInstalled:
					kit.Chip("未安装", theme.InkSoft)
				default:
					kit.Chip("未检测到配置", theme.InkFaint)
				}
			})
			ui.Text(h.ConfigPath).Style(kit.Meta, kit.OneLine)
			if st == hostBroken || st == hostPartial || st == hostNeedsReview {
				ui.Text(h.Detail).Style(kit.Small, s.TextColor(theme.Warning), s.MaxLines(2))
			}
		})
		if h.Installed {
			kit.Button("预览卸载", func() { preview(h.Host, false) }, kit.ButtonOptions{Small: true, Variant: kit.Ghost})
		}
		label := "预览安装"
		if h.Installed || st == hostPartial {
			label = "预览更新"
		}
		kit.Button(label, func() { preview(h.Host, true) }, kit.ButtonOptions{Small: true}).
			Disabled(func() bool { return st == hostBroken || cliErr.Get() != "" })
	})
}

func doctor(m *model.Model) {
	c := ui.Current()
	report := ui.NewSignalFunc[*app.DoctorReport](nil, nil)
	busy := ui.NewSignal(false)
	run := func() {
		busy.Set(true)
		kit.Async(c, func() (app.DoctorReport, error) { return m.Svc.Doctor(), nil }, func(r app.DoctorReport, _ error) {
			busy.Set(false)
			report.Set(&r)
		})
	}
	ui.Watch(func() bool { return true }, func(_, _ bool) { run() })
	scroll(func() {
		ui.Row().Style(kit.Line, s.Justify(s.End)).Children(func() {
			kit.Button("复制诊断信息", func() {
				if r := report.Peek(); r != nil {
					raw, _ := json.MarshalIndent(r, "", "  ")
					c.WriteClipboard(string(raw))
					kit.Note(c, "已复制脱敏诊断信息")
				}
			}, kit.ButtonOptions{Icon: "Copy"}).Disabled(func() bool { return report.Get() == nil })
			kit.Button(func() string {
				if busy.Get() {
					return "诊断中…"
				}
				return "重新诊断"
			}, run, kit.ButtonOptions{Icon: "RefreshCw"}).Disabled(busy)
		})
		ui.Dynamic(func() {
			r := report.Get()
			if r == nil {
				kit.Loading().Style(s.Height(200))
				return
			}
			ui.Column().Style(kit.Card, s.Gap(0), s.Padding(4, 16)).Children(func() {
				for _, ck := range r.Checks {
					ui.Row().Style(rowStyle, s.Align(s.Start)).Children(func() {
						icon, tone := "CircleCheck", theme.Success
						switch ck.Status {
						case "warn":
							icon, tone = "TriangleAlert", theme.Warning
						case "fail":
							icon, tone = "OctagonX", theme.Danger
						}
						kit.Icon(icon, 16).Style(s.TextColor(tone), s.Margin(2, 0, 0, 0))
						ui.Column().Style(kit.Fill, s.Gap(2)).Children(func() {
							ui.Text(checkName(ck.Name)).Style(s.FontWeight(s.Medium))
							ui.Text(ck.Detail).Style(kit.Small, s.MaxLines(4))
						})
					})
				}
			})
			ui.Text("数据目录：" + r.HomeDir).Style(kit.Meta)
		})
	})
}

var checkNames = map[string]string{
	"config": "配置文件", "sqlite_store": "本地数据库", "memory_hygiene": "记忆体检", "collector_wake": "Wake 采集",
	"llm_consolidator": "整理模型", "recall_engine": "召回", "sync_pipeline": "后台整理", "host_coverage": "Hook 会话覆盖率",
}

func checkName(n string) string {
	if v, ok := checkNames[n]; ok {
		return v
	}
	return n
}
