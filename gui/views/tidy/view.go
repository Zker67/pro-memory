// Package tidy is the hygiene page: the zero-LLM health sweep of the memory (near duplicates,
// expired plans, injected-but-unused facts, oversized facts, stale projects) with in-place fixes,
// the model's slimming proposal reviewed in a diff before it is applied, and the background
// consolidation pipeline: its queues, its runs and its log.
package tidy

import (
	"context"
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

type scopeKey struct {
	Key    string
	Global bool
	Rev    int
}

// page is the hygiene page's state.
type page struct {
	m       *model.Model
	scope   *ui.Signal[string] // "" for every project
	global  *ui.Signal[bool]
	report  *ui.Signal[app.TidyReport]
	loading *ui.Signal[bool]
	err     *ui.Signal[string]

	planOpen *ui.Signal[bool]
	planning *ui.Signal[bool]
	planErr  *ui.Signal[string]
	proposal *ui.Signal[*app.TidyProposal]
	cancel   context.CancelFunc
	// planScope and planReport are what the proposal was asked for: reviewing and applying it read
	// them, not the live scope and report a background refresh may replace meanwhile.
	planScope  app.TidyScope
	planReport app.TidyReport

	pruneOpen *ui.Signal[bool]
}

// View is the hygiene page.
func View(m *model.Model) {
	p := &page{
		m:         m,
		scope:     ui.NewSignal(""),
		global:    ui.NewSignal(true),
		report:    ui.NewSignalFunc(app.TidyReport{}, nil),
		loading:   ui.NewSignal(true),
		err:       ui.NewSignal(""),
		planOpen:  ui.NewSignal(false),
		planning:  ui.NewSignal(false),
		planErr:   ui.NewSignal(""),
		proposal:  ui.NewSignalFunc[*app.TidyProposal](nil, nil),
		pruneOpen: ui.NewSignal(false),
	}
	c := ui.Current()
	seq := 0
	ui.Watch(func() scopeKey { return scopeKey{p.scope.Get(), p.global.Get(), m.Revision.Get()} }, func(k, _ scopeKey) {
		seq++
		mine := seq
		kit.Async(c, func() (app.TidyReport, error) {
			return m.Svc.Inspect(app.TidyScope{Key: k.Key, IncludeGlobal: k.Global})
		}, func(r app.TidyReport, err error) {
			if mine != seq {
				return
			}
			p.loading.Set(false)
			if err != nil {
				p.err.Set(err.Error())
				return
			}
			p.err.Set("")
			p.report.Set(r)
		})
	})

	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(kit.Fill).Children(func() { p.hygiene() })
		ui.Box().Style(s.Width(1), s.Background(theme.Line), s.NoShrink(true))
		ui.Column().Style(s.Width(func() s.Length {
			return s.Px(min(380, max(300, c.Size().Get().Width*0.3)))
		}), s.NoShrink(true)).Children(func() { syncPanel(m) })
	})
	p.planDialog()
	PruneDialog(m, p.pruneOpen)
}

