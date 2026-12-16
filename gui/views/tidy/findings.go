package tidy

import (
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

// draft is the text the review desk edits for a near-duplicate merge or a split, by fingerprint.
type draft struct {
	fp   string
	keep string // the fact the merge keeps
	text *ui.Signal[string]
}

var current *draft

// draftFor is the draft of a finding, made with its proposed text the first time.
func (p *page) draftFor(f model.Finding) *draft {
	if current != nil && current.fp == f.Fingerprint {
		return current
	}
	d := &draft{fp: f.Fingerprint, text: ui.NewSignal("")}
	switch f.Kind {
	case app.FindingNearDuplicate:
		best := f.Facts[0]
		for _, r := range f.Facts {
			if runes(r.Content) > runes(best.Content) {
				best = r
			}
		}
		d.keep = best.ID
		d.text = ui.NewSignal(best.Content)
	case app.FindingTooLong:
		d.text = ui.NewSignal(strings.Join(splitText(f.Facts[0].Content, app.MaxFactRunes), "\n\n"))
	}
	current = d
	return d
}

// splitText cuts a text at sentence ends into parts of at most n runes.
func splitText(text string, n int) []string {
	var sentences []string
	var b strings.Builder
	for _, r := range strings.TrimSpace(text) {
		b.WriteRune(r)
		if strings.ContainsRune("。；;！？!?\n", r) {
			sentences = append(sentences, strings.TrimSpace(b.String()))
			b.Reset()
		}
	}
	if strings.TrimSpace(b.String()) != "" {
		sentences = append(sentences, strings.TrimSpace(b.String()))
	}
	var parts []string
	cur := ""
	for _, sn := range sentences {
		if sn == "" {
			continue
		}
		if cur != "" && runes(cur+sn) > n {
			parts = append(parts, cur)
			cur = ""
		}
		cur += sn
	}
	if cur != "" {
		parts = append(parts, cur)
	}
	return parts
}

// parts are the split draft's parts: paragraphs separated by blank lines.
func parts(text string) []string {
	var out []string
	for _, part := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n\n") {
		if t := strings.TrimSpace(part); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func (p *page) position() string {
	items := p.items.Get()
	i := slices.IndexFunc(items, func(it item) bool { return it.Key == p.cursor.Get() })
	if i < 0 {
		return ""
	}
	return fmt.Sprintf("%d / %d", i+1, len(items))
}

// applyLabel is what A does for a kind.
func applyLabel(kind string) string {
	switch kind {
	case app.FindingNearDuplicate:
		return "合并"
	case app.FindingTooLong:
		return "拆分"
	case app.FindingExpiredPlanned:
		return "续期"
	case app.FindingLowAdoption:
		return "遗忘"
	case app.FindingRegistry:
		return "清理"
	}
	return "应用"
}

func dismissLabel(kind string) string {
	switch kind {
	case app.FindingNearDuplicate:
		return "都保留"
	case app.FindingLowAdoption:
		return "保留 90 天"
	}
	return "忽略"
}

// findingDetail is the review desk of a finding.
func (p *page) findingDetail(f model.Finding) {
	m := p.m
	kit.PaneHead(func() {
		ui.Text(findingNames[f.Kind]).Style(kit.HeadTitle)
	}, func() {
		if len(f.Facts) > 0 {
			kit.Button("在记忆页打开", func() { m.Navigate(model.Target{Page: model.PageMemories, Item: f.Facts[0].ID}) },
				kit.ButtonOptions{Icon: "ExternalLink"})
		}
		kit.IconButton("Ellipsis", "更多", nil).PopoverMenuButton(func(mn *ui.Menu) { p.findingMenu(mn, f) })
		p.fullscreenButton()
	}, func() {
		ui.Row().Style(kit.Line, s.Gap(10), s.Wrap(true), s.GapY(6)).Children(func() {
			if f.Group == model.GroupReview {
				kit.Tag("逐条核对", theme.Danger)
			} else {
				kit.Tag("可批量处理", theme.Success)
			}
			ui.Text(p.impact(f)).Style(s.FontSize(theme.TextMD), s.TextColor(theme.InkSoft), kit.OneLine)
		})
	})
	ui.ScrollView().Style(kit.PaneBody, s.Gap(16)).Children(func() {
		switch f.Kind {
		case app.FindingNearDuplicate:
			p.mergeBody(f)
		case app.FindingTooLong:
			p.splitBody(f)
		case app.FindingRegistry:
			p.registryBody(f)
		default:
			for _, r := range f.Facts {
				p.factCard(r, nil)
			}
		}
	})
	kit.DecisionBar(func() {
		kit.KeyButton(applyLabel(f.Kind), "A", func() { p.apply(f) }, kit.ButtonOptions{Variant: applyVariant(f.Kind)})
		if f.Kind == app.FindingNearDuplicate || f.Kind == app.FindingTooLong {
			ui.Show(func() bool { return !p.editing.Get() }, func() {
				kit.KeyButton("改写", "E", func() { p.edit(f) })
			}, func() {
				kit.Button("改完", func() { p.editing.Set(false) }, kit.ButtonOptions{Variant: kit.Ghost})
			})
		} else if len(f.Facts) > 0 {
			kit.KeyButton("编辑", "E", func() { p.edit(f) })
		}
		if f.Kind == app.FindingExpiredPlanned {
			kit.Button("遗忘", func() { p.forget(f) }, kit.ButtonOptions{Variant: kit.Danger})
		}
		kit.KeyButton(dismissLabel(f.Kind), "D", func() { p.dismiss(f) }, kit.ButtonOptions{Variant: kit.Ghost})
	}, p.position)
}

func applyVariant(kind string) kit.Variant {
	if kind == app.FindingLowAdoption {
		return kit.Danger
	}
	return kit.Primary
}

func (p *page) fullscreenButton() {
	ui.Dynamic(func() {
		if p.fullscreen.Get() {
			kit.IconButton("Minimize2", "退出全屏（Esc）", func() { p.fullscreen.Set(false) })
		} else {
			kit.IconButton("Maximize2", "全屏", func() { p.fullscreen.Set(true) })
		}
	})
}

// factCard shows a fact of a finding; tools are buttons at its end.
func (p *page) factCard(r app.FactRef, tools func()) {
	m := p.m
	ui.Column().Style(s.Gap(6), s.Padding(12, 14), s.BorderWidth(1), s.BorderColor(theme.Line), s.Radius(theme.RadiusLG), s.Background(theme.Sheet)).
		ContextMenu(func(mn *ui.Menu) {
			mn.Item("在记忆页打开").OnClick(func() { m.Navigate(model.Target{Page: model.PageMemories, Item: r.ID}) })
			mn.Item("复制内容").OnClick(func() { p.c.WriteClipboard(r.Content) })
		}).Children(func() {
		ui.Text(r.Content).Style(kit.Body, s.LineHeight(1.65)).Selectable()
		ui.Row().Style(kit.Line, s.Gap(10), s.Wrap(true)).Children(func() {
			kit.MetaItem("Tag", categoryName(r.Category))
			kit.MetaItem("Hash", fmt.Sprintf("%d 字", runes(r.Content)))
			if r.ExpiresAt > 0 {
				kit.MetaItem("CalendarClock", "到期 "+time.Unix(r.ExpiresAt, 0).Format("2006-01-02"))
			}
			if r.Recalled > 0 {
				kit.MetaItem("Zap", fmt.Sprintf("注入 %d · 采纳 %d", r.Recalled, r.Used))
			}
			if r.UpdatedAt > 0 {
				kit.MetaItem("Clock", kit.Ago(time.Unix(r.UpdatedAt, 0)))
			}
			ui.Box().Style(kit.Fill)
			if tools != nil {
				tools()
			}
		})
	})
}

var categoryNames = map[string]string{
	"decision": "决策", "preference": "偏好", "pitfall": "踩坑", "workflow": "流程", "planned": "计划", "fact": "事实",
}

func categoryName(c string) string {
	if n, ok := categoryNames[c]; ok {
		return n
	}
	return c
}

// mergeBody shows a near-duplicate cluster and the merged text that replaces it.
func (p *page) mergeBody(f model.Finding) {
	d := p.draftFor(f)
	keep := ui.NewSignal(d.keep)
	kit.SectionHead("近似的记忆", func() string { return fmt.Sprint(len(f.Facts)) }, nil)
	for _, r := range f.Facts {
		p.factCard(r, func() {
			ui.Show(func() bool { return keep.Get() == r.ID }, func() {
				kit.Tag("保留这条", theme.Success)
			}, func() {
				kit.LinkButton("Check", "以这条为准", func() {
					d.keep = r.ID
					keep.Set(r.ID)
					d.text.Set(r.Content)
				})
			})
		})
	}
	kit.SectionHead("合并后", nil, nil)
	p.draftField(d, "合并后的正文", false)
}

// splitBody shows an oversized fact and the parts it splits into.
func (p *page) splitBody(f model.Finding) {
	d := p.draftFor(f)
	kit.SectionHead("原文", nil, nil)
	p.factCard(f.Facts[0], nil)
	kit.SectionHead("拆分后", func() string { return fmt.Sprint(len(parts(d.text.Get()))) }, nil)
	p.draftField(d, "拆分后的正文", true)
}

// draftField shows the draft as text, or a text area while editing.
func (p *page) draftField(d *draft, label string, split bool) {
	ui.Show(p.editing.Get, func() {
		ta := ui.TextArea(d.text).Lines(4, 16)
		ta.Label(label)
		ta.Style(s.Width(s.Fill), s.FontSize(theme.TextBase), s.Background(theme.Sheet))
		ta.AutoFocus()
	}, func() {
		ui.Column().Style(s.Gap(8)).Children(func() {
			ui.For(func() []string {
				if split {
					return parts(d.text.Get())
				}
				return []string{strings.TrimSpace(d.text.Get())}
			}, func(text string) string { return text }, func(text string) {
				ui.Text(text).Style(kit.Body, s.LineHeight(1.65), s.Padding(10, 14), s.BorderWidth(1), s.BorderColor(theme.Line), s.Radius(theme.RadiusMD), s.Background(theme.Sheet)).Selectable()
			})
		})
	})
	ui.Text(func() string {
		if split {
			ps := parts(d.text.Get())
			long := 0
			for _, x := range ps {
				if runes(x) > app.MaxFactRunes {
					long++
				}
			}
			if long > 0 {
				return fmt.Sprintf("%d 段，其中 %d 段超过 %d 字；空行分段", len(ps), long, app.MaxFactRunes)
			}
			return fmt.Sprintf("%d 段；空行分段", len(ps))
		}
		return fmt.Sprintf("%d / %d 字", runes(d.text.Get()), app.MaxFactRunes)
	}).Style(kit.Meta)
}

// registryBody shows a project registry finding.
func (p *page) registryBody(f model.Finding) {
	a := f.Registry
	ui.Column().Style(s.Gap(8), s.Padding(12, 14), s.BorderWidth(1), s.BorderColor(theme.Line), s.Radius(theme.RadiusLG), s.Background(theme.Sheet)).Children(func() {
		ui.Text(a.Name).Style(kit.Heading)
		ui.Text(a.Root).Style(kit.Mono, s.TextColor(theme.InkSoft)).Selectable()
		ui.Row().Style(kit.Line, s.Gap(10)).Children(func() {
			kit.Tag(pruneReason(a.Reason), theme.Warning)
			if a.Action == "archive" {
				kit.MetaItem("Archive", fmt.Sprintf("清理时归档，保留 %d 条记忆", a.ActiveFacts))
			} else {
				kit.MetaItem("Trash2", "清理时删除登记")
			}
		})
	})
}

func (p *page) findingMenu(mn *ui.Menu, f model.Finding) {
	m := p.m
	mn.Item(applyLabel(f.Kind)).OnClick(func() { p.apply(f) })
	mn.Item(dismissLabel(f.Kind)).OnClick(func() { p.dismiss(f) })
	if f.Kind != app.FindingRegistry {
		mn.Item("遗忘全部涉及的记忆").OnClick(func() { p.forget(f) })
	}
	mn.Separator()
	if len(f.Facts) > 0 {
		mn.Item("在记忆页打开").OnClick(func() { m.Navigate(model.Target{Page: model.PageMemories, Item: f.Facts[0].ID}) })
	}
	if pr := f.Project(); pr != "" {
		mn.Item("只看这个项目").OnClick(func() { p.project.Set(pr) })
	}
}

// apply does what A does for the finding.
func (p *page) apply(f model.Finding) {
	m := p.m
	c := p.c
	svc := m.Svc
	switch f.Kind {
	case app.FindingNearDuplicate:
		d := p.draftFor(f)
		text := strings.TrimSpace(d.text.Peek())
		if text == "" {
			kit.Note(c, "合并后的正文是空的")
			return
		}
		var others []string
		for _, r := range f.Facts {
			if r.ID != d.keep {
				others = append(others, r.ID)
			}
		}
		keep := d.keep
		kit.Async(c, func() (app.Fact, error) { return svc.MergeFacts(keep, text, others) }, func(got app.Fact, err error) {
			if err != nil {
				kit.Fail(c, "合并失败", err)
				return
			}
			current = nil
			p.handledNow(f.Fingerprint)
			c.AddToast(ui.Toast{Title: fmt.Sprintf("已合并 %d 条", len(f.Facts)), Type: "success", Action: "查看",
				OnAction: func() { m.Navigate(model.Target{Page: model.PageMemories, Item: got.ID}) }})
		})
	case app.FindingTooLong:
		ps := parts(p.draftFor(f).text.Peek())
		if len(ps) < 2 {
			kit.Note(c, "至少要分成两段", "段与段之间空一行")
			return
		}
		id := f.Facts[0].ID
		kit.Async(c, func() ([]app.Fact, error) { return svc.SplitFact(id, ps) }, func(got []app.Fact, err error) {
			if err != nil {
				kit.Fail(c, "拆分失败", err)
				return
			}
			current = nil
			p.handledNow(f.Fingerprint)
			kit.Done(c, fmt.Sprintf("已拆成 %d 条", len(got)))
		})
	case app.FindingExpiredPlanned:
		p.verify([]model.Finding{f})
	case app.FindingLowAdoption:
		p.forget(f)
	case app.FindingRegistry:
		p.pruneOpen.Set(true)
	}
}

// edit does what E does: rewrite the draft, or edit the fact on the memories page.
func (p *page) edit(f model.Finding) {
	if f.Kind == app.FindingNearDuplicate || f.Kind == app.FindingTooLong {
		p.draftFor(f)
		p.editing.Set(true)
		return
	}
	if len(f.Facts) > 0 {
		p.m.Navigate(model.Target{Page: model.PageMemories, Item: f.Facts[0].ID})
	}
}

func factIDs(fs []model.Finding) []string {
	var out []string
	for _, f := range fs {
		for _, r := range f.Facts {
			if !slices.Contains(out, r.ID) {
				out = append(out, r.ID)
			}
		}
	}
	return out
}

func fingerprints(fs []model.Finding) []string {
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = f.Fingerprint
	}
	return out
}

func (p *page) verify(fs []model.Finding) {
	c := p.c
	svc := p.m.Svc
	var expired []model.Finding
	for _, f := range fs {
		if f.Kind == app.FindingExpiredPlanned {
			expired = append(expired, f)
		}
	}
	idList := factIDs(expired)
	if len(idList) == 0 {
		return
	}
	kit.Async(c, func() ([]app.Fact, error) { return svc.VerifyFacts(idList) }, func(got []app.Fact, err error) {
		if err != nil {
			kit.Fail(c, "续期失败", err)
			return
		}
		p.handledNow(fingerprints(expired)...)
		kit.Done(c, fmt.Sprintf("已续期 %d 条", len(got)))
	})
}

// forget moves the facts of the findings to the recycle bin, undoable.
func (p *page) forgetAll(fs []model.Finding) {
	c := p.c
	svc := p.m.Svc
	idList := factIDs(fs)
	if len(idList) == 0 {
		return
	}
	kit.Async(c, func() ([]app.Fact, error) { return svc.ForgetFacts(idList) }, func(got []app.Fact, err error) {
		if err != nil {
			kit.Fail(c, "遗忘失败", err)
			return
		}
		p.handledNow(fingerprints(fs)...)
		gone := make([]string, len(got))
		for i, g := range got {
			gone[i] = g.ID
		}
		c.AddToast(ui.Toast{Title: fmt.Sprintf("已把 %d 条移入回收站", len(got)), Type: "success", Action: "撤销", OnAction: func() {
			kit.Async(c, func() ([]app.Fact, error) { return svc.RestoreFacts(gone) }, func(_ []app.Fact, err error) {
				if err != nil {
					kit.Fail(c, "撤销失败", err)
					return
				}
				p.m.Reload()
				p.m.RefreshPending()
			})
		}})
	})
}

func (p *page) forget(f model.Finding) { p.forgetAll([]model.Finding{f}) }

// dismissAll ignores the findings (the kind's default time), undoable.
func (p *page) dismissAll(fs []model.Finding) {
	c := p.c
	svc := p.m.Svc
	if len(fs) == 0 {
		return
	}
	kit.Async(c, func() (struct{}, error) {
		for _, f := range fs {
			if err := svc.DismissFinding(f.Fingerprint, f.Kind, 0); err != nil {
				return struct{}{}, err
			}
		}
		return struct{}{}, nil
	}, func(_ struct{}, err error) {
		if err != nil {
			kit.Fail(c, "忽略失败", err)
			return
		}
		current = nil
		p.handledNow(fingerprints(fs)...)
		title := "已忽略"
		if len(fs) > 1 {
			title = fmt.Sprintf("已忽略 %d 项", len(fs))
		}
		c.AddToast(ui.Toast{Title: title, Type: "success", Action: "撤销", OnAction: func() {
			kit.Async(c, func() (struct{}, error) {
				for _, f := range fs {
					if err := svc.UndismissFinding(f.Fingerprint); err != nil {
						return struct{}{}, err
					}
				}
				return struct{}{}, nil
			}, func(_ struct{}, err error) {
				if err != nil {
					kit.Fail(c, "撤销失败", err)
					return
				}
				p.m.RefreshPending()
			})
		}})
	})
}

func (p *page) dismiss(f model.Finding) { p.dismissAll([]model.Finding{f}) }

func (p *page) batchVerify()  { p.verify(p.chosenFindings()) }
func (p *page) batchForget()  { p.forgetAll(withFacts(p.chosenFindings())) }
func (p *page) batchDismiss() { p.dismissAll(p.chosenFindings()) }

func withFacts(fs []model.Finding) []model.Finding {
	return slices.DeleteFunc(slices.Clone(fs), func(f model.Finding) bool { return len(f.Facts) == 0 })
}
