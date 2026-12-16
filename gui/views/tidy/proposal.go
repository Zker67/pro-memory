package tidy

import (
	"context"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/pkg/app"
)

// plan asks the model for a proposal over the current report, in the background and cancellable; the
// scope and report it was asked for are kept for reviewing and applying it.
func (p *page) plan() {
	c := ui.Current()
	sc := app.TidyScope{Key: p.scope.Peek(), IncludeGlobal: p.global.Peek()}
	report := p.report.Peek()
	p.planScope, p.planReport = sc, report
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	p.proposal.Set(nil)
	p.planErr.Set("")
	p.planning.Set(true)
	p.planOpen.Set(true)
	kit.Async(c, func() (app.TidyProposal, error) { return p.m.Svc.PlanTidy(ctx, sc, report) }, func(pr app.TidyProposal, err error) {
		cancel()
		p.planning.Set(false)
		if err != nil {
			if ctx.Err() == nil {
				p.planErr.Set(model.HumanError(err))
			}
			return
		}
		p.proposal.Set(&pr)
	})
}

func (p *page) planDialog() {
	m := p.m
	c := ui.Current()
	// notesDiff is the editable diff of the notes the proposal rewrites, made for diffFor.
	var notesDiff *editor.DiffState
	var diffFor *app.TidyProposal
	diff := func(pr *app.TidyProposal) *editor.DiffState {
		if pr != diffFor {
			diffFor, notesDiff = pr, nil
			if pr != nil && strings.TrimSpace(pr.ProjectNotesMD) != "" && p.planScope.Key != "" {
				old := m.Svc.TidyNotes(app.TidyScope{Key: p.planScope.Key})
				notesDiff = kit.NewDiff("notes.md", old, pr.ProjectNotesMD, true)
			}
		}
		return notesDiff
	}
	apply := func() {
		pr := p.proposal.Peek()
		if pr == nil {
			return
		}
		next := *pr
		if d := diff(pr); d != nil {
			next.ProjectNotesMD = d.New.String()
		}
		res, err := m.Svc.ApplyTidy(p.planScope, p.planReport, next)
		if err != nil {
			kit.Fail(c, "应用失败", err)
			return
		}
		p.planOpen.Set(false)
		p.proposal.Set(nil)
		m.Reload()
		detail := fmt.Sprintf("合并 %d 组（取代 %d 条），退役 %d 条", res.Merged, res.Superseded, res.Retired)
		if res.NotesUpdated {
			detail += "，笔记已更新并留了快照"
		}
		kit.Done(c, "已应用瘦身提案", detail)
	}
	kit.Dialog(p.planOpen, kit.DialogOptions{
		Title:       "瘦身提案",
		Description: "被合并或退役的记忆只会标记为「已取代」，不会物理删除。",
		Width:       980, Height: 660,
		Body: func() {
			ui.Show(p.planning, func() {
				ui.Column().Style(kit.Fill, s.Align(s.Center), s.Justify(s.Center), s.Gap(12)).Children(func() {
					kit.Spinner(22)
					ui.Text("正在请整理模型给出合并与退役建议…").Style(kit.Small)
				})
			}, func() {
				ui.Show(func() bool { return p.planErr.Get() != "" }, func() {
					kit.Empty("OctagonX", "没有拿到提案，什么也没写入", "")
					ui.Text(p.planErr).Style(kit.Small, s.TextAlign(s.Center))
				}, func() {
					ui.Dynamic(func() {
						pr := p.proposal.Get()
						p.proposalBody(pr, diff(pr))
					})
				})
			})
		},
		Footer: func() {
			kit.Button(func() string {
				if p.planning.Get() {
					return "取消生成"
				}
				return "关闭"
			}, func() {
				if p.cancel != nil {
					p.cancel()
				}
				p.planOpen.Set(false)
			})
			kit.Button("应用提案", apply, kit.ButtonOptions{Variant: kit.Primary}).Disabled(func() bool {
				pr := p.proposal.Get()
				return p.planning.Get() || pr == nil || (len(pr.Merges) == 0 && len(pr.Retire) == 0 && strings.TrimSpace(pr.ProjectNotesMD) == "")
			})
		},
	})
}

func (p *page) proposalBody(pr *app.TidyProposal, notesDiff *editor.DiffState) {
	if pr == nil {
		return
	}
	if len(pr.Merges) == 0 && len(pr.Retire) == 0 && strings.TrimSpace(pr.ProjectNotesMD) == "" {
		kit.Empty("CircleCheck", "模型认为暂时不需要整理", "")
		return
	}
	facts := map[string]app.FactRef{}
	r := p.planReport
	for _, cl := range r.NearDuplicates {
		for _, f := range cl.Facts {
			facts[f.ID] = f
		}
	}
	for _, f := range append(append([]app.FactRef{}, r.ExpiredPlanned...), r.LowAdoption...) {
		facts[f.ID] = f
	}
	ui.Row().Style(kit.Fill, s.Align(s.Stretch), s.Gap(16)).Children(func() {
		ui.ScrollView().Style(kit.Fill, s.Gap(14)).Children(func() {
			if len(pr.Merges) > 0 {
				kit.Section(fmt.Sprintf("合并 %d 组", len(pr.Merges)), func() {
					for _, mg := range pr.Merges {
						ui.Column().Style(kit.Card, s.Gap(6)).Children(func() {
							for _, id := range mg.IDs {
								ui.Text("− "+facts[id].Content).Style(kit.Small, s.Strikethrough(true), s.MaxLines(3))
							}
							ui.Text("＋ "+mg.Replacement).Style(kit.Body, s.FontWeight(s.Medium))
						})
					}
				})
			}
			if len(pr.Retire) > 0 {
				kit.Section(fmt.Sprintf("退役 %d 条", len(pr.Retire)), func() {
					for _, rt := range pr.Retire {
						ui.Column().Style(kit.Card, s.Gap(4)).Children(func() {
							ui.Text(facts[rt.ID].Content).Style(kit.Body, s.MaxLines(3))
							if rt.Reason != "" {
								ui.Text("理由：" + rt.Reason).Style(kit.Faint)
							}
						})
					}
				})
			}
		})
		if notesDiff != nil {
			ui.Column().Style(s.Width(s.Percent(55)), s.Gap(8)).Children(func() {
				ui.Row().Style(kit.Line).Children(func() {
					ui.Text("笔记改动").Style(kit.Heading, kit.Fill)
					ui.Text("右侧可以直接微调").Style(kit.Faint)
				})
				kit.DiffView(notesDiff)
			})
		}
	})
}
