package memories

import (
	"context"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/pkg/app"
)

// These choices survive a trip to history. Body text and access decisions
// live only on the visible, scoped workbench.
type nativeViewState struct {
	key, root, home, scope, agent, filter, discoveryAgent string
	discoveryOffset, generation                           int
	positions                                             map[string]*nativePosition
}

type nativePosition struct {
	search       app.SharedNativeInput
	previous     []int
	ref, version string
	charOffset   int
	readerY      float32
	generation   int
	returnSearch *nativePosition
}

type nativeWorkbench struct {
	*sharedScope
	cfg                                                     app.SharedSettings
	grants                                                  map[string]app.SharedGrant
	clients                                                 []app.MemoryClient
	mode, scope, filter, kind, query, draft, sortBy, source *ui.Signal[string]
	full, drawer, loading, stopped                          *ui.Signal[bool]
	days, revision                                          *ui.Signal[int]
	result                                                  *ui.Signal[app.SharedNativePage]
	problem, selected                                       *ui.Signal[string]
	counts                                                  *ui.Signal[map[string]int]
	pos                                                     *nativePosition
	cancel                                                  context.CancelFunc
	request                                                 app.SharedNativeInput
	restore                                                 bool
	jump                                                    *app.SharedNativeItem
}

const nativeLimit = 40

func (w *sharedScope) newNativeWorkbench(cfg app.SharedSettings, mode, scope *ui.Signal[string]) *nativeWorkbench {
	b := &nativeWorkbench{sharedScope: w, cfg: cfg, mode: mode, scope: scope, grants: map[string]app.SharedGrant{}, clients: app.ListMemoryClients(),
		full: ui.NewSignal(false), drawer: ui.NewSignal(false), loading: ui.NewSignal(false), stopped: ui.NewSignal(false), problem: ui.NewSignal(""),
		filter: ui.NewSignal(w.nativeView.filter), kind: ui.NewSignal("memory"), source: ui.NewSignal(""), query: ui.NewSignal(""), draft: ui.NewSignal(""),
		sortBy: ui.NewSignal(""), days: ui.NewSignal(0), revision: ui.NewSignal(0), selected: ui.NewSignal(""),
		counts: ui.NewSignalFunc[map[string]int](nil, nil), result: ui.NewSignalFunc(app.SharedNativePage{}, nil)}
	w.nativeUI = b
	for _, g := range cfg.Grants {
		b.grants[g.ID] = g
	}
	if t := w.nativeTarget; t != nil {
		b.jump = t
		w.nativeTarget = nil
		w.resumeNative = app.SharedNativeInput{Agent: t.Agent, Grant: t.Grant}
	}
	if w.resumeNative.Grant != "" {
		w.nativeView.positions[w.libraryScope+"/"+w.agent.Peek()] = &nativePosition{search: w.resumeNative}
		if w.resumeNative.ScanOffset > 0 {
			w.nativeView.positions[w.libraryScope+"/"+w.agent.Peek()].previous = []int{0}
		}
	}
	b.activate(w.agent.Peek())
	return b
}

func (b *nativeWorkbench) activate(agent string) {
	b.drawer.Set(false)
	key := b.libraryScope + "/" + agent
	p := b.nativeView.positions[key]
	if p == nil {
		p = &nativePosition{search: app.SharedNativeInput{Agent: agent, Kind: "memory"}}
		b.nativeView.positions[key] = p
	}
	if p.generation != b.nativeView.generation {
		p.version = ""
		p.charOffset = 0
		p.readerY = 0
		p.generation = b.nativeView.generation
	}
	b.pos = p
	b.restore = true
	b.nativeView.agent = agent
	b.agent.Set(agent)
	b.source.Set(p.search.Grant)
	b.kind.Set(p.search.Kind)
	b.sortBy.Set(p.search.Sort)
	b.days.Set(p.search.Days)
	b.query.Set(p.search.Query)
	b.draft.Set(p.search.Query)
	b.full.Set(false)
	b.selected.Set("")
	b.revision.Update(func(i int) int { return i + 1 })
}

func (b *nativeWorkbench) view() {
	ui.OnCleanup(func() {
		b.nativeView.filter = b.filter.Peek()
		if b.cancel != nil {
			b.cancel()
		}
	})
	type request struct {
		rev int
		in  app.SharedNativeInput
	}
	ui.Watch(func() request {
		return request{b.revision.Get(), app.SharedNativeInput{Agent: b.agent.Get(), Grant: b.source.Get(), Query: b.query.Get(), Days: b.days.Get(), Kind: b.kind.Get(), Sort: b.sortBy.Get(), Limit: nativeLimit}}
	}, func(r, _ request) {
		in := r.in
		if b.restore {
			in.ScanOffset = b.pos.search.ScanOffset
			in.AnchorRef = b.pos.ref
			if b.jump != nil {
				in.AnchorRef = b.jump.Ref
			}
			b.restore = false
		} else {
			*b.pos = nativePosition{generation: b.nativeView.generation}
			b.jump = nil
		}
		b.fetch(in, false)
	})
	ui.Watch(b.selected.Get, func(ref, _ string) {
		if ref == "" {
			return
		}
		for _, it := range b.result.Peek().Items {
			if it.Ref != ref {
				continue
			}

			if b.pos.ref != ref || it.Version != "" && b.pos.version != it.Version {
				b.pos.ref, b.pos.version, b.pos.charOffset, b.pos.readerY = ref, it.Version, it.CharOffset, 0
			}
			break
		}
	})
	nav, list := b.m.Panes().Panes("native")
	kit.Workbench{Label: "原生记忆", Nav: b.sidebar, List: b.listPane, Detail: b.detail,
		NavWidth: nav, ListWidth: list, Fullscreen: b.full, NavDrawer: b.drawer}.View()
}

