package memories

import (
	"context"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/pkg/app"
)

func (w *sharedScope) nativeActions(g app.SharedGrant, doc app.SharedNativeDetail, suggestions bool) {
	ui.Row().Style(kit.Line, s.Padding(0, 12, 10), s.Gap(5)).Children(func() {
		if g.ProjectKey != "" && g.ProjectKey != w.key {
			ui.Text("跨项目只读 · 请切换到 "+w.projectName(g.ProjectKey)+" 操作").Style(kit.Small, kit.Fill)
			if doc.Reference != "" {
				w.nativeCitation(g, doc.Item)
			}
			return
		}
		switch doc.Kind {
		case "instruction":
			ui.Text("指令仅供查看").Style(kit.Small)
			return
		case "document":
			ui.Text("文档仅供查看").Style(kit.Small)
			return
		case "memory", "summary":
			if w.key != "" {
				w.nativeConclusion(g, doc, false)
				w.nativeAdoptions(g, doc)
				if suggestions {
					w.nativeConclusion(g, doc, true)
				}
			} else {
				ui.Text("选择项目后可采纳到自有记忆").Style(kit.Small)
			}
		}
		if doc.Kind == "memory" {
			if doc.CanEdit && doc.Version != "" && w.nativeLocalAccess(g) {
				w.nativeEditor(g, doc)
			} else {
				ui.Text("原件仅供查看").Style(kit.Small, kit.OneLine, kit.Fill)
			}
		}
	})
}

// A citation identifies the document, not the current folder. Never place the
// absolute path or a body excerpt on the clipboard as part of the reference.
func (w *sharedScope) nativeCitation(g app.SharedGrant, item app.SharedNativeItem) {
	if g.ID == "" || item.Ref == "" || item.Version == "" {
		return
	}
	label := "复制引用"
	value := "grant=" + g.ID + " ref=" + item.Ref
	tip := "复制 grant 和 ref。读取时仍需核实当前权限。"
	if item.Reference != "" {
		value = item.Reference
		tip = "仅供标注跨项目来源。精确读取仍需 grant 和 ref。"
	}
	kit.Button(label, func() {
		w.c.WriteClipboard(value)
		kit.Note(w.c, "已复制来源引用", tip)
	}, kit.ButtonOptions{Small: true, Variant: kit.Ghost, Icon: "Copy", Tip: tip})
}

// The desktop preview can deliberately restrict changes to its own samples.
func (w *sharedScope) nativeLocalAccess(g app.SharedGrant) bool {
	if g.ID == "" || g.Path == "" || g.ProjectKey != "" && g.ProjectKey != w.key {
		return false
	}
	return w.m.AllowNativeEditFn == nil || w.m.AllowNativeEditFn(g.Path)
}

// Only the source manager changes persistent CLI and MCP access. The
// interactive desktop editor confirms each write without changing this flag.
func (w *sharedScope) accessButton(g app.SharedGrant) {
	if !w.nativeLocalAccess(g) {
		return
	}
	open := ui.NewSignal(false)
	label, operation := "允许 CLI / MCP 写回", "启用外部写回"
	message := "允许 CLI 和已启用写回工具的 MCP 编辑此来源支持的记忆文件。每次修改仍需预览和确认。"
	if g.Writable {
		label, operation = "关闭 CLI / MCP 写回", "停用外部写回"
		message = "关闭后，CLI 和 MCP 不能再写回此来源。仍可在本机界面编辑和恢复备份。"
	}
	kit.Confirm(open, kit.ConfirmOptions{Title: label + " · " + w.grantName(g), Text: message, ConfirmLabel: "确认" + label, Body: func() {
		ui.Text(g.Path).Style(kit.Body, s.Width(s.Fill)).Selectable()
	}, OnConfirm: func() {
		w.change(operation, func(ctx context.Context) error {
			_, err := w.api.NativeAccess(ctx, g.ID, !g.Writable)
			return err
		}, nil)
	}})
	kit.Button(label, func() { open.Set(true) }, kit.ButtonOptions{Small: true, Icon: "ShieldCheck", Variant: kit.Ghost}).Disabled(w.busy.Get)
}

