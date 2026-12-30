package history

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/pkg/app"
)

// Keep a small overlapping window of messages. List retains the visible
// message by its database ID when rows ahead of it are inserted or dropped.
const readerWindow = 3 * messageLimit

type turnRow struct {
	msg     app.HistoryMessage
	focused bool
	ordinal int
}

func (p *page) reader() {
	scroll := p.scroll
	rows := func() []turnRow {
		text, prompts := p.text.Get(), p.prompts.Get()
		out := make([]turnRow, len(text.Messages))
		for i, m := range text.Messages {
			out[i] = turnRow{msg: m, focused: m.ID == p.focusID}
			if prompts {
				out[i].ordinal = text.Offset + i + 1
			}
		}
		return out
	}
	ui.Column().Style(kit.Fill, s.Width(s.Fill)).OnScroll(func(e ui.ScrollEvent) bool {
		// At an exact boundary there may be no scroll delta for Watch.
		if e.DY < 0 && ui.Untrack(scroll.Y) <= 0 {
			return p.extend(-1)
		}
		if e.DY > 0 && ui.Untrack(scroll.Y) >= ui.Untrack(scroll.MaxY) {
			return p.extend(1)
		}
		return false
	}).Children(func() {
		list := ui.List(rows, func(r turnRow) int64 { return r.msg.ID }, func(r turnRow, _ ui.ListRow) { p.turn(r) }).
			EstimatedRowHeight(108).Overscan(2).RowStyle(s.Of(s.Padding(9, 18), s.Radius(0)))
		p.visibleRows = list.Visible
		ui.OnCleanup(func() { p.visibleRows = nil })
		list.Style(kit.Fill, s.Width(s.Fill)).Label("会话正文").TrackScroll(scroll).Selectable().CopyData(markdown.CopyData)
		ui.Effect(func() {
			msgs := p.text.Get().Messages
			if p.landID != 0 {
				for i, m := range msgs {
					if m.ID == p.landID {
						list.ScrollTo(i, s.Start)
						break
					}
				}
				p.landID = 0
			}
		})
	})
	// A wheel jump can measure new rows in the same frame, changing
	// MaxY and Y together. Only skip the initial layout and explicit seeks.
	type viewport struct{ y, end float32 }
	ui.Watch(func() viewport { return viewport{scroll.Y(), scroll.MaxY()} }, func(now, prev viewport) {
		reset := p.resetScroll
		p.resetScroll = false
		if prev.end == 0 || reset {
			return
		}
		if now.y < prev.y && now.y < 240 {
			p.extend(-1)
		}
		if now.y > prev.y && now.end-now.y < 240 {
			p.extend(1)
		}
	})
	p.contextBar()
}

func (p *page) extend(dir int) bool {
	if p.reading.Peek() || !p.active() {
		return false
	}
	t := p.text.Peek()
	start, end := t.Offset, t.Offset+len(t.Messages)
	if dir < 0 && start > 0 {
		start = max(0, start-messageLimit)
		end = min(end, start+readerWindow)
	} else if dir > 0 && end < t.Total {
		end = min(t.Total, end+messageLimit)
		start = max(start, end-readerWindow)
	} else {
		return false
	}
	p.read(0, position{offset: start, limit: end - start, keep: true, focus: p.focusID}, 0, false)
	return true
}

// A prepend can bring an earlier match into view. The counter and the
// previous/next buttons still refer to the user's target.
func focusMatch(t *app.Transcript, id int64) int64 {
	var first int64
	for i, m := range t.Messages {
		if !m.Match {
			continue
		}
		if first == 0 {
			first = m.ID
		}
		if m.ID == id && id != first {
			for _, prev := range t.Messages[:i] {
				if prev.Match {
					t.HitIndex++
					t.PrevHit = prev.ID
				}
			}
			t.NextHit = t.AfterHit
			for _, next := range t.Messages[i+1:] {
				if next.Match {
					t.NextHit = next.ID
					break
				}
			}
			return id
		}
	}
	return first
}

func (p *page) contextBar() {
	ui.Show(func() bool { return p.text.Get().Total > 0 }, func() {
		first := func() bool { return p.reading.Get() || p.text.Get().Offset == 0 }
		last := func() bool { t := p.text.Get(); return p.reading.Get() || t.Offset+len(t.Messages) >= t.Total }
		ui.Row().Style(footer).Children(func() {
			kit.IconButton("ChevronUp", "会话开头", func() { p.read(0, position{}, 0, false) }, small).Disabled(p.reading.Get)
			kit.LinkButton("", "上文", func() { p.read(0, position{offset: max(0, p.text.Peek().Offset-messageLimit)}, 0, false) }).Disabled(first)
			ui.Text(func() string {
				t := p.text.Get()
				return fmt.Sprintf("%d–%d / %d", t.Offset+1, t.Offset+len(t.Messages), t.Total)
			}).Style(kit.Meta, kit.OneLine, kit.Fill, s.TextAlign(s.Center))
			kit.LinkButton("", "下文", func() {
				t := p.text.Peek()
				p.read(0, position{offset: t.Offset + len(t.Messages)}, 0, false)
			}).Disabled(last)
			kit.IconButton("ChevronDown", "会话末尾", func() { p.read(0, latest(p.text.Peek().Total), 0, false) }, small).Disabled(p.reading.Get)
		})
	})
}
