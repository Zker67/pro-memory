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
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

// slimState is the slimming proposal: asked of the model in the background and cancellable, reviewed
// in the detail (the notes it rewrites in an editable diff), then applied.
type slimState struct {
	p        *page
	scope    *ui.Signal[string] // the scope the proposal was asked for ("" none yet)
	planning *ui.Signal[bool]
	err      *ui.Signal[string]
	proposal *ui.Signal[*app.TidyProposal]
	cancel   context.CancelFunc
	// sc and report are what the proposal was asked for: applying reads them, not the live report.
	sc     app.TidyScope
	report app.TidyReport
	diff   *editor.DiffState
}

const allScopes = "\x00all"

func newSlim(p *page) *slimState {
	return &slimState{p: p, scope: ui.NewSignal(""), planning: ui.NewSignal(false), err: ui.NewSignal(""),
		proposal: ui.NewSignalFunc[*app.TidyProposal](nil, nil)}
}

// plan asks the model for a proposal over a scope ("" every project).
func (sl *slimState) plan(scope string) {
	m := sl.p.m
	c := sl.p.c
	if sl.cancel != nil {
		sl.cancel()
	}
	sc := app.TidyScope{Key: scope, IncludeGlobal: true}
	key := scope
	if key == "" {
		key = allScopes
	}
	sl.scope.Set(key)
	sl.proposal.Set(nil)
	sl.err.Set("")
	sl.planning.Set(true)
	sl.diff = nil
	ctx, cancel := context.WithCancel(context.Background())
	sl.cancel = cancel
	svc := m.Svc
	type result struct {
		report app.TidyReport
		pr     app.TidyProposal
	}
	kit.Async(c, func() (result, error) {
		r, err := svc.Inspect(sc)
		if err != nil {
			return result{}, err
		}
		pr, err := svc.PlanTidy(ctx, sc, r)
		return result{r, pr}, err
	}, func(res result, err error) {
		cancel()
		if sl.scope.Peek() != key {
			return
		}
		sl.planning.Set(false)
		if err != nil {
			if ctx.Err() == nil {
				sl.err.Set(model.HumanError(err))
			}
			return
		}
		sl.sc, sl.report = sc, res.report
		if strings.TrimSpace(res.pr.ProjectNotesMD) != "" && scope != "" {
			sl.diff = kit.NewDiff("notes.md", svc.TidyNotes(app.TidyScope{Key: scope}), res.pr.ProjectNotesMD, true)
		}
		sl.proposal.Set(&res.pr)
	})
}

func (sl *slimState) stop() {
	if sl.cancel != nil {
		sl.cancel()
	}
	sl.planning.Set(false)
	sl.scope.Set("")
}

func emptyProposal(pr *app.TidyProposal) bool {
	return pr == nil || (len(pr.Merges) == 0 && len(pr.Retire) == 0 && strings.TrimSpace(pr.ProjectNotesMD) == "")
}

func (sl *slimState) apply() {
	p := sl.p
	c := p.c
	pr := sl.proposal.Peek()
	if emptyProposal(pr) {
		return
	}
	next := *pr
	if sl.diff != nil {
		next.ProjectNotesMD = sl.diff.New.String()
	}
	res, err := p.m.Svc.ApplyTidy(sl.sc, sl.report, next)
	if err != nil {
		kit.Fail(c, "应用失败", err)
		return
	}
	sl.proposal.Set(nil)
	sl.scope.Set("")
	p.m.Reload()
	p.m.RefreshPending()
	detail := fmt.Sprintf("合并 %d 组（取代 %d 条），退役 %d 条", res.Merged, res.Superseded, res.Retired)
	if res.NotesUpdated {
		detail += "，笔记已更新并留了快照"
	}
	kit.Done(c, "已应用瘦身提案", detail)
}