// Adoption is an explicit, user-authored fact. Proposals retain their
// separate review process. Neither operation modifies the native source.
func (w *sharedScope) nativeConclusion(g app.SharedGrant, doc app.SharedNativeDetail, proposal bool) {
	open := ui.NewSignal(false)
	label, submit, input := "采纳为自有记忆", "确认采纳", "采纳内容"
	description := "写下已核实的结论，保存到 Pro Memory 并保留来源依据。客户端原件不会改变。"
	if proposal {
		label, submit, input = "提交项目建议", "提交审核", "建议内容"
		description = "为 " + w.name + " 提交项目建议，引用此原生记忆作为证据。审核通过后才会生效。"
	}
	draft := ui.NewSignal("")
	scope := ui.NewSignal("当前项目")
	category := ui.NewSignal("事实")
	w.guardNativeDraft(open, func() bool { return draft.Peek() != "" }, func() { draft.Set("") })
	kit.Dialog(open, kit.DialogOptions{Title: label, Description: description, Width: 520, Body: func() {
		kit.ClientMeta(g.Agent, w.grantName(g)+" · "+doc.Title)
		if !proposal {
			ui.Row().Style(kit.Line, s.Gap(10)).Children(func() {
				ui.Select(scope, []string{"当前项目", "全局"}).Label("采纳范围").Style(s.Width(145))
				ui.Select(category, []string{"事实", "决策", "踩坑", "流程", "偏好", "计划"}).Label("采纳分类").Style(s.Width(125))
			})
			ui.Text(func() string {
				if scope.Get() == "全局" {
					return "将写入所有项目共用的全局记忆"
				}
				return "将写入项目 · " + w.name
			}).Style(kit.Small)
		}
		ui.TextInput(draft).Placeholder("用一句话写下结论，最多 240 字").Label(input).Style(s.Width(s.Fill)).Focus()
	}, Footer: func() {
		kit.Button("取消", func() { open.Set(false) }).Disabled(w.busy.Get)
		kit.Button(submit, func() {
			content := strings.TrimSpace(draft.Peek())
			if proposal {
				in := app.SharedSuggestInput{Scope: "project", Content: content, NativeGrant: g.ID, NativeRef: doc.Ref}
				w.change(submit, func(ctx context.Context) error { _, err := w.api.Suggest(ctx, in); return err }, func() { w.tab.Set(sharedReview) })
				return
			}
			in := app.SharedAdoptInput{Grant: g.ID, Ref: doc.Ref, Version: doc.Version, Scope: "project", Category: categoryKey(category.Peek()), Content: content}
			if scope.Peek() == "全局" {
				in.Scope = "global"
			}
			w.change("采纳记忆", func(ctx context.Context) error { _, err := w.api.AdoptNative(ctx, in); return err }, func() {
				w.m.Reload()
				w.trace.Set(app.SharedTraceInput{})
				w.factsOpen.Set(true)
				w.tab.Set(sharedActive)
			})
		}, kit.ButtonOptions{Variant: kit.Primary}).Disabled(func() bool {
			return w.busy.Get() || strings.TrimSpace(draft.Get()) == "" || len([]rune(draft.Get())) > app.MaxFactRunes
		})
	}})
	if proposal {
		kit.IconButton("ListChecks", label, func() { open.Set(true) }, kit.ButtonOptions{Small: true, Variant: kit.Ghost}).Disabled(w.busy.Get)
		return
	}
	kit.Button(label, func() { open.Set(true) }, kit.ButtonOptions{Small: true, Icon: "Brain", Variant: kit.Primary}).Disabled(w.busy.Get)
}

// Keep the reader mounted underneath the lookup. Returning to the source must
// leave its current search match, position and selection untouched.
func (w *sharedScope) nativeAdoptions(g app.SharedGrant, doc app.SharedNativeDetail) {
	open := ui.NewSignal(false)
	kit.Button("采纳记录", func() { open.Set(true) }, kit.ButtonOptions{Small: true, Variant: kit.Ghost, Tip: "查看以这份原文为依据的生效记忆"}).Disabled(w.busy.Get)
	kit.Dialog(open, kit.DialogOptions{
		Title: "采纳记录", Width: 560,
		Description: "仅显示从当前项目核实、仍以这份原文为依据的生效记忆。",
		Body: func() {
			kit.ClientMeta(g.Agent, w.grantName(g)+" · "+doc.Title)
			offset := ui.NewSignal(0)
			sharedLoad(offset.Get, func(ctx context.Context, start int) (app.SharedFactPage, error) {
				return w.api.NativeConclusions(ctx, g.ID, doc.Ref, doc.Version, sharedLimit, start)
			}, func(page app.SharedFactPage) {
				if page.Total == 0 {
					ui.Text("当前原文暂无已采纳的结论").Style(kit.Small)
					return
				}
				for _, f := range page.Items {
					sharedBlock(w.scopeLabel(f.Scope)+" · "+CategoryName(f.Category)+" · "+sharedTime(f.UpdatedAt), f.Content)
				}
				sharedPager(offset, page.Total)
			})
		},
		Footer: func() { kit.Button("返回原文", func() { open.Set(false) }) },
	})
}

// Apply the same close policy to the cancel button, Escape and the window's X.
// Closing the confirmation itself leaves the owner's draft intact.
func (w *sharedScope) guardNativeDraft(open *ui.Signal[bool], dirty func() bool, discard func()) {
	confirm := ui.NewSignal(false)
	ui.Watch(open.Get, func(next, prev bool) {
		if !next && prev && dirty() && !w.busy.Peek() {
			confirm.Set(true)
		}
	})
	ui.Watch(confirm.Get, func(next, prev bool) {
		if !next && prev && dirty() {
			open.Set(true)
		}
	})
	kit.Dialog(confirm, kit.DialogOptions{Title: "放弃未保存的修改？", Description: "草稿只在当前编辑窗口中保留。", Footer: func() {
		kit.Button("继续编辑", func() { confirm.Set(false) }).Focus()
		kit.Button("放弃草稿", func() { discard(); confirm.Set(false) }, kit.ButtonOptions{Variant: kit.Danger})
	}})
}