func (p *page) hygiene() {
	m := p.m
	c := ui.Current()
	llmReady := func() bool { return m.SyncStatus.Get().LLMError == "" }
	ui.Row().Style(kit.Line, s.Padding(16, 20, 10, 20), s.NoShrink(true), s.Wrap(true), s.GapY(8)).Children(func() {
		ui.Column().Style(kit.Fill, s.Gap(3), s.MinWidth(300)).Children(func() {
			ui.Text("体检与整理").Style(kit.PageHead)
			ui.Text(func() string {
				r := p.report.Get()
				if p.loading.Get() {
					return "正在体检…"
				}
				return fmt.Sprintf("扫描 %d 条活跃记忆，发现 %d 处可整理", r.ActiveFacts, r.IssueCount())
			}).Style(kit.Small, kit.OneLine)
		})
		keys := ui.NewMemoFunc(func() []string {
			out := []string{""}
			for _, pr := range m.Projects.Get() {
				if pr.Status == app.ProjectActive && pr.ActiveFacts > 0 {
					out = append(out, pr.Key)
				}
			}
			return out
		}, nil)
		ui.SelectNamed(p.scope, keys, func(k string) string {
			if k == "" {
				return "全部项目"
			}
			return m.ScopeName(k)
		}).Label("体检范围").Style(s.Width(180))
		ui.Switch(p.global, "含全局档案")
		kit.Button("生成瘦身提案", p.plan, kit.ButtonOptions{Variant: kit.Primary, Icon: "WandSparkles"}).
			Disabled(func() bool { return !llmReady() || !hasCandidates(p.report.Get()) }).
			Tooltip(func() string {
				switch {
				case !llmReady():
					return "先在「设置 › 模型与召回」配置整理模型"
				case !hasCandidates(p.report.Get()):
					return "没有需要模型判断的条目"
				}
				return "请整理模型给出合并与退役建议，确认后才写入"
			})
	})
	ui.ScrollView().Style(kit.Fill, s.Padding(4, 20, 20, 20), s.Gap(14)).Children(func() {
		ui.Show(func() bool { return p.err.Get() != "" }, func() {
			kit.Empty("OctagonX", "体检失败", "")
			ui.Text(p.err).Style(kit.Small, s.TextAlign(s.Center))
		})
		ui.Show(func() bool { return p.loading.Get() && p.err.Get() == "" }, func() { kit.Loading().Style(s.Height(240)) })
		ui.Show(func() bool { return !p.loading.Get() && p.err.Get() == "" && p.report.Get().IssueCount() == 0 }, func() {
			kit.Empty("CircleCheck", "一切整洁", "没有近重复、过期计划、长期未采纳或超长的记忆。").Style(s.Height(280))
		})
		ui.Dynamic(func() {
			r := p.report.Get()
			if len(r.NearDuplicates) > 0 {
				group("近重复", fmt.Sprintf("%d 组", len(r.NearDuplicates)), "内容几乎相同的记忆，交给瘦身提案合并，或手动遗忘多余的一条。", func() {
					for i, cl := range r.NearDuplicates {
						if i > 0 {
							ui.Box().Style(kit.Divider)
						}
						for _, f := range cl.Facts {
							p.factLine(c, f, false)
						}
					}
				})
			}
			if len(r.ExpiredPlanned) > 0 {
				group("过期计划", fmt.Sprintf("%d 条", len(r.ExpiredPlanned)), "超过有效期的计划：还要做就复核续期，已完成或放弃就遗忘。", func() {
					for _, f := range r.ExpiredPlanned {
						p.factLine(c, f, true)
					}
				})
			}
			if len(r.LowAdoption) > 0 {
				group("高注入未采纳", fmt.Sprintf("%d 条", len(r.LowAdoption)), fmt.Sprintf("被注入至少 %d 次却从未被用上的记忆，多半是噪音。", 5), func() {
					for _, f := range r.LowAdoption {
						p.factLine(c, f, false)
					}
				})
			}
			if len(r.FormatIssues) > 0 {
				group("超长条目", fmt.Sprintf("%d 条", len(r.FormatIssues)), "原子记忆应当一句话说清，过长的条目会挤占开场预算。", func() {
					for _, fi := range r.FormatIssues {
						p.factLine(c, fi.Fact, false)
					}
				})
			}
			if len(r.RegistryIssues) > 0 {
				group("失效项目", fmt.Sprintf("%d 个", len(r.RegistryIssues)), "临时目录或已删除目录留下的登记。", func() {
					for _, a := range r.RegistryIssues {
						ui.Row().Style(kit.Line, s.Padding(6, 0)).Children(func() {
							kit.Icon("FolderOpen", 15).Style(kit.Soft)
							ui.Column().Style(kit.Fill, s.Gap(2)).Children(func() {
								ui.Text(a.Name).Style(s.FontWeight(s.Medium), kit.OneLine)
								ui.Text(a.Root).Style(kit.Meta, kit.OneLine)
							})
							kit.Chip(pruneReason(a.Reason), theme.Warning)
						})
					}
					ui.Row().Style(kit.Line, s.Justify(s.End)).Children(func() {
						kit.Button("清理失效项目", func() { p.pruneOpen.Set(true) }, kit.ButtonOptions{Small: true})
					})
				})
			}
		})
	})
}