// slimDetail is the detail of a slimming scope: ask, wait, review, apply.
func (p *page) slimDetail(scope string) {
	sl := p.slim
	key := scope
	if key == "" {
		key = allScopes
	}
	mine := func() bool { return sl.scope.Get() == key }
	title := "全部项目"
	if scope != "" {
		title = p.m.ScopeName(scope)
	}
	kit.PaneHead(func() {
		ui.Text("瘦身提案 · " + title).Style(kit.HeadTitle)
	}, func() {
		ui.Show(func() bool { return mine() && sl.planning.Get() }, func() {
			kit.Button("取消生成", sl.stop, kit.ButtonOptions{Variant: kit.Ghost})
		}, func() {
			kit.Button(func() string {
				if mine() && sl.proposal.Get() != nil {
					return "重新生成"
				}
				return "生成提案"
			}, func() { sl.plan(scope) }, kit.ButtonOptions{Variant: kit.Primary, Icon: "WandSparkles"}).
				Disabled(func() bool { return p.m.SyncStatus.Get().LLMError != "" })
		})
		p.fullscreenButton()
	}, func() {
		ui.Row().Style(kit.Line, s.Gap(10)).Children(func() {
			kit.InlineChip("ShieldCheck", "合并与退役只标为已取代", true)
		})
	})
	ui.Dynamic(func() {
		switch {
		case !mine():
			ui.Column().Style(kit.Fill, s.Align(s.Center), s.Justify(s.Center), s.Gap(12)).Children(func() {
				kit.Icon("WandSparkles", 26).Style(kit.Soft)
				ui.Show(func() bool { return p.m.SyncStatus.Get().LLMError != "" }, func() {
					ui.Text("整理模型还没准备好").Style(kit.Small)
					kit.Button("打开设置", func() { p.m.SettingsOpen.Set(true) }, kit.ButtonOptions{Small: true})
				}, func() {
					ui.Text("请整理模型给出合并与退役建议").Style(kit.Small)
				})
			})
		case sl.planning.Get():
			ui.Column().Style(kit.Fill, s.Align(s.Center), s.Justify(s.Center), s.Gap(12)).Children(func() {
				kit.Spinner(22)
				ui.Text("正在生成提案…").Style(kit.Small)
			})
		case sl.err.Get() != "":
			ui.Column().Style(kit.Fill, s.Align(s.Center), s.Justify(s.Center), s.Gap(10), s.Padding(24)).Children(func() {
				kit.Icon("OctagonX", 26).Style(s.TextColor(theme.Danger))
				ui.Text("没有拿到提案，什么也没写入").Style(kit.Heading)
				ui.Text(sl.err).Style(kit.Small, s.TextAlign(s.Center)).Selectable()
			})
		default:
			pr := sl.proposal.Get()
			if emptyProposal(pr) {
				kit.EmptyState("CircleCheck", "模型认为暂时不需要整理", nil)
				return
			}
			p.proposalBody(pr)
			kit.DecisionBar(func() {
				kit.Button("应用提案", sl.apply, kit.ButtonOptions{Variant: kit.Primary, Icon: "Check"})
				kit.Button("放弃", func() { sl.proposal.Set(nil); sl.scope.Set("") }, kit.ButtonOptions{Variant: kit.Ghost})
			}, func() string {
				return fmt.Sprintf("合并 %d · 退役 %d", len(pr.Merges), len(pr.Retire))
			})
		}
	})
}

func (p *page) proposalBody(pr *app.TidyProposal) {
	sl := p.slim
	facts := map[string]app.FactRef{}
	r := sl.report
	for _, cl := range r.NearDuplicates {
		for _, f := range cl.Facts {
			facts[f.ID] = f
		}
	}
	for _, f := range append(append(append([]app.FactRef{}, r.ExpiredPlanned...), r.LowAdoption...), formatFacts(r)...) {
		facts[f.ID] = f
	}
	card := func(fn func()) {
		ui.Column().Style(s.Gap(6), s.Padding(10, 14), s.BorderWidth(1), s.BorderColor(theme.Line), s.Radius(theme.RadiusLG), s.Background(theme.Sheet)).Children(fn)
	}
	content := func(id string) string {
		if f, ok := facts[id]; ok {
			return f.Content
		}
		return id
	}
	ui.ScrollView().Style(kit.PaneBody, s.Gap(14)).Children(func() {
		if len(pr.Merges) > 0 {
			kit.SectionHead("合并", func() string { return fmt.Sprint(len(pr.Merges)) }, nil)
			for _, mg := range pr.Merges {
				card(func() {
					for _, id := range mg.IDs {
						ui.Text("− "+content(id)).Style(kit.Small, s.Strikethrough(true), s.MaxLines(3))
					}
					ui.Text("＋ "+mg.Replacement).Style(kit.Body, s.FontWeight(s.Medium)).Selectable()
				})
			}
		}
		if len(pr.Retire) > 0 {
			kit.SectionHead("退役", func() string { return fmt.Sprint(len(pr.Retire)) }, nil)
			for _, rt := range pr.Retire {
				card(func() {
					ui.Text(content(rt.ID)).Style(kit.Body, s.MaxLines(3))
					if rt.Reason != "" {
						ui.Text("理由：" + rt.Reason).Style(kit.Faint)
					}
				})
			}
		}
		if sl.diff != nil {
			kit.SectionHead("笔记改动", func() string { return kit.DiffStats(sl.diff) }, nil)
			ui.Column().Style(s.Height(420), s.NoShrink(true)).Children(func() { kit.DiffView(sl.diff) })
		}
	})
}

func formatFacts(r app.TidyReport) []app.FactRef {
	out := make([]app.FactRef, 0, len(r.FormatIssues))
	for _, fi := range r.FormatIssues {
		out = append(out, fi.Fact)
	}
	return out
}
