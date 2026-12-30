// Package history browses the local, sanitized conversation index. A view
// never opens a client's database, changes extraction state or calls a model.
package history

import (
	"context"
	"maps"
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

const (
	threadLimit  = 60
	messageLimit = 16
	searchDelay  = 180 * time.Millisecond
)

type page struct {
	m                                *model.Model
	c                                *ui.Context
	drawer, full, raw, prompts       *ui.Signal[bool]
	visibleRows                      func() (first, last int)
	flash                            *ui.Signal[int64]
	clearFlash                       func()
	actions                          *ui.Signal[app.HistoryActions]
	actionTask, copyTask, nativeTask task
	seek                             *ui.Signal[model.Target]
	jump                             app.HistoryThread
	passage                          struct {
		id     int64
		offset int
	}
	jumpTarget                          model.Target
	toolDialog                          toolSummaryDialog
	relations                           relationNav
	resumeDialog                        resumeDialog
	discover                            *ui.Signal[bool]
	favorites, saving, refreshing       *ui.Signal[bool]
	includeMirrors                      *ui.Signal[bool]
	progress                            *ui.Signal[string]
	refreshCancel                       context.CancelFunc
	flagTask                            task
	clients                             *ui.Memo[clientGroups]
	host, project, archive, query, sort *ui.Signal[string]
	days                                *ui.Signal[int]
	asc                                 *ui.Signal[bool]
	offset                              *ui.Signal[int]
	list                                *ui.Signal[app.HistoryPage]
	selected                            *ui.Signal[app.HistoryThread]
	loading, reading                    *ui.Signal[bool]
	listErr, readErr                    *ui.Signal[bool]
	within                              *ui.Signal[string]
	text                                *ui.Signal[app.Transcript]
	scroll                              *ui.ScrollState
	focusID, landID                     int64
	resetScroll                         bool
	// Reading positions are session-local. Never serialize a path, search or
	// title to preferences. Drop even the offsets when a grant changes.
	places             map[location]position
	displayed          location
	branchReturn       *ui.Signal[position]
	listTask, readTask task
	refreshPending     bool
}

// Cancel both queued debounce timers and an already running SQLite query.
// An older completion may have reached the UI queue just before cancellation.
type task struct {
	cancel context.CancelFunc
	timer  func()
}

func (t *task) stop() {
	if t.timer != nil {
		t.timer()
		t.timer = nil
	}
	if t.cancel != nil {
		t.cancel()
		t.cancel = nil
	}
}

func run[T any](t *task, c *ui.Context, delay time.Duration, work func(context.Context) (T, error), done func(T, error)) {
	t.stop()
	ctx, cancel := context.WithCancel(context.Background())
	t.cancel = cancel
	start := func() {
		t.timer = nil
		kit.Async(c, func() (T, error) { return work(ctx) }, func(v T, err error) {
			if ctx.Err() == nil {
				cancel()
				t.cancel = nil
				done(v, err)
			}
		})
	}
	if delay > 0 {
		t.timer = c.After(delay, start)
	} else {
		start()
	}
}

func View(m *model.Model) {
	p := &page{
		m: m, c: ui.Current(), seek: ui.NewSignal(model.Target{}), drawer: ui.NewSignal(false), full: ui.NewSignal(false), raw: ui.NewSignal(false),
		discover: ui.NewSignal(false), prompts: ui.NewSignal(false), flash: ui.NewSignal(int64(0)),
		actions:   ui.NewSignal(app.HistoryActions{}),
		favorites: ui.NewSignal(false), saving: ui.NewSignal(false), includeMirrors: ui.NewSignal(false),
		refreshing: ui.NewSignal(false), progress: ui.NewSignal(""),
		host: ui.NewSignal(""), project: ui.NewSignal(""), archive: ui.NewSignal(""), query: ui.NewSignal(""),
		sort: ui.NewSignal(""), asc: ui.NewSignal(false), days: ui.NewSignal(0), offset: ui.NewSignal(0),
		list: ui.NewSignalFunc(app.HistoryPage{}, nil), selected: ui.NewSignal(app.HistoryThread{}),
		loading: ui.NewSignal(true), reading: ui.NewSignal(false), listErr: ui.NewSignal(false), readErr: ui.NewSignal(false),
		within: ui.NewSignal(""), text: ui.NewSignalFunc(app.Transcript{}, nil),
		scroll: ui.NewScrollState(), places: make(map[location]position), branchReturn: ui.NewSignal(position{offset: -1}),
	}
	p.clients = ui.NewMemoFunc(p.groupClients, nil)
	p.relations.items = ui.NewSignalFunc([]app.HistoryRelation(nil), nil)
	ui.Show(func() bool { return m.Nav.Get().Page == model.PageHistory && m.Nav.Get().View == "from-native" }, func() {
		ui.Row().Style(kit.Line, s.Padding(6, 14), s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Line)).Children(func() {
			kit.LinkButton("Undo2", "返回原生记忆", func() {
				m.Navigate(model.Target{Page: model.PageMemories, View: "native", Project: m.Nav.Peek().Project})
			})
		})
	})
	// A transcript opened at a specific hit has a way back even when the source becomes unavailable.
	ui.Show(func() bool { return m.Nav.Get().Page == model.PageHistory && m.Nav.Get().View == "from-unified" }, func() {
		ui.Row().Style(kit.Line, s.Padding(6, 14), s.Gap(12), s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Line)).Children(func() {
			kit.LinkButton("Undo2", "返回检索结果", func() {
				if nav := m.Nav.Peek(); nav.Find != nil {
					m.Navigate(model.Target{Page: model.PageMemories, View: "unified", Project: nav.Project, Query: nav.Query, Find: nav.Find})
					return
				}
				m.Navigate(model.Target{Page: model.PageMemories, View: "resume-unified"})
			})
		})
	})
	nav, list := m.Panes().Panes("history")
	kit.Workbench{Label: "历史会话", Nav: p.nav, List: p.listPane, Detail: p.detail,
		NavWidth: nav, ListWidth: list, Fullscreen: p.full, NavDrawer: p.drawer}.View()
	ui.OnCleanup(func() {
		p.listTask.stop()
		p.relations.stop()
		p.readTask.stop()
		p.actionTask.stop()
		p.copyTask.stop()
		p.nativeTask.stop()
		p.stopFlash()
		p.flagTask.stop()
		if p.refreshCancel != nil {
			p.refreshCancel()
		}
	})
	ui.Shortcut(0, ui.KeyEscape, func() {
		if p.active() && !p.drawer.Peek() {
			if p.prompts.Peek() {
				p.togglePrompts(0)
				return
			}
			p.full.Set(false)
		}
	})
	ui.Watch(m.Nav.Get, func(t, _ model.Target) {
		if t.Page != model.PageHistory {
			p.nativeTask.stop()
		}
		if t.Page == model.PageHistory && t.View == "resume-history" && t.Item != "" && app.HistoryReference(p.selected.Peek()) == t.Item {
			// The history page stays mounted. Preserve its query, selection
			// and scroll anchor while the normal visibility refresh runs.
			return
		}
		if t.Page == model.PageHistory && t.Item != "" {
			p.clear()
			p.full.Set(false)
			p.seek.Set(t)
			return
		}
		if t.Page == model.PageHistory && t.Query != "" {
			p.clear()
			p.query.Set(t.Query)
			p.full.Set(false)
		}
	})
	ui.Watch(p.request, p.update)
	ui.Watch(p.selected.Get, p.open)
	p.mountToolSummary()
	p.mountResume()
	ui.Watch(p.within.Get, func(q, old string) {
		if q == old || p.selected.Peek().Session == "" {
			return
		}
		// A new in-session search supersedes an incoming character offset.
		// Otherwise the only match can be outside the quoted fragment.
		if strings.TrimSpace(q) != "" {
			p.passage.id = 0
		}
		if p.displayed.session != "" && p.displayed.query == strings.TrimSpace(old) {
			p.remember()
			// An in-place search reuses the same scroll controller.
			pos := p.places[p.displayed]
			pos.scroll = nil
			p.places[p.displayed] = pos
		}
		p.branchReturn.Set(position{offset: -1})
		if p.relations.restoring || strings.TrimSpace(q) == strings.TrimSpace(p.query.Peek()) {
			p.relations.restoring = false
			p.resume(p.selected.Peek())
			return
		}
		p.read(0, position{}, searchDelay, true)
	})
}

