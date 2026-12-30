package memories

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/pkg/app"
)

func (w *sharedScope) nativeEditor(g app.SharedGrant, doc app.SharedNativeDetail) {
	open := ui.NewSignal(false)
	action := ui.NewSignal("append")
	old, text, backup := ui.NewSignal(""), ui.NewSignal(""), ui.NewSignal("")
	preview := ui.NewSignal[*app.SharedEditInput](nil)
	token := ui.NewSignal("")
	actions := []struct{ key, title, icon string }{
		{"append", "追加内容", "Plus"}, {"replace", "纠正原文", "Pencil"}, {"restore", "恢复备份", "History"},
	}
	target := g.Path
	if filepath.Base(target) != doc.Title {
		target = filepath.Join(target, doc.Title)
	}
	prepare := func() {
		in := app.SharedEditInput{Grant: g.ID, Ref: doc.Ref, Version: doc.Version, Action: action.Peek()}
		switch in.Action {
		case "restore":
			in.Backup = backup.Peek()
		case "replace":
			in.Old = old.Peek()
			in.Text = text.Peek()
		case "append":
			in.Text = text.Peek()
		}
		token.Set("")
		preview.Set(&in)
	}
	commit := func() {
		if token.Peek() == "" || preview.Peek() == nil || !w.nativeLocalAccess(g) {
			return
		}
		// The confirmation belongs to this exact immutable preview. Do not
		// reconstruct a write from a modified draft or a more recent version.
		in := *preview.Peek()
		in.Confirm = token.Peek()
		token.Set("")
		w.change("写回客户端", func(ctx context.Context) error {
			result, err := w.api.LocalNativeEdit(ctx, in)
			if err == nil && !result.Applied {
				return errors.New("未应用此次写回，请重新预览")
			}
			return err
		}, nil)
	}
	kit.Dialog(open, kit.DialogOptions{Title: "写回客户端", Width: 660, Description: "将修改客户端原件，保存前自动备份。不会写入 Pro Memory 自有记忆。", Body: func() {
		kit.ClientMeta(g.Agent, w.grantName(g)+" · "+doc.Title)
		ui.Text(target).Style(kit.Small, s.Width(s.Fill)).Selectable()
		ui.DynamicOn(preview.Get, func(request *app.SharedEditInput) {
			if request != nil {
				sharedLoad(nil, func(ctx context.Context, _ int) (app.SharedEditResult, error) {
					return w.api.LocalNativeEdit(ctx, *request)
				}, func(result app.SharedEditResult) {
					if result.Confirm == "" || result.Applied || result.Action != request.Action || result.Version != request.Version {
						ui.Text("预览不可用，请返回修改。").Style(kit.Small)
						return
					}
					// Publish confirmation only after this preview is rendered.
					w.c.Post(func() {
						if w.alive && open.Peek() && preview.Peek() == request {
							token.Set(result.Confirm)
						}
					})
					notice := "请核对以下变更，再确认写回。"
					if result.PreviewPartial {
						notice = "预览只显示首处差异附近的片段，字符数为全文长度。"
					}
					if request.Action == "restore" {
						notice = "恢复将替换整个文件，备份之后的其他修改也会被覆盖。" + notice
					}
					ui.Text(notice).Style(kit.Label, s.Width(s.Fill))
					sharedBlock(fmt.Sprintf("修改前 · %d 字", result.BeforeChars), result.Before)
					sharedBlock(fmt.Sprintf("修改后 · %d 字", result.AfterChars), result.After)
				})
				return
			}
			ui.DynamicOn(action.Get, func(a string) {
				if a == "restore" {
					sharedLoad(nil, func(ctx context.Context, _ int) (app.SharedBackupPage, error) {
						return w.api.LocalNativeBackups(ctx, app.SharedBackupInput{Grant: g.ID, Ref: doc.Ref})
					}, func(page app.SharedBackupPage) {
						if len(page.Items) == 0 {
							ui.Text("当前文档还没有备份").Style(kit.Small)
							return
						}
						ui.Text("选择要恢复的备份，再预览修改。").Style(kit.Small)
						for i, item := range page.Items {
							kit.Button(fmt.Sprintf("备份 %d · %s", i+1, sharedTime(item.CreatedAt)), func() { backup.Set(item.ID) }).Checked(func() bool { return backup.Get() == item.ID })
						}
					})
					return
				}
				if a == "replace" {
					field("要纠正的原文 · 必须在文档中仅出现一次", func() {
						ui.TextArea(old).Lines(2, 5).Label("唯一原文").Style(s.Width(s.Fill)).Focus()
					})
				}
				if g.Agent == "hermes" {
					ui.Text("Hermes 的 MEMORY.md 默认上限 2200 字，USER.md 默认上限 1375 字。每次编辑一条记录，请勿跨越或插入分隔行。").Style(kit.Small, s.Width(s.Fill))
				}
				title := "追加到文档末尾"
				if a == "replace" {
					title = "替换为"
				}
				field(title, func() {
					input := ui.TextArea(text).Lines(3, 8).Placeholder("最多 4096 字").Label("写回内容").Style(s.Width(s.Fill))
					if a == "append" {
						input.Focus()
					}
				})
			})
		})
	}, Footer: func() {
		ui.Show(func() bool { return preview.Get() != nil }, func() {
			kit.Button("返回修改", func() { token.Set(""); preview.Set(nil) }).Disabled(w.busy.Get)
			kit.Button("确认写回", commit, kit.ButtonOptions{Variant: kit.Primary}).Disabled(func() bool { return w.busy.Get() || token.Get() == "" })
		}, func() {
			kit.Button("取消", func() { open.Set(false) })
			kit.Button("预览修改", prepare, kit.ButtonOptions{Variant: kit.Primary}).Disabled(func() bool {
				if action.Get() == "restore" {
					return backup.Get() == ""
				}
				draft := text.Get()
				if strings.TrimSpace(draft) == "" || len([]rune(draft)) > 4096 {
					return true
				}
				if action.Get() == "replace" {
					original := old.Get()
					return strings.TrimSpace(original) == "" || len([]rune(original)) > 4096 || original == draft
				}
				return false
			})
		})
	}})
	for _, opt := range actions {
		kit.Button(opt.title, func() {
			token.Set("")
			preview.Set(nil)
			old.Set("")
			text.Set("")
			backup.Set("")
			action.Set(opt.key)
			open.Set(true)
		}, kit.ButtonOptions{Small: true, Icon: opt.icon}).Disabled(w.busy.Get)
	}
}
