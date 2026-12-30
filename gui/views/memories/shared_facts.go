package memories

import (
	"context"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/pkg/app"
)

func (w *sharedScope) facts() {
	offset, query := ui.NewSignal(0), ui.NewSignal("")
	filter := ui.NewSignal("全部范围")
	ui.Row().Style(kit.Line, s.Padding(10, 18)).Children(func() {
		kit.Button("开场档案", func() { w.factsOpen.Set(false) }, kit.ButtonOptions{Icon: "Undo2", Variant: kit.Ghost})
		if w.key != "" {
			ui.Select(filter, []string{"全部范围", "仅项目", "仅全局"}).Label("记忆范围").Style(s.Width(130))
			ui.Watch(filter.Get, func(_, _ string) { offset.Set(0) })
		}
		sharedSearch("查找生效记忆", "", func(q string) { offset.Set(0); query.Set(q) })
	})
	sharedLoad(func() app.SharedSearchInput {
		scope := ""
		if w.key == "" || filter.Get() == "仅全局" {
			scope = "global"
		} else if filter.Get() == "仅项目" {
			scope = "project"
		}
		return app.SharedSearchInput{Query: query.Get(), Scope: scope, Offset: offset.Get(), Limit: sharedLimit}
	}, w.api.Search, func(page app.SharedFactPage) {
		sharedList(offset, page.Total, page.Items, true, "暂无生效记忆", func(f app.SharedEntry) (string, string, string) {
			return f.Content, w.scopeLabel(f.Scope) + " · " + CategoryName(f.Category) + " · " + originLabel(f.Origin), ""
		}, w.fact, nil)
	})
}

func originLabel(origin string) string {
	switch origin {
	case "manual":
		return "手动指定"
	case "extracted":
		return "自动提炼"
	case "reviewed":
		return "已审核建议"
	case "imported":
		return "历史导入"
	default:
		return "已有记忆"
	}
}

func (w *sharedScope) fact(f app.SharedEntry) {
	global := f.Scope == "global"
	ui.ScrollView().Style(kit.Fill, s.Padding(24), s.Gap(16)).Children(func() {
		ui.Column().Style(s.Gap(5), s.Width(s.Fill)).Children(func() {
			ui.Text(w.scopeLabel(f.Scope) + " · " + CategoryName(f.Category)).Style(kit.Title)
			ui.Text(originLabel(f.Origin) + " · " + sharedTime(f.UpdatedAt)).Style(kit.Small)
		})
		sharedBlock("当前生效", f.Content)
		ui.Row().Style(kit.Line, s.Wrap(true)).Children(func() {
			kit.Button("查看证据", func() { w.trace.Set(app.SharedTraceInput{ID: f.ID}) }, kit.ButtonOptions{Icon: "Link2"})
			w.factEditor(f, false)
			if global && w.key != "" {
				w.factEditor(f, true)
			}
			kit.Button("在工作台查看", func() {
				key := w.key
				if global {
					key = app.GlobalKey
				}
				w.m.Navigate(model.Target{Page: model.PageMemories, Project: key, Item: f.ID})
			}, kit.ButtonOptions{Variant: kit.Ghost})
		})
		if global && w.key == "" {
			ui.Text("选择项目后，可单独添加项目例外。").Style(kit.Small)
		}
	})
}

// Editing uses a modal so a click on another search hit or workspace can't
// discard the draft or switch its destination. Escape leaves it on this item.
func (w *sharedScope) factEditor(f app.SharedEntry, exception bool) {
	action, initial := "纠正记忆", f.Content
	note := "保存后将更新" + w.scopeLabel(f.Scope) + "的生效记忆。可在记忆工作台查看修改历史。"
	if exception {
		action, initial = "添加项目例外", ""
		note = "仅向 " + w.name + " 添加例外，全局记忆保持原样。"
	}
	open, draft := ui.NewSignal(false), ui.NewSignal(initial)
	kit.Dialog(open, kit.DialogOptions{Title: action, Description: note, Width: 540, Body: func() {
		if exception {
			sharedBlock("全局记忆", f.Content)
		}
		ui.TextArea(draft).Lines(3, 8).Label("修订内容").Style(s.Width(s.Fill)).Focus()
		ui.Text(func() string {
			return fmt.Sprintf("%d / %d 字", len([]rune(strings.TrimSpace(draft.Get()))), app.MaxFactRunes)
		}).Style(kit.Small)
	}, Footer: func() {
		kit.Button("取消", func() { draft.Set(initial); open.Set(false) }).Disabled(w.busy.Get)
		kit.Button("保存并生效", func() {
			content := strings.TrimSpace(draft.Peek())
			w.change(action, func(_ context.Context) error {
				if exception {
					_, err := w.m.Svc.AddFact(w.key, f.Category, "", content)
					return err
				}
				_, err := w.m.Svc.EditFact(f.ID, app.FactEdit{Content: &content})
				return err
			}, w.m.Reload)
		}, kit.ButtonOptions{Variant: kit.Primary}).Disabled(func() bool {
			v := strings.TrimSpace(draft.Get())
			return w.busy.Get() || v == "" || v == f.Content || len([]rune(v)) > app.MaxFactRunes
		})
	}})
	icon := "Pencil"
	if exception {
		icon = "Plus"
	}
	kit.Button(action, func() { open.Set(true) }, kit.ButtonOptions{Icon: icon}).Disabled(w.busy.Get)
}
