package tidy

import (
	"hash/maphash"
	"maps"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/pkg/app"
)

const queueLimit = 200

// A streaming message can be revised in place. Refresh the row and detail
// without retaining a second copy of the transcript in the selection key.
var queueSeed = maphash.MakeSeed()

type queuePage struct {
	view, failure    string
	roots            map[string]string
	loading, limited bool
	caps             []app.PendingCapture
	jobs             []app.SyncJobInfo
	logs             []app.SyncLogEntry
}

func queueRows[T any](load func(int) ([]T, error)) ([]T, bool, error) {
	rows, err := load(queueLimit + 1)
	if err != nil {
		return nil, false, err
	}
	if len(rows) > queueLimit {
		return rows[:queueLimit], true, nil
	}
	return rows, false, nil
}

func (p *page) closeDropPreview() {
	if p.drop != nil {
		p.drop.open.Set(false)
		p.drop.job = app.SyncJobInfo{}
	}
}

// Read only the visible queue. Drop revoked content before starting a fresh
// query, and ignore results arriving after a tab switch or a newer revision.
func (p *page) loadQueue(view string) {
	p.request++
	seq := p.request
	if view == "" {
		p.closeDropPreview()
		p.queue.Set(queuePage{})
		return
	}
	cfg := p.m.Config.Peek()
	var roots map[string]string
	if cfg.Service.Enabled {
		roots = cfg.Collector.ExtractRoots()
	}
	old := p.queue.Peek()
	problem := p.m.SyncStatus.Peek().LoadError
	changed := !maps.Equal(roots, old.roots)
	if changed || problem != "" || view != viewJobs {
		p.closeDropPreview()
	}
	if problem != "" && view != viewLog {
		p.queue.Set(queuePage{view: view, failure: problem})
		return
	}
	if old.view != view || changed || old.failure != "" {
		p.queue.Set(queuePage{view: view, roots: roots, loading: true})
	}
	svc := p.m.Svc
	kit.Async(p.c, func() (queuePage, error) {
		r := queuePage{view: view, roots: roots}
		var err error
		switch view {
		case viewCaptures:
			r.caps, r.limited, err = queueRows(svc.PendingCaptures)
		case viewJobs:
			r.jobs, r.limited, err = queueRows(svc.SyncJobs)
		case viewLog:
			r.logs, r.limited, err = queueRows(svc.SyncLog)
		}
		return r, err
	}, func(r queuePage, err error) {
		if seq != p.request || view != p.view.Peek() || !p.active() {
			return
		}
		if err != nil {
			p.closeDropPreview()
		}
		r.failure = model.HumanError(err)
		p.queue.Set(r)
	})
}

func (p *page) watchQueue() {
	m := p.m
	type queueKey struct {
		view     string
		revision int
	}
	ui.Watch(func() queueKey {
		if m.Page.Get() != model.PageOrganize || modeOf(p.view.Get()) != modeBackground {
			return queueKey{}
		}
		return queueKey{p.view.Get(), m.Revision.Get()}
	}, func(k, _ queueKey) { p.loadQueue(k.view) })
	ui.OnCleanup(func() { p.request++ })
}
