package memories

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/pkg/app"
)

// forgetState is the confirmation of forgetting facts.
type forgetState struct {
	open  *ui.Signal[bool]
	facts []app.Fact
}

// verify re-verifies facts (a planned fact's TTL restarts from today).
func (p *page) verify(facts []app.Fact) {
	if len(facts) == 0 {
		return
	}
	svc := p.m.Svc
	kit.Async(p.c, func() ([]app.Fact, error) { return svc.VerifyFacts(ids(facts)) }, func(got []app.Fact, err error) {
		if err != nil {
			kit.Fail(p.c, "复核失败", err)
			return
		}
		p.m.Reload()
		switch {
		case len(got) > 1:
			kit.Done(p.c, fmt.Sprintf("已复核 %d 条", len(got)))
		case len(got) == 1 && got[0].ExpiresAt > 0:
			kit.Done(p.c, "已复核", "有效期延到 "+time.Unix(got[0].ExpiresAt, 0).Format("2006-01-02"))
		default:
			kit.Done(p.c, "已复核")
		}
	})
}

// askForget asks before forgetting facts.
func (p *page) askForget(facts []app.Fact) {
	if len(facts) == 0 {
		return
	}
	p.forget.facts = facts
	p.forget.open.Set(true)
}

func (p *page) doForget(facts []app.Fact) {
	svc := p.m.Svc
	next := ""
	if len(facts) == 1 {
		next = p.nextAfter(factKey(facts[0].ID))
	}
	kit.Async(p.c, func() ([]app.Fact, error) { return svc.ForgetFacts(ids(facts)) }, func(got []app.Fact, err error) {
		if err != nil {
			kit.Fail(p.c, "遗忘失败", err)
			return
		}
		p.chosen.Clear()
		p.cursor.Set("")
		p.pendingSelect = next
		p.m.Reload()
		title := "已移入回收站"
		if len(got) > 1 {
			title = fmt.Sprintf("已把 %d 条移入回收站", len(got))
		}
		gone := ids(got)
		p.c.AddToast(ui.Toast{Title: title, Type: "success", Action: "撤销", OnAction: func() { p.restore(gone, false) }})
	})
}

// restore brings forgotten facts back; jump shows the first in 全部记忆.
func (p *page) restore(idList []string, jump bool) {
	svc := p.m.Svc
	kit.Async(p.c, func() ([]app.Fact, error) { return svc.RestoreFacts(idList) }, func(got []app.Fact, err error) {
		if err != nil {
			text, _, dup := editError(err)
			if dup != "" {
				p.c.AddToast(ui.Toast{Title: "恢复失败", Description: text, Type: "error", Action: "打开那条",
					OnAction: func() { p.m.Navigate(model.Target{Page: model.PageMemories, Item: dup}) }})
				return
			}
			kit.Fail(p.c, "恢复失败", fmt.Errorf("%s", text))
			return
		}
		p.chosen.Clear()
		p.m.Reload()
		if jump && len(got) > 0 {
			p.m.Navigate(model.Target{Page: model.PageMemories, View: viewAll, Item: got[0].ID})
		}
		kit.Done(p.c, fmt.Sprintf("已恢复 %d 条", len(got)))
	})
}

// recategorize moves facts to category (in place).
func (p *page) recategorize(facts []app.Fact, category string) {
	p.editMany(facts, func(f app.Fact) (app.FactEdit, bool) {
		if f.Category == category {
			return app.FactEdit{}, false
		}
		return app.FactEdit{Category: &category}, true
	}, "已改为"+CategoryName(category))
}

// moveTo moves facts to another scope (each becomes a new version of itself there).
func (p *page) moveTo(facts []app.Fact, key string) {
	p.editMany(facts, func(f app.Fact) (app.FactEdit, bool) {
		if scopeOf(f) == key {
			return app.FactEdit{}, false
		}
		return app.FactEdit{ProjectKey: &key}, true
	}, "已移到"+p.m.ScopeName(key))
}

