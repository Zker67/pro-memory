package history

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/pkg/app"
)

type location struct {
	host, session, project, query string
	prompts                       bool
}
type position struct {
	saved         time.Time
	offset, limit int
	y             float32
	focus         int64
	keep          bool
	scroll        *ui.ScrollState
}

func (p *page) remember() {
	if p.displayed.session == "" || len(p.text.Peek().Messages) == 0 {
		return
	}
	if _, seen := p.places[p.displayed]; !seen && len(p.places) >= 128 {
		// Evict a single old entry, never all reading positions at once.
		var oldest location
		for k, pos := range p.places {
			if oldest.session == "" || pos.saved.Before(p.places[oldest].saved) {
				oldest = k
			}
		}
		delete(p.places, oldest)
	}
	p.places[p.displayed] = p.position()
}

func (p *page) position() position {
	t := p.text.Peek()
	return position{saved: time.Now(), offset: t.Offset, limit: len(t.Messages), y: ui.Untrack(p.scroll.Y), scroll: p.scroll, focus: p.focusID}
}

func (p *page) location(t app.HistoryThread) location {
	return location{t.Host, t.Session, p.project.Peek(), strings.TrimSpace(p.within.Peek()), p.prompts.Peek()}
}

func (p *page) open(t, old app.HistoryThread) {
	if t.Session != "" && t.Session == old.Session && t.Host == old.Host {
		// Updating local flags must not disturb a search or an outstanding read.
		old.Favorite, old.Pinned = t.Favorite, t.Pinned
		if old != t {
			p.loadRelations(t)
			p.loadActions(t)
			if p.reading.Peek() && p.location(t) != p.displayed {
				// A refresh arriving during a seek must not cancel the user's search.
				if p.displayed.session == "" {
					p.resume(t)
				} else {
					p.read(0, position{}, 0, true)
				}
				return
			}
			pos := p.position()
			pos.keep = true
			p.read(0, pos, 0, false)
		}
		return
	}
	p.remember()
	p.clearSession()
	query := p.enterRelation(t)
	p.branchReturn.Set(position{offset: -1})
	p.readTask.stop()
	p.text.Set(app.Transcript{})
	p.reading.Set(false)
	p.readErr.Set(false)
	p.displayed = location{}
	p.focusID = 0
	p.passage.id = 0
	if t.Session == "" {
		p.full.Set(false)
		return
	}
	p.loadActions(t)
	if p.within.Peek() != query {
		p.within.Set(query)
		return
	}
	if target := p.jumpTarget; target.Item != "" {
		p.jumpTarget = model.Target{}
		if target.Item == app.HistoryReference(t) && target.MessageID > 0 {
			p.passage.id, p.passage.offset = target.MessageID, target.CharOffset
			p.read(target.MessageID, position{}, 0, false)
			return
		}
	}
	p.resume(t)
}

func latest(count int) position {
	return position{offset: max(0, count-messageLimit), y: math.MaxFloat32}
}

func (p *page) resume(t app.HistoryThread) {
	key := p.location(t)
	if pos, known := p.places[key]; known {
		p.read(0, pos, 0, false)
		return
	}
	var pos position
	if !key.prompts && key.query == "" {
		pos = latest(t.Count)
	}
	p.read(0, pos, 0, true)
}

func (p *page) read(anchor int64, pos position, delay time.Duration, firstMatch bool) {
	t := p.selected.Peek()
	key := p.location(t)
	q := key.query
	if t.Session == "" {
		return
	}
	p.reading.Set(true)
	p.readErr.Set(false)
	read := p.m.Svc.Transcript
	if key.prompts {
		read = p.m.Svc.PromptTranscript
	} else if firstMatch && q != "" && q == strings.TrimSpace(p.query.Peek()) {
		anchor = t.HitID
	}
	limit := max(messageLimit, pos.limit)
	var landID int64
	run(&p.readTask, p.c, delay, func(ctx context.Context) (app.Transcript, error) {
		fetch := func(id int64, offset int) (app.Transcript, error) {
			text, err := read(ctx, t, q, id, offset, limit)
			// A hit near the end can leave a short, non-scrollable tail.
			// Include its lead-in now, then reveal the requested row. Loading
			// the previous window later won't move it to fill blank space.
			if err == nil && id != 0 && text.Offset > 0 && len(text.Messages) < limit {
				landID = id
				return read(ctx, t, q, 0, max(0, text.Total-limit), limit)
			}
			return text, err
		}
		text, err := fetch(anchor, pos.offset)
		if err == nil && text.Total > 0 && len(text.Messages) == 0 {
			return fetch(0, max(0, text.Total-messageLimit))
		}
		if err == nil && firstMatch && q != "" && anchor == 0 && text.Hits > 0 {
			if text.HitIndex == 0 && text.NextHit > 0 {
				return fetch(text.NextHit, 0)
			}
			for i, msg := range text.Messages {
				if msg.Match {
					if i > 0 {
						return fetch(msg.ID, 0)
					}
					break
				}
			}
		}
		return text, err
	}, func(text app.Transcript, err error) {
		p.reading.Set(false)
		if err != nil {
			if errors.Is(err, app.ErrHistoryUnavailable) {
				p.reset()
				p.listErr.Set(true)
				p.loading.Set(false)
				return
			}
			p.text.Set(app.Transcript{})
			p.readErr.Set(true)
			return
		}
		p.displayed = key
		fresh := len(p.text.Peek().Messages) == 0
		if fresh {
			p.scroll = pos.scroll
			if p.scroll == nil {
				p.scroll = ui.NewScrollState()
			}
		}
		p.landID = landID
		if landID != 0 {
			pos.focus = landID
		}
		p.focusID = focusMatch(&text, pos.focus)
		p.resetScroll = !pos.keep && pos.y == 0 && ui.Untrack(p.scroll.Y) > 0
		p.text.Set(text)
		if anchor > 0 && !key.prompts && p.focusID != anchor {
			p.highlight(anchor)
		}
		if landID == 0 && !pos.keep && !(fresh && pos.scroll != nil) {
			p.scroll.ScrollTo(0, pos.y)
		}
	})
}