func hasCandidates(r app.TidyReport) bool {
	return len(r.NearDuplicates) > 0 || len(r.ExpiredPlanned) > 0 || len(r.LowAdoption) > 0
}

func pruneReason(r string) string {
	if r == "ephemeral" {
		return "临时目录"
	}
	return "目录已不存在"
}

func group(title, count, detail string, body func()) {
	ui.Column().Style(kit.Card).Children(func() {
		ui.Row().Style(kit.Line).Children(func() {
			ui.Text(title).Style(kit.Heading).Tooltip(detail)
			kit.Chip(count, theme.InkSoft)
		})
		ui.Column().Style(s.Gap(2)).Children(body)
	})
}

// factLine is one finding with its fixes in place.
func (p *page) factLine(c *ui.Context, f app.FactRef, verifiable bool) {
	m := p.m
	ui.Row().Group().Style(kit.Line, s.Align(s.Start), s.Padding(6, 0)).Children(func() {
		ui.Column().Style(kit.Fill, s.Gap(3)).Children(func() {
			ui.Text(f.Content).Style(kit.Body, s.MaxLines(4))
			meta := m.ScopeName(f.ProjectKey)
			if f.Scope == "global" {
				meta = "全局档案"
			}
			if f.ExpiresAt > 0 {
				meta += "　到期 " + time.Unix(f.ExpiresAt, 0).Format("2006-01-02")
			}
			if f.Recalled > 0 {
				meta += fmt.Sprintf("　注入 %d 次 · 采纳 %d 次", f.Recalled, f.Used)
			}
			ui.Text(meta).Style(kit.Faint)
		})
		if verifiable {
			kit.Button("复核续期", func() {
				if _, err := m.Svc.VerifyFact(f.ID); err != nil {
					kit.Fail(c, "复核失败", err)
					return
				}
				m.Reload()
				kit.Done(c, "已复核", "有效期已重新计算")
			}, kit.ButtonOptions{Small: true})
		}
		kit.Button("遗忘", func() {
			if _, err := m.Svc.ForgetFact(f.ID); err != nil {
				kit.Fail(c, "遗忘失败", err)
				return
			}
			m.Reload()
			kit.Done(c, "已遗忘", "已进入防复活墓碑")
		}, kit.ButtonOptions{Small: true, Variant: kit.Ghost})
	})
}

// PruneDialog lists, then cleans up, scratch projects and projects whose directory is gone.
func PruneDialog(m *model.Model, open *ui.Signal[bool]) {
	c := ui.Current()
	kit.Dialog(open, kit.DialogOptions{
		Title:       "清理失效项目",
		Description: "临时目录的登记会被删除；目录已不存在但还有记忆的项目只会归档，不删记忆。",
		Width:       560,
		Body: func() {
			actions, err := m.Svc.PruneProjects(true)
			if err != nil {
				ui.Text(err.Error()).Style(kit.Small, s.TextColor(theme.Danger))
				return
			}
			if len(actions) == 0 {
				ui.Text("没有需要清理的项目。").Style(kit.Small)
				return
			}
			for _, a := range actions {
				ui.Row().Style(kit.Line, s.Padding(4, 0)).Children(func() {
					ui.Column().Style(kit.Fill, s.Gap(2)).Children(func() {
						ui.Text(a.Name).Style(s.FontWeight(s.Medium), kit.OneLine)
						ui.Text(a.Root).Style(kit.Meta, kit.OneLine)
					})
					if a.Action == "archive" {
						kit.Chip(fmt.Sprintf("归档（%d 条记忆）", a.ActiveFacts), theme.Warning)
					} else {
						kit.Chip("删除登记", theme.Danger)
					}
				})
			}
		},
		Footer: func() {
			kit.Button("取消", func() { open.Set(false) })
			kit.Button("清理这些项目", func() {
				actions, err := m.Svc.PruneProjects(false)
				open.Set(false)
				if err != nil {
					kit.Fail(c, "清理失败", err)
					return
				}
				m.Reload()
				kit.Done(c, fmt.Sprintf("已清理 %d 个项目", len(actions)))
			}, kit.ButtonOptions{Variant: kit.Danger})
		},
	})
}
