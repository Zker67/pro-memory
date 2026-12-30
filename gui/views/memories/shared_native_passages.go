package memories

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

func (d *nativeDocument) position(p nativePassage, restore bool) {
	d.current.Set(p)
	d.bookmarkPassage(p, restore)
}

func (d *nativeDocument) bookmarkPassage(p nativePassage, restore bool) {
	if b := d.pos; b != nil && b.ref == d.item.Ref {
		b.version, b.charOffset = d.item.Version, p.at
		if !restore {
			b.readerY = 0
		}
	}
}

func (d *nativeDocument) jump(at int) {
	d.fetch(at, nativePassageSize, 0)
}

func (d *nativeDocument) extend(dir int) bool {
	pages := d.pages.Peek()
	if d.readBusy.Peek() || d.stale.Peek() || len(pages) == 0 {
		return false
	}
	if dir < 0 && pages[0].at > 0 {
		// A hit or chapter can start at an arbitrary character. Don't
		// overlap the first passage when it is shorter than the window.
		size := min(nativePassageSize, pages[0].at)
		d.fetch(pages[0].at-size, size, -1)
		return true
	}
	if next := pages[len(pages)-1].next; dir > 0 && next > 0 {
		d.fetch(next, nativePassageSize, 1)
		return true
	}
	return false
}

func (d *nativeDocument) fetch(at, size, dir int) {
	if d.stale.Peek() {
		return
	}
	if d.seek != nil {
		d.seek()
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.seek = cancel
	d.readBusy.Set(true)
	if dir == 0 {
		d.pages.Set(nil)
	}
	kit.Async(d.c, func() (app.SharedNativeDetail, error) {
		return d.read(ctx, at, size, d.item.Version)
	}, func(doc app.SharedNativeDetail, err error) {
		if ctx.Err() != nil {
			return
		}
		cancel()
		d.seek = nil
		d.readBusy.Set(false)
		if err != nil {
			d.invalidate()
			return
		}
		p := nativePassage{at, doc.NextChar, doc.Body}
		pages := d.pages.Peek()
		switch dir {
		case -1:
			pages = append([]nativePassage{p}, pages[:min(2, len(pages))]...)
		case 1:
			pages = append(append([]nativePassage{}, pages[max(0, len(pages)-2):]...), p)
		default:
			d.position(p, false)
			pages = []nativePassage{p}
		}
		d.pages.Set(pages)
	})
}

func (d *nativeDocument) body() {
	scroll := ui.NewScrollState()
	var restoreY float32
	if d.pos != nil {
		restoreY = d.pos.readerY
	}
	// The list holds its first visible row in place across insertions on
	// either edge, including a prepend at a search hit.
	ui.Column().Style(kit.Fill, s.Width(s.Fill)).OnScroll(func(e ui.ScrollEvent) bool {
		if e.DY < 0 && ui.Untrack(scroll.Y) <= 0 {
			return d.extend(-1)
		}
		if e.DY > 0 && ui.Untrack(scroll.Y) >= ui.Untrack(scroll.MaxY) {
			return d.extend(1)
		}
		return false
	}).Children(func() {
		rows := map[int]ui.Element{}
		list := ui.List(d.pages.Get, func(p nativePassage) int { return p.at }, func(p nativePassage, r ui.ListRow) {
			rows[p.at] = r.Element()
			ui.OnCleanup(func() { delete(rows, p.at) })
			d.paragraph(p)
		}).EstimatedRowHeight(520).Overscan(2).RowStyle(s.Of(s.Padding(10, 18), s.Radius(0)))
		list.Style(kit.Fill, s.Width(s.Fill)).Label("原生记忆正文").TrackScroll(scroll).Selectable().CopyData(markdown.CopyData)
		type viewport struct{ y, max float32 }
		ui.Watch(func() viewport { return viewport{scroll.Y(), scroll.MaxY()} }, func(v, prev viewport) {
			if restoreY > 0 && v.max > 0 {
				y := restoreY
				restoreY = 0
				scroll.ScrollTo(0, y)
				return
			}
			if len(rows) == 0 || prev.max == 0 {
				return
			}
			top := list.Bounds().Y
			for _, p := range d.pages.Peek() {
				el, ok := rows[p.at]
				if !ok {
					continue
				}
				b := el.Bounds()
				if b.Y+b.H > top+1 {
					d.position(p, true)
					if d.pos != nil && d.pos.ref == d.item.Ref {
						d.pos.readerY = max(0, top-b.Y)
					}
					break
				}
			}
			if v.y < prev.y && v.y < 150 {
				d.extend(-1)
			}
			if v.y > prev.y && v.max-v.y < 150 {
				d.extend(1)
			}
		})
	})
}

func (d *nativeDocument) paragraph(p nativePassage) {
	term := func() string {
		if s := strings.TrimSpace(d.within.Get()); s != "" {
			return s
		}
		return d.libraryQuery
	}
	highlight := &ui.TextHighlight{Terms: func() []string { return []string{term()} }, Current: func() int {
		hits, i := d.matches.Get(), d.match.Get()
		if i < 0 || i >= len(hits) {
			return -1
		}
		at := int(hits[i])
		if at < p.at || at >= p.at+utf8.RuneCountInString(p.text) {
			return -1
		}
		return strings.Count(strings.ToLower(string([]rune(p.text)[:at-p.at])), strings.ToLower(term()))
	}}
	ui.Column().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
		ui.Column().Style(nativeReadingWidth, s.Gap(5)).Children(func() {
			// A fence cut at the boundary would interpret the following
			// code as Markdown, or hide punctuation needed to verify a hit.
			broken := (p.next != 0 || p.at != 0) && (strings.Count(p.text, "```")%2 != 0 || strings.Count(p.text, "~~~")%2 != 0)
			ui.Show(func() bool { return d.raw.Get() || broken }, func() {
				ui.Text(p.text).Style(kit.Body, s.LineHeight(1.65), s.Width(s.Fill)).HighlightText(highlight)
			}, func() {
				markdown.View(p.text, &markdown.Options{PreserveLineBreaks: true, WrapCode: true, ShareSelection: true, OnLink: func(url string) {
					d.checkCopy(p, func() {
						d.c.WriteClipboard(url)
						kit.Note(d.c, "已复制链接")
					})
				}}).HighlightText(highlight)
				ui.Show(func() bool {
					q := term()
					return q != "" && strings.Contains(strings.ToLower(p.text), strings.ToLower(q)) && highlight.Count() == 0
				}, func() {
					kit.LinkButton("FileText", "查看原文中的匹配", func() { d.raw.Set(true) })
				})
			})
		})
	})
}