func (p *page) active() bool {
	return p.m.Page.Peek() == model.PageHistory && !p.m.SettingsOpen.Peek() && !p.m.HelpOpen.Peek()
}

type request struct {
	seek      model.Target
	filter    app.HistoryFilter
	days, rev int
	grants    string
	visible   bool
}

// A scope change must invalidate visible and in-flight data immediately,
// including while the page is mounted but another tab is showing.
func (p *page) request() request {
	return request{seek: p.seek.Get(), filter: app.HistoryFilter{
		Host: p.host.Get(), Project: p.project.Get(), Query: strings.TrimSpace(p.query.Get()),
		IncludeMirrors: p.includeMirrors.Get(), Archive: p.archive.Get(), Sort: p.sort.Get(), Asc: p.asc.Get(), Favorites: p.favorites.Get(), Limit: threadLimit,
	}, days: p.days.Get(), rev: p.m.Revision.Get(), grants: p.clients.Get().grants, visible: p.m.Page.Get() == model.PageHistory}
}

func (p *page) clear() {
	alreadyAll := !p.includeMirrors.Peek() && !p.favorites.Peek() && p.host.Peek() == "" && p.project.Peek() == "" && strings.TrimSpace(p.query.Peek()) == "" && p.archive.Peek() == "" && p.days.Peek() == 0
	p.includeMirrors.Set(false)
	p.favorites.Set(false)
	p.host.Set("")
	p.project.Set("")
	p.query.Set("")
	p.archive.Set("")
	p.days.Set(0)
	if alreadyAll && p.offset.Peek() > 0 {
		p.goPage(0)
	}
}

