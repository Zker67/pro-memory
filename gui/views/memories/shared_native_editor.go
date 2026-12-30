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
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

func (w *sharedScope) nativeEditor(g app.SharedGrant, doc app.SharedNativeDetail) {
	open := ui.NewSignal(false)
	action := ui.NewSignal("append")
	old, text, backup := ui.NewSignal(""), ui.NewSignal(""), ui.NewSignal("")
	preview := ui.NewSignal[*app.SharedEditInput](nil)
	token := ui.NewSignal("")
	base := doc.Version
	failure := ui.NewSignal("")
	live := true
	ui.OnCleanup(func() { live = false })
	w.guardNativeDraft(open, func() bool { return old.Peek() != "" || text.Peek() != "" }, func() {
		old.Set("")
		text.Set("")
		if base != doc.Version {
			w.reload()
		}
	})
	ui.Watch(open.Get, func(next, _ bool) {
		if !next {
			token.Set("")
			preview.Set(nil)
		}
	})
	actions := []struct{ key, title string }{
		{"append", "追加内容"}, {"replace", "纠正原文"}, {"restore", "恢复备份"},
	}
	target := g.Path
	if filepath.Base(target) != doc.Title {
		target = filepath.Join(target, doc.Title)
	}
	prepare := func() {
		in := app.SharedEditInput{Grant: g.ID, Ref: doc.Ref, Version: base, Action: action.Peek()}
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
		failure.Set("")
		preview.Set(&in)
	}
	// An error invalidates the immutable preview only. Keep the two text
	// inputs separate from the source and never replay a confirmation.
	reject := func(request *app.SharedEditInput, err error) {
		w.c.Post(func() {
			if live && open.Peek() && preview.Peek() == request {
				token.Set("")
				failure.Set(err.Error())
			}
		})
	}
	commit := func() {
		if token.Peek() == "" || preview.Peek() == nil || !w.nativeLocalAccess(g) {
			return
		}
		// The confirmation belongs to this exact immutable preview. Do not
		// reconstruct a write from a modified draft or a more recent version.
		request := preview.Peek()
		in := *request
		in.Confirm = token.Peek()
		token.Set("")
		w.change("写回客户端", func(ctx context.Context) error {
			result, err := w.api.LocalNativeEdit(ctx, in)
			if err == nil && !result.Applied {
				return errors.New("未应用此次写回，请重新预览")
			}
			if err != nil {
				reject(request, err)
			}
			return err
		}, nil)
	}
	kit.Dialog(open, kit.DialogOptions{Title: "写回客户端", Width: 660, Description: "将修改客户端原件，保存前自动备份。不会写入 Pro Memory 自有记忆。", Body: func() {
		kit.ClientMeta(g.Agent, w.grantName(g)+" · "+doc.Title)
		ui.Text(target).Style(kit.Small, s.Width(s.Fill)).Selectable()
		ui.Dynamic(func() {
			request := preview.Get()
			if request != nil {
				if problem := failure.Get(); problem != "" {
					sharedLoad(nil, func(ctx context.Context, _ int) (app.SharedNativeDetail, error) {
						current, err := w.api.NativeRead(ctx, app.SharedReadInput{Scope: "project", Grant: g.ID, Ref: doc.Ref, Chars: 480})
						if err != nil && ctx.Err() == nil {
							// The editor and reader both hold a snapshot. Neither may
							// keep displaying it after the grant has been withdrawn.
							w.c.Post(func() {
								if live && w.alive {
									w.reload()
									kit.Note(w.c, "来源不可用，请重新选择原件")
								}
							})
						}
						return current, err
					}, func(current app.SharedNativeDetail) {
						if !current.CanEdit || current.Grant != g.ID || current.Ref != doc.Ref || current.Agent != g.Agent || current.ProjectKey != g.ProjectKey || current.Version == "" || !w.nativeLocalAccess(g) {
							w.reload()
							return
						}
						if current.Version != request.Version {
							kit.Notice("TriangleAlert", theme.Warning, func() string { return "原件已更新，请核对新内容后重新预览。" }, nil)
							sharedBlock("当前原件 · 开头片段", current.Body)
							base = current.Version
						} else {
							kit.Notice("TriangleAlert", theme.Warning, func() string { return problem }, nil)
						}
						if action.Peek() != "restore" {
							sharedBlock("草稿已保留", text.Peek())
						}
					})
					return
				}
				sharedLoad(nil, func(ctx context.Context, _ int) (app.SharedEditResult, error) {
					result, err := w.api.LocalNativeEdit(ctx, *request)
					if err != nil && ctx.Err() == nil {
						reject(request, err)
					}
					return result, err
				}, func(result app.SharedEditResult) {
					if result.Confirm == "" || result.Applied || result.Action != request.Action || result.Version != request.Version {
						ui.Text("预览不可用，请返回修改。").Style(kit.Small)
						return
					}
					// Publish confirmation only after this preview is rendered.
					w.c.Post(func() {
						if live && open.Peek() && preview.Peek() == request {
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
					nativeEditBlock(fmt.Sprintf("修改前 · %d 字", result.BeforeChars), result.Before, old.Get, theme.Danger)
					nativeEditBlock(fmt.Sprintf("修改后 · %d 字", result.AfterChars), result.After, text.Get, theme.Success)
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
			ui.Show(func() bool { return failure.Get() == "" }, func() {
				kit.Button("确认写回", commit, kit.ButtonOptions{Variant: kit.Primary}).Disabled(func() bool { return w.busy.Get() || token.Get() == "" })
			})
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
	kit.Button("编辑原件", nil, kit.ButtonOptions{Small: true, Icon: "ChevronDown"}).Disabled(w.busy.Get).PopoverMenuButton(func(menu *ui.Menu) {
		for _, opt := range actions {
			menu.Item(opt.title).OnClick(func() {
				token.Set("")
				preview.Set(nil)
				old.Set("")
				text.Set("")
				backup.Set("")
				action.Set(opt.key)
				open.Set(true)
			})
		}
	})
}

func nativeEditBlock(title, excerpt string, change func() string, tone s.Color) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Padding(10, 12), s.Radius(theme.RadiusMD), s.Background(tone.Alpha(.06))).Children(func() {
		ui.Text(title).Style(kit.Label, s.TextColor(tone))
		body := ui.Text(excerpt).Style(kit.Body, s.Width(s.Fill)).Selectable()
		// Only mark an unambiguous change in the service's redacted preview.
		// An excerpt may omit part of a long replacement.
		body.HighlightText(&ui.TextHighlight{Terms: func() []string {
			term := change()
			if term == "" || !strings.Contains(excerpt, term) || strings.Count(strings.ToLower(excerpt), strings.ToLower(term)) != 1 {
				return nil
			}
			return []string{term}
		}})
	})
}