func (p *page) editMany(facts []app.Fact, edit func(app.Fact) (app.FactEdit, bool), done string) {
	svc := p.m.Svc
	type result struct {
		n    int
		last app.Fact
		err  error
	}
	kit.Async(p.c, func() (result, error) {
		var r result
		for _, f := range facts {
			e, ok := edit(f)
			if !ok {
				continue
			}
			nf, err := svc.EditFact(f.ID, e)
			if err != nil {
				r.err = err
				continue
			}
			r.n++
			r.last = nf
		}
		return r, nil
	}, func(r result, _ error) {
		if r.n == 1 && len(facts) == 1 {
			p.pendingSelect = factKey(r.last.ID)
			p.cursor.Set(factKey(r.last.ID))
		}
		p.m.Reload()
		if r.err != nil {
			text, _, _ := editError(r.err)
			kit.Fail(p.c, fmt.Sprintf("%d 条没有改成", len(facts)-r.n), fmt.Errorf("%s", text))
			return
		}
		if r.n > 0 {
			kit.Done(p.c, done)
		}
	})
}

// factMenu fills a context menu acting on facts (the rows chosen, or the one under the pointer).
func (p *page) factMenu(mn *ui.Menu, facts []app.Fact) {
	if len(facts) == 0 {
		return
	}
	n := ""
	if len(facts) > 1 {
		n = fmt.Sprintf("（%d 条）", len(facts))
	}
	if facts[0].Status == app.StatusDeleted {
		mn.Item("恢复" + n).OnClick(func() { p.restore(ids(facts), len(facts) == 1) })
		mn.Item("复制正文").OnClick(func() { p.c.WriteClipboard(joinContent(facts)) })
		return
	}
	mn.Item("复核续期" + n).OnClick(func() { p.verify(facts) })
	mn.Item("复制正文").OnClick(func() { p.c.WriteClipboard(joinContent(facts)) })
	if len(facts) == 1 {
		mn.Item("复制短 ID").OnClick(func() { p.c.WriteClipboard(facts[0].ID) })
	}
	mn.Submenu("改分类"+n, func(sub *ui.Menu) {
		for _, c := range app.Categories {
			sub.Item(CategoryName(c)).Radio(len(facts) == 1 && facts[0].Category == c).OnClick(func() { p.recategorize(facts, c) })
		}
	})
	mn.Submenu("移动到"+n, func(sub *ui.Menu) { p.ownerItems(sub, facts) })
	mn.Separator()
	mn.Item("遗忘…" + n).Danger().OnClick(func() { p.askForget(facts) })
}

// ownerItems lists the scopes facts can move to.
func (p *page) ownerItems(mn *ui.Menu, facts []app.Fact) {
	cur := ""
	if len(facts) == 1 {
		cur = scopeOf(facts[0])
	}
	mn.Item("全局").Radio(cur == app.GlobalKey).OnClick(func() { p.moveTo(facts, app.GlobalKey) })
	for _, pr := range p.m.Projects.Peek() {
		if pr.Status != app.ProjectActive {
			continue
		}
		mn.Item(pr.Name).Radio(cur == pr.Key).Subtitle(pr.Realm).OnClick(func() { p.moveTo(facts, pr.Key) })
	}
}

func joinContent(facts []app.Fact) string {
	out := ""
	for i, f := range facts {
		if i > 0 {
			out += "\n"
		}
		out += f.Content
	}
	return out
}

// forgetDialog confirms forgetting.
func (p *page) forgetDialog() {
	p.forget = &forgetState{open: ui.NewSignal(false)}
	days := p.m.Svc.Config().Sync.TombstoneDays
	kit.Confirm(p.forget.open, kit.ConfirmOptions{
		Title:        "移入回收站？",
		Text:         fmt.Sprintf("移入后不再参与召回和开场注入；%d 天内整理不会把同样的内容写回来，期间可以恢复。", days),
		ConfirmLabel: "移入回收站",
		Destructive:  true,
		Body: func() {
			facts := p.forget.facts
			ui.Column().Style(kit.Well, s.Gap(4)).Children(func() {
				for i, f := range facts {
					if i == 3 {
						ui.Text(fmt.Sprintf("…还有 %d 条", len(facts)-3)).Style(kit.Faint)
						break
					}
					ui.Text(f.Content).Style(kit.Body, s.MaxLines(3))
				}
			})
		},
		OnConfirm: func() { p.doForget(p.forget.facts) },
	})
}