func (b *nativeWorkbench) fetch(in app.SharedNativeInput, appendRows bool) {
	if b.cancel != nil {
		b.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	b.cancel = cancel
	b.problem.Set("")
	b.stopped.Set(false)
	b.loading.Set(true)
	if !appendRows {
		b.request = in
		b.pos.search = in
		b.result.Set(app.SharedNativePage{})
		b.selected.Set("")
		b.full.Set(false)
	}
	api := b.api
	kit.Async(b.c, func() (app.SharedNativePage, error) {
		return api.NativeList(ctx, in)
	}, func(page app.SharedNativePage, err error) {
		if ctx.Err() != nil {
			return
		}
		defer cancel()
		b.loading.Set(false)
		if err != nil {
			b.problem.Set(err.Error())
			b.counts.Set(nil)
			b.pos.ref = ""
			b.jump = nil
			b.result.Set(app.SharedNativePage{})
			b.selected.Set("")
			return
		}
		if !appendRows {
			b.request.Offset = page.StartOffset
			b.request.Revision = ""
			b.request.AnchorRef = ""
			b.pos.search = b.request
		}
		if in.Grant == "" && in.Agent == "" && in.Days == 0 && in.Query == "" && in.Kind == "memory" {
			if page.DiscoveryIncomplete || page.Unavailable > 0 || page.Skipped > 0 || len(page.NativeGaps) > 0 {
				b.counts.Set(nil)
			} else {
				b.counts.Set(page.AgentCounts)
			}
		}
		if in.Grant != "" {
			for i := range page.Items {
				page.Items[i].Grant = in.Grant
			}
		}
		if appendRows {
			prev := b.result.Peek()
			if prev.Total != page.Total || len(page.Items) == 0 || slices.ContainsFunc(prev.Items, func(x app.SharedNativeItem) bool { return x.Ref == page.Items[0].Ref }) {
				b.problem.Set("来源已变化，请刷新列表")
				b.result.Set(app.SharedNativePage{})
				b.selected.Set("")
				return
			}
			page.Items = append(slices.Clone(prev.Items), page.Items...)
		}
		if hit := b.jump; hit != nil && hit.Grant == in.Grant && hit.Agent == in.Agent {
			b.jump = nil
			if _, ok := b.grants[hit.Grant]; ok {
				b.pos.ref = hit.Ref
				b.pos.version = hit.Version
				b.pos.charOffset = hit.CharOffset
			}
		}
		if !appendRows && len(page.Items) == 0 && in.Offset != 0 {
			in.Offset = 0
			b.fetch(in, false)
			return
		}
		b.result.Set(page)
		if !appendRows && b.pos.ref != "" {
			if slices.ContainsFunc(page.Items, func(i app.SharedNativeItem) bool { return i.Ref == b.pos.ref }) {
				b.selected.Set(b.pos.ref)
			} else {
				b.pos.ref = ""
			}
		}
	})
}

func (b *nativeWorkbench) stopLoading() {
	if !b.loading.Peek() {
		return
	}
	if b.cancel != nil {
		b.cancel()
	}
	b.loading.Set(false)
	// A canceled continuation leaves its already validated page in place.
	if len(b.result.Peek().Items) == 0 {
		b.stopped.Set(true)
	}
}

func (b *nativeWorkbench) more() {
	if n := b.result.Peek().NextOffset; n > 0 && !b.loading.Peek() {
		in := b.request
		in.Offset = n
		in.Revision = b.result.Peek().Revision
		b.fetch(in, true)
	}
}

func (b *nativeWorkbench) changeBatch(offset int) {
	in := b.request
	in.Offset, in.ScanOffset = 0, offset
	b.pos.ref = ""
	b.fetch(in, false)
}

func (b *nativeWorkbench) resume(grant string, next int) {
	if b.source.Peek() != grant {
		original := *b.pos
		b.pos.returnSearch = &original
		b.pos.previous = nil
		b.pos.search.Grant = grant
		b.pos.search.ScanOffset = next
		if next > 0 {
			b.pos.previous = []int{0}
		}

		b.pos.ref = ""
		b.restore = true
		b.source.Set(grant)
		return
	}
	b.pos.previous = append(b.pos.previous, b.request.ScanOffset)
	b.changeBatch(next)
}

func (b *nativeWorkbench) clear() {
	b.query.Set("")
	b.draft.Set("")
	b.days.Set(0)
	b.source.Set("")
	b.sortBy.Set("")
	b.kind.Set("memory")
	b.revision.Update(func(i int) int { return i + 1 })
}

func clientFilter(s string) string {
	return strings.Map(func(c rune) rune {
		switch c {
		case ' ', '-', '_', '/':
			return -1
		}
		return c
	}, strings.ToLower(strings.TrimSpace(s)))
}

func nativeKind(kind string) string {
	switch kind {
	case "document":
		return "自选文档"
	case "summary":
		return "平台摘要"
	case "instruction":
		return "指令文件"
	default:
		return "客户端记忆"
	}
}

// Keep the identifying end of the path visible. The full location
// remains available on hover, via copy and in the permissions panel.
func sourceLocation(path string) string {
	dir := filepath.Dir(path)
	parent := filepath.Base(dir)
	if len([]rune(path)) <= 44 || dir == filepath.Dir(dir) {
		return path
	}
	return filepath.Join("…", parent, filepath.Base(path))
}
