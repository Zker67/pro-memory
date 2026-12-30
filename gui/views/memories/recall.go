package memories

import (
	"context"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

// RecallDialog is the recall preview: type what a session would ask, choose its project, and see
// which memories the hook would inject, with the decision's trace.
func RecallDialog(m *model.Model) {
	c := ui.Current()
	query := ui.NewSignal("")
	owner := ui.NewSignal("全局")
	wide := ui.NewSignal(false)
	busy := ui.NewSignal(false)
	res := ui.NewSignalFunc[*app.RecallResult](nil, nil)
	errText := ui.NewSignal("")
	keys := map[string]string{}
	run := func() {
		q := strings.TrimSpace(query.Peek())
		if q == "" || busy.Peek() {
			return
		}
		key := keys[owner.Peek()]
		if key == "" {
			key = app.GlobalKey
		}
		busy.Set(true)
		errText.Set("")
		svc := m.Svc
		cross := wide.Peek()
		kit.Async(c, func() (app.RecallResult, error) {
			return svc.Recall(context.Background(), app.RecallOptions{Key: key, Query: q, CrossProject: cross, Limit: 20})
		}, func(r app.RecallResult, err error) {
			busy.Set(false)
			if err != nil {
				errText.Set(model.HumanError(err))
				res.Set(nil)
				return
			}
			res.Set(&r)
		})
	}
	kit.Dialog(m.RecallOpen, kit.DialogOptions{
		Title: "召回预演", Width: 860, Height: 620, Dismissable: true,
		Body: func() {
			ui.Row().Style(kit.Line, s.Gap(8), s.NoShrink(true)).Children(func() {
				in := kit.SearchField(query).Placeholder("一句会话里可能出现的提问").OnSubmit(run)
				in.Label("提问")
				in.Style(kit.Fill)
				in.AutoFocus()
				ui.Dynamic(func() {
					names := []string{"全局"}
					keys["全局"] = app.GlobalKey
					for _, p := range m.Projects.Get() {
						if p.Status == app.ProjectActive {
							names = append(names, p.Name)
							keys[p.Name] = p.Key
						}
					}
					ui.Select(owner, names).Label("项目").Style(s.Width(200))
				})
				ui.Switch(wide, "含其他项目").Tooltip("同一场域内的其他项目也参与")
				kit.Button(func() string {
					if busy.Get() {
						return "召回中…"
					}
					return "预演"
				}, run, kit.ButtonOptions{Variant: kit.Primary, Icon: "Play"}).Disabled(busy.Get)
			})
			ui.Show(func() bool { return errText.Get() != "" }, func() {
				kit.Notice("OctagonX", theme.Danger, errText.Get, nil)
			})
			ui.Dynamic(func() {
				r := res.Get()
				if r == nil {
					return
				}
				explainPanel(r)
				ui.Text(fmt.Sprintf("会注入 %d 条", len(r.Facts))).Style(kit.Label)
				ui.ScrollView().Style(kit.Fill, s.Gap(4)).Children(func() {
					for _, f := range r.Facts {
						ui.ButtonBase().Label(f.Content).FocusRing(false).Style(kit.Line, s.Gap(8), s.Padding(6, 8), s.Width(s.Fill), s.Cursor(s.CursorPointer),
							s.BorderWidth(1), s.BorderColor(theme.LineMuted), s.Hover(s.Background(theme.Rail))).
							OnClick(func() {
								m.RecallOpen.Set(false)
								m.Navigate(model.Target{Page: model.PageMemories, Item: f.ID})
							}).Children(func() {
							kit.Tag(CategoryName(f.Category), categoryTone(f.Category))
							ui.Text(f.Content).Style(kit.Small, s.TextColor(theme.Ink), kit.Fill, s.MaxLines(2))
							if f.Score > 0 {
								ui.Text(fmt.Sprintf("%.2f", f.Score)).Style(kit.Meta)
							}
						})
					}
				})
			})
		},
	})
}

func modeName(mode string) string {
	switch {
	case strings.Contains(mode, "fallback"):
		return "本地（回退）"
	case mode == "decision":
		return "Jev 决策"
	}
	return "本地"
}

func explainPanel(res *app.RecallResult) {
	if res == nil {
		return
	}
	ui.ScrollView().Style(kit.Well, s.MaxHeight(200), s.NoShrink(true), s.Gap(4)).Children(func() {
		head := "方式：" + modeName(res.ModeUsed)
		if tr := res.Trace; tr != nil {
			head += fmt.Sprintf("　策略：%s　候选池 %d　用时 %d ms", tr.Strategy, tr.PoolSize, tr.ElapsedMS)
		}
		if res.RouteSource != "" && res.RouteSource != "none" {
			var names []string
			for _, p := range res.RoutedProjects {
				names = append(names, p.Name)
			}
			head += "　路由（" + res.RouteSource + "）：" + strings.Join(names, "、")
		}
		if res.FallbackErr != "" {
			head += "　决策模型不可用：" + res.FallbackErr
		}
		ui.Text(head).Style(kit.Small)
		if res.Trace == nil {
			return
		}
		for _, cd := range res.Trace.Candidates {
			score := ""
			if cd.FitNoul > 0 {
				score += fmt.Sprintf("fit %.2f ", cd.FitNoul)
			}
			if cd.ChoiceProb > 0 {
				score += fmt.Sprintf("choice %.2f", cd.ChoiceProb)
			}
			mark := "　"
			if cd.Selected {
				mark = "✓"
			}
			ui.Text(fmt.Sprintf("%s %-18s %s", mark, strings.TrimSpace(score), cd.Preview)).Style(kit.Mono, s.FontSize(theme.TextXS), s.TextColor(theme.InkSoft), kit.OneLine)
		}
	})
}