func (p *page) reset() {
	p.resetRelations()
	p.listTask.stop()
	p.readTask.stop()
	p.clearSession()
	p.reading.Set(false)
	p.selected.Set(app.HistoryThread{})
	p.text.Set(app.Transcript{})
	p.list.Set(app.HistoryPage{})
	p.listErr.Set(false)
	p.readErr.Set(false)
	p.full.Set(false)
	p.within.Set("")
	p.refreshPending = false
	p.displayed = location{}
}

func (p *page) update(q, prev request) {
	if q.grants != prev.grants {
		p.jump = app.HistoryThread{}
		p.jumpTarget = model.Target{}
		p.includeMirrors.Set(false)
		p.reset()
		p.flagTask.stop()
		p.saving.Set(false)
		clear(p.places)
		p.host.Set("")
		p.project.Set("")
		p.offset.Set(0)
		if q.filter.Host != "" || q.filter.Project != "" || q.filter.IncludeMirrors {
			return
		}
	}
	if !q.visible || q.grants == "" {
		p.listTask.stop()
		if p.flagTask.cancel == nil {
			p.saving.Set(false)
		}
		p.loading.Set(false)
		return
	}
	if q.seek.Item != "" && q.seek != prev.seek {
		p.resolveJump(q.seek)
		return
	}
	// Changing the order is not a new reading scope. Keep the transcript
	// mounted while the index locates its new page, even in full screen.
	changed := q.days != prev.days || q.filter != prev.filter
	prev.filter.Sort, prev.filter.Asc = q.filter.Sort, q.filter.Asc
	// Expanding only adds rows. Keep the current reader and ask the
	// store to locate it after the total and page boundaries change.
	if q.filter.IncludeMirrors {
		prev.filter.IncludeMirrors = true
	}
	if q.days != prev.days || q.filter != prev.filter {
		p.resetResults(q.filter.Host == prev.filter.Host)
		p.offset.Set(0)
	} else if !changed && p.listTask.cancel != nil {
		// Repeated background writes must not starve a slow full-text query.
		p.refreshPending = true
		return
	}
	var delay time.Duration
	if q.filter.Query != prev.filter.Query {
		delay = searchDelay
	}
	p.load(q, delay)
}

// Counts are scoped to the grants, not the search term. Keep the sidebar
// steady during debounce, but discard project facets on a client change.
func (p *page) resetResults(sameHost bool) {
	old := p.list.Peek()
	p.remember()
	p.reset()
	facets := app.HistoryPage{HostCounts: old.HostCounts, FavoriteCount: old.FavoriteCount}
	if sameHost {
		facets.ProjectCounts, facets.Projects = old.ProjectCounts, old.Projects
		facets.MirrorSources = old.MirrorSources
	}
	p.list.Set(facets)
}

func (p *page) goPage(offset int) {
	p.resetResults(true)
	p.offset.Set(max(0, offset))
	p.load(ui.Untrack(p.request), 0)
}