// The source can disappear while the reader is idle. Check the exact
// passage again before sending any of its content to the system clipboard.
func (d *nativeDocument) checkCopy(p nativePassage, send func()) {
	if d.stale.Peek() || d.copying != nil || p.text == "" {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.copying = cancel
	version := d.item.Version
	kit.Async(d.c, func() (app.SharedNativeDetail, error) {
		return d.read(ctx, p.at, utf8.RuneCountInString(p.text), version)
	}, func(doc app.SharedNativeDetail, err error) {
		if ctx.Err() != nil {
			return
		}
		cancel()
		d.copying = nil
		if err != nil || doc.Body != p.text {
			d.invalidate()
			return
		}
		send()
	})
}

func (d *nativeDocument) footer() {
	ui.Row().Style(kit.Line, s.Padding(6, 12), s.Gap(5), s.NoShrink(true), s.BorderWidth(1, 0, 0, 0), s.BorderColor(theme.Line)).Children(func() {
		ui.Text(func() string {
			at := d.current.Get().at
			if at%nativePassageSize != 0 {
				return fmt.Sprintf("第 %d 字起", at+1)
			}
			return fmt.Sprintf("第 %d 段", at/nativePassageSize+1)
		}).Style(kit.Meta, kit.Fill, kit.OneLine)
		ui.Show(d.readBusy.Get, func() { kit.Spinner(12) })
		ui.Show(func() bool { return d.current.Get().at != d.hit && (d.hit > 0 || d.libraryQuery != "") }, func() {
			kit.Button("回到命中处", func() { d.jump(d.hit) }, nativeTool)
		})
		copied := ui.NewSignal(-1)
		var clear func()
		ui.OnCleanup(func() {
			if clear != nil {
				clear()
			}
			if d.copying != nil {
				d.copying()
				d.copying = nil
			}
		})
		ui.DynamicOn(func() bool { return copied.Get() == d.current.Get().at }, func(confirmed bool) {
			icon := "Copy"
			if confirmed {
				icon = "Check"
			}
			kit.Button("复制本段", func() {
				if clear != nil {
					clear()
				}
				part := d.current.Peek()
				d.checkCopy(part, func() {
					d.c.WriteClipboard(part.text)
					copied.Set(part.at)
					clear = d.c.After(1400*time.Millisecond, func() { copied.Set(-1) })
				})
			}, kit.ButtonOptions{Small: true, Icon: icon, Variant: kit.Ghost})
		})
		ui.Show(func() bool { return d.current.Get().at > 0 }, func() {
			kit.Button("上一段", func() { d.jump(max(0, d.current.Peek().at-nativePassageSize)) }, nativeTool)
		})
		ui.Show(func() bool { return d.current.Get().next > 0 }, func() {
			kit.Button("下一段", func() { d.jump(d.current.Peek().next) }, nativeTool)
		})
	})
}
