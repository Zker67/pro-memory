package history

import (
	"context"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/pkg/app"
)

type relationNav struct {
	items                    *ui.Signal[[]app.HistoryRelation]
	load, jump               task
	trail                    []relationVisit
	next                     *location
	restoring, returnPrompts bool
}

type relationVisit struct {
	origin location
	source app.HistoryThread
	link   app.HistoryRelation
}

func (n *relationNav) stop() {
	n.load.stop()
	n.jump.stop()
}

func (p *page) resetRelations() {
	n := &p.relations
	n.stop()
	n.items.Set(nil)
	n.trail, n.next = nil, nil
	n.restoring, n.returnPrompts = false, false
}

// Only a deliberate relation jump carries a breadcrumb to the new reader.
// A click in the normal list starts its own navigation history.
func (p *page) enterRelation(t app.HistoryThread) string {
	n := &p.relations
	next, trail := n.next, n.trail
	p.resetRelations()
	query := strings.TrimSpace(p.query.Peek())
	if t.Session != "" {
		if next != nil && next.host == t.Host && next.session == t.Session {
			n.trail = trail
			query = next.query
			p.prompts.Set(next.prompts)
			n.restoring = p.within.Peek() != query
		}
		p.loadRelations(t)
	}
	return query
}

func (p *page) loadRelations(t app.HistoryThread) {
	n := &p.relations
	run(&n.load, p.c, 100*time.Millisecond, func(ctx context.Context) ([]app.HistoryRelation, error) {
		return p.m.Svc.HistoryRelations(ctx, t)
	}, func(links []app.HistoryRelation, err error) {
		if err != nil {
			links = nil
		}
		n.items.Set(links)
	})
}

func (p *page) followRelation(link app.HistoryRelation) {
	t := p.selected.Peek()
	n := &p.relations
	run(&n.jump, p.c, 0, func(ctx context.Context) (app.HistoryThread, error) {
		return p.m.Svc.ResolveHistoryRelation(ctx, t, link)
	}, func(target app.HistoryThread, err error) {
		if p.selected.Peek() != t || !p.active() {
			return
		}
		if err != nil {
			n.items.Set(nil)
			p.loadRelations(t)
			kit.Note(p.c, "关联已变化，无法跳转")
			return
		}
		if link.Anchor > 0 {
			p.seekBranch(link.Anchor)
			return
		}
		// Use the current list's exact row so its search hit and selection
		// remain intact. A related thread may also be outside this filter.
		for _, candidate := range p.list.Peek().Threads {
			if candidate.Host == target.Host && candidate.Session == target.Session {
				target = candidate
				break
			}
		}
		if size := len(n.trail); size > 0 && n.trail[size-1].origin.session == target.Session {
			from := n.trail[size-1]
			n.trail = n.trail[:size-1]
			n.next = &from.origin
		} else {
			if len(n.trail) >= 16 {
				n.trail = n.trail[1:]
			}
			n.trail = append(n.trail, relationVisit{origin: p.location(t), source: t, link: link})
			n.next = &location{host: target.Host, session: target.Session, project: p.project.Peek(), query: strings.TrimSpace(p.query.Peek())}
		}
		p.selected.Set(target)
	})
}

func (p *page) seekBranch(id int64) {
	pos := p.position()
	p.relations.returnPrompts = p.prompts.Peek()
	if p.prompts.Peek() {
		p.togglePrompts(id)
	} else {
		p.read(id, position{}, 0, false)
	}
	p.branchReturn.Set(pos)
}

func (p *page) returnBranch() {
	pos := p.branchReturn.Peek()
	p.branchReturn.Set(position{offset: -1})
	if p.relations.returnPrompts {
		p.relations.returnPrompts = false
		p.prompts.Set(true)
		p.text.Set(app.Transcript{})
		p.displayed = location{}
	}
	p.read(0, pos, 0, false)
}

func (p *page) relationBar() {
	n := &p.relations
	if n.items == nil {
		return
	}
	ui.Dynamic(func() {
		links := n.items.Get()
		if len(links) == 0 {
			return
		}
		ui.Row().Style(readerWidth, kit.Line, s.Gap(6), s.Wrap(true)).Children(func() {
			var branches, agents []app.HistoryRelation
			for _, link := range links {
				if size := len(n.trail); size > 0 && link.Session == n.trail[size-1].origin.session {
					kit.LinkButton("Undo2", "返回上一会话", func() { p.followRelation(link) }).Tooltip(link.Session)
					continue
				}
				switch {
				case link.Parent:
					label := "原会话"
					if link.Kind == "subagent" {
						label = "父会话"
					}
					kit.LinkButton("ArrowRight", label, func() { p.followRelation(link) }).Tooltip(link.Session)
				case link.Kind == "subagent":
					agents = append(agents, link)
				default:
					branches = append(branches, link)
				}
			}
			p.relationGroup("Split", "分支", branches)
			p.relationGroup("Bot", "子任务", agents)
		})
	})
}

func (p *page) relationGroup(icon, label string, links []app.HistoryRelation) {
	if len(links) == 0 {
		return
	}
	title := func(link app.HistoryRelation) string {
		if link.Anchor != 0 {
			if link.Branch != "" {
				return link.Branch
			}
			return "会话内子任务"
		}
		for _, row := range p.list.Peek().Threads {
			if row.Host == p.selected.Peek().Host && row.Session == link.Session && row.Title != "" {
				return compactLabel(row.Title, 34) + " · " + compactLabel(link.Session, 16)
			}
		}
		return link.Session
	}
	label = fmt.Sprintf("%s %d", label, len(links))
	if len(links) == 1 {
		kit.LinkButton(icon, label, func() { p.followRelation(links[0]) }).Tooltip(title(links[0]))
		return
	}
	kit.LinkButton(icon, label, nil).PopoverMenuButton(func(m *ui.Menu) {
		for _, link := range links {
			m.Item(title(link)).OnClick(func() { p.followRelation(link) })
		}
	})
}

func (p *page) turnRelations(msg app.HistoryMessage, inherited bool) {
	if !inherited && msg.Branch == "" {
		return
	}
	ui.Dynamic(func() {
		var parent, lane app.HistoryRelation
		for _, link := range p.relations.items.Get() {
			if link.Parent && link.Session == msg.Owner {
				parent = link
			}
			if link.Anchor > 0 && link.Branch == msg.Branch {
				lane = link
			}
		}
		if inherited && parent.Parent {
			kit.LinkButton("Undo2", "来自 "+compactLabel(parent.Session, 12), func() { p.followRelation(parent) }).Tooltip("原会话 " + parent.Session)
		}
		if msg.Branch != "" {
			label := "分支 " + compactLabel(msg.Branch, 12)
			if lane.Anchor > 0 {
				kit.LinkButton("Split", label, func() { p.followRelation(lane) }).Tooltip("查看起点 · " + msg.Branch)
			} else {
				ui.Text(label).Style(kit.Small, kit.OneLine).Tooltip("分支 " + msg.Branch)
			}
		}
	})
}