func (p *page) load(q request, delay time.Duration) {
	p.refreshPending = false
	p.loading.Set(true)
	p.listErr.Set(false)
	f := q.filter
	f.Offset = p.offset.Peek()
	keep := p.selected.Peek()
	f.KeepHost, f.KeepSession = keep.Host, keep.Session
	jump := p.jump
	if jump.Session != "" {
		if f.Host == app.SourceBase(jump.Host) && f.Project == jump.Project {
			f.KeepHost, f.KeepSession = jump.Host, jump.Session
		} else {
			p.jump = app.HistoryThread{}
			jump = p.jump
		}
	}
	if q.days > 0 {
		f.Since = time.Now().AddDate(0, 0, -q.days).Unix()
	}
	var via relationVisit
	if n := len(p.relations.trail); n > 0 {
		via = p.relations.trail[n-1]
	}
	var outside app.HistoryThread
	run(&p.listTask, p.c, delay, func(ctx context.Context) (app.HistoryPage, error) {
		page, err := p.m.Svc.History(ctx, f)
		if err == nil && via.link.Session == keep.Session && keep.Session != "" && !slices.ContainsFunc(page.Threads, func(row app.HistoryThread) bool {
			return row.Host == keep.Host && row.Session == keep.Session
		}) {
			// A background refresh must not pull a related reader back to
			// the first search result. Revalidate even off-list selections.
			outside, _ = p.m.Svc.ResolveHistoryRelation(ctx, via.source, via.link)
		}
		return page, err
	}, func(result app.HistoryPage, err error) {
		p.loading.Set(false)
		if p.flagTask.cancel == nil {
			p.saving.Set(false)
		}
		if err != nil {
			p.reset()
			p.listErr.Set(true)
			return
		}
		if f.IncludeMirrors && !result.MirrorSources {
			// A client filter can leave the pair behind. Do not carry this
			// opt-in silently into the next client or a later grant.
			p.includeMirrors.Set(false)
			return
		}
		prev := p.selected.Peek()
		if prev.Host != keep.Host || prev.Session != keep.Session {
			// The user's later click outranks a seek requested by a refresh.
			p.load(ui.Untrack(p.request), 0)
			return
		}
		if len(result.Threads) == 0 && f.Offset > 0 {
			p.goPage(max(0, (result.Total-1)/threadLimit*threadLimit))
			return
		}
		chosen := outside
		if chosen.Session == "" && len(result.Threads) > 0 {
			chosen = result.Threads[0]
			for _, row := range result.Threads {
				if row.Host == prev.Host && row.Session == prev.Session {
					chosen = row
					break
				}
			}
		}
		if jump.Session != "" {
			p.jump = app.HistoryThread{}
			i := slices.IndexFunc(result.Threads, func(row app.HistoryThread) bool { return app.HistoryReference(row) == p.jumpTarget.Item })
			if i < 0 {
				p.reset()
				p.listErr.Set(true)
				return
			}
			chosen = result.Threads[i]
		}
		p.offset.Set(result.Offset)
		if old := p.list.Peek(); old.MirrorSources != result.MirrorSources || old.Total != result.Total || old.Offset != result.Offset || old.FavoriteCount != result.FavoriteCount ||
			!maps.Equal(old.HostCounts, result.HostCounts) || !maps.Equal(old.ProjectCounts, result.ProjectCounts) ||
			!slices.Equal(old.Threads, result.Threads) || !slices.Equal(old.Projects, result.Projects) {
			p.list.Set(result)
		}
		if chosen == prev && chosen.Session != "" {
			// A new child need not change any of its parent's messages.
			p.loadRelations(chosen)
		}
		p.selected.Set(chosen)
		if p.refreshPending {
			p.load(ui.Untrack(p.request), searchDelay)
		}
	})
}

func (p *page) setFlags(t app.HistoryThread, favorite, pinned bool) {
	if p.saving.Peek() || t.Session == "" {
		return
	}
	p.saving.Set(true)
	run(&p.flagTask, p.c, 0, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, p.m.Svc.SetHistoryFlags(ctx, t, favorite, pinned)
	}, func(_ struct{}, err error) {
		if err != nil {
			p.saving.Set(false)
			kit.Fail(p.c, "会话标记保存失败", err)
			return
		}
		p.load(ui.Untrack(p.request), 0)
	})
}
