package memories

import (
	"context"
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/pkg/app"
)

func (w *sharedScope) proposals() {
	if w.key == "" {
		w.needProject()
		return
	}
	w.withSettings(func(cfg app.SharedSettings) {
		status := ui.NewSignal("待审核")
		ui.Row().Style(kit.Line, s.Padding(10, 18)).Children(func() {
			ui.Select(status, []string{"待审核", "已接受", "已拒绝"}).Label("建议状态").Style(s.Width(130))
			if !cfg.Enabled {
				ui.Text("外部建议已关闭，仍可查看或拒绝。").Style(kit.Small)
				kit.Button("管理外部建议", func() { w.tab.Set(sharedGrants) }, kit.ButtonOptions{Small: true})
			} else {
				ui.Text("仅列出 " + w.name + " 收到的建议。待审核内容不参与召回。").Style(kit.Small)
			}
		})
		ui.DynamicOn(status.Get, func(label string) {
			state := map[string]string{"待审核": "pending", "已接受": "accepted", "已拒绝": "rejected"}[label]
			offset := ui.NewSignal(0)
			sharedLoad(offset.Get, func(ctx context.Context, start int) (app.SharedProposalPage, error) {
				return w.api.Proposals(ctx, state, sharedLimit, start)
			}, func(page app.SharedProposalPage) {
				sharedList(offset, page.Total, page.Items, false, "暂无"+label+"的建议", func(p app.SharedProposal) (string, string, string) {
					return p.Content, w.scopeLabel(p.Scope) + " · " + clientName(p.Agent) + " · " + sharedTime(p.CreatedAt), p.Agent
				}, func(p app.SharedProposal) {
					sharedLoad(nil, func(ctx context.Context, _ int) (app.SharedProposal, error) { return w.api.Proposal(ctx, p.ID) }, func(detail app.SharedProposal) {
						w.review(detail, cfg.Enabled)
					})
				}, nil)
			})
		})
	})
}

func (w *sharedScope) review(p app.SharedProposal, enabled bool) {
	scope := w.scopeLabel(p.Scope)
	ui.ScrollView().Style(kit.Fill, s.Padding(20), s.Gap(14)).Children(func() {
		ui.Text(scope + " · " + CategoryName(p.Category)).Style(kit.Title)
		if p.TargetID != "" {
			sharedBlock("拟替代的原值", p.OldContent)
			ui.Text("目标版本 · " + p.TargetID + " · " + shortShared(p.TargetVersion, 12)).Style(kit.Small).Tooltip(p.TargetVersion)
			sharedBlock("拟改为", p.Content)
		} else {
			sharedBlock("拟新增", p.Content)
		}
		ui.Box().Style(kit.Divider)
		kind := "客户端自述，未经核实"
		switch {
		case p.EvidenceHash == "":
			kind = "来源不可用"
		case p.Session != "":
			kind = fmt.Sprintf("历史会话 · 消息 %d", p.MessageID)
		case p.NativeRef != "":
			kind = "原生记忆"
		}
		sharedBlock("证据 · "+clientName(p.Agent)+" · "+kind, p.Evidence)
		if p.Session != "" {
			sharedBlock("会话引用", p.Session)
		}
		if p.NativeRef != "" {
			sharedBlock("原生记忆引用", p.NativeRef)
		}
		ui.Text("提交时间 " + sharedTime(p.CreatedAt)).Style(kit.Small)
	})
	if p.Status != "pending" {
		return
	}
	ui.Row().Style(kit.Line, s.Padding(12, 20)).Children(func() {
		for _, accept := range []bool{false, true} {
			label, confirm, variant := "拒绝建议", "确认拒绝", kit.Secondary
			note := "拒绝后不会修改生效记忆。"
			if accept {
				label, confirm, variant = "接受建议", "确认写入", kit.Primary
				note = "写入范围为 " + scope + "。确认后将复查来源和目标，再应用所选建议。"
			}
			open := ui.NewSignal(false)
			kit.Confirm(open, kit.ConfirmOptions{Title: label, Text: note, ConfirmLabel: confirm, Destructive: !accept, OnConfirm: func() {
				w.change(label, func(ctx context.Context) error { _, err := w.api.Decide(ctx, p.ID, accept); return err }, func() {
					if accept {
						w.m.Reload()
					}
				})
			}})
			kit.Button(label, func() { open.Set(true) }, kit.ButtonOptions{Variant: variant}).Disabled(func() bool { return w.busy.Get() || accept && (!enabled || p.EvidenceHash == "") })
		}
	})
}
