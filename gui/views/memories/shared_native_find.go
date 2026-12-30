package memories

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

// Inspection only runs for the selected document and a user-initiated
// operation. The default library query is highlighted in visible text
// without probing the rest of the file.
func (d *nativeDocument) inspect(ctx context.Context, term string) (app.SharedNativeInspection, error) {
	return d.api.NativeInspect(ctx, d.grant.ID, d.item.Ref, d.item.Version, term)
}

func (d *nativeDocument) outlineDialog() {
	kit.Dialog(d.outline, kit.DialogOptions{Title: "文档目录", Dismissable: true, Width: 440, Body: func() {
		ctx, cancel := context.WithCancel(context.Background())
		ui.OnCleanup(cancel)
		data := ui.NewSignal[*app.SharedNativeInspection](nil)
		kit.Async(d.c, func() (app.SharedNativeInspection, error) {
			return d.inspect(ctx, "")
		}, func(result app.SharedNativeInspection, err error) {
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				d.invalidate()
				return
			}
			data.Set(&result)
		})
		ui.DynamicOn(data.Get, func(result *app.SharedNativeInspection) {
			if result == nil {
				kit.Loading()
				return
			}
			ui.Column().Style(s.Gap(4), s.Width(s.Fill)).Children(func() {
				kit.LinkButton("ChevronUp", "文档开头", func() { d.outline.Set(false); d.jump(0) })
				if len(result.Headings) == 0 {
					ui.Text("这篇文档没有 Markdown 标题，可按 Ctrl+F 查找正文。").Style(kit.Small)
				}
				for _, h := range result.Headings {
					label := fmt.Sprintf("%s · 第 %d 字", h.Title, h.Offset+1)
					ui.ButtonBase().Label(label).Style(kit.Line, s.Padding(6, 8, 6, 8+float32(h.Level-1)*12), s.Radius(theme.RadiusMD), s.Hover(s.Background(theme.Hover)), s.Width(s.Fill), s.Cursor(s.CursorPointer)).
						OnClick(func() { d.outline.Set(false); d.jump(h.Offset) }).Children(func() {
						ui.Text(h.Title).Style(kit.Body, kit.Fill, kit.OneLine).TooltipTruncated()
						ui.Text(fmt.Sprintf("第 %d 字", h.Offset+1)).Style(kit.Meta)
					})
				}
				if result.PartialOutline {
					ui.Text("此处列出前 256 个标题，可查找其余正文。").Style(kit.Small)
				}
			})
		})
	}})
}

func (d *nativeDocument) search(term string) {
	if d.lookup != nil {
		d.lookup()
	}
	d.matches.Set(nil)
	d.match.Set(-1)
	d.finding.Set(false)
	if term == "" || utf8.RuneCountInString(term) > 256 {
		return
	}
	d.finding.Set(true)
	ctx, cancel := context.WithCancel(context.Background())
	d.lookup = cancel
	kit.Async(d.c, func() (app.SharedNativeInspection, error) {
		return d.inspect(ctx, term)
	}, func(v app.SharedNativeInspection, err error) {
		if ctx.Err() != nil {
			return
		}
		cancel()
		d.lookup = nil
		d.finding.Set(false)
		if err != nil {
			d.invalidate()
			return
		}
		d.matches.Set(v.Hits)
		if len(v.Hits) > 0 {
			d.visit(0)
		}
	})
}

func (d *nativeDocument) visit(i int) {
	hits := d.matches.Peek()
	if i < 0 || i >= len(hits) {
		return
	}
	d.match.Set(i)
	// Include a little context and always read through a match spanning
	// the previous passage boundary. Offsets are sanitized character counts.
	d.jump(max(0, int(hits[i])-40))
}

func (d *nativeDocument) chapterTabs() {
	if d.item.Kind != "summary" || !d.item.HasMemory || d.item.MemoryOffset <= 0 {
		return
	}
	tab := func(label, title string, offset int) {
		on := func() bool { return (d.current.Get().at >= d.item.MemoryOffset) == (offset > 0) }
		ui.ButtonBase().Label(label).Checked(on).Style(kit.Line, s.NoShrink(true), s.Padding(0, 8), s.Height(24), s.Radius(theme.RadiusMD),
			s.FontSize(theme.TextSM), s.TextColor(theme.InkSoft), s.Cursor(s.CursorPointer), s.Hover(s.TextColor(theme.Ink)),
			s.When(on, s.TextColor(theme.Ink), s.Background(theme.Paper), s.BorderWidth(1), s.BorderColor(theme.LineStrong), s.FontWeight(s.Semibold))).
			OnClick(func() { d.jump(offset) }).Children(func() { ui.Text(title).Style(kit.NoWrap) })
	}
	ui.Row().Style(kit.Line, s.NoShrink(true), s.Background(theme.Rail), s.Padding(2), s.Radius(theme.RadiusMD), s.MarginRight(3)).Children(func() {
		tab("原生记忆段", "记忆", d.item.MemoryOffset)
		tab("会话摘要", "摘要", 0)
	})
}

func (d *nativeDocument) findBar() {
	term := func() string { return strings.TrimSpace(d.within.Get()) }
	var debounce func()
	stopTimer := func() {
		if debounce != nil {
			debounce()
			debounce = nil
		}
	}
	ui.OnCleanup(stopTimer)
	ui.Watch(term, func(q, _ string) {
		stopTimer()
		d.search("")
		if q != "" && utf8.RuneCountInString(q) <= 256 {
			d.finding.Set(true)
			debounce = d.c.After(170*time.Millisecond, func() {
				debounce = nil
				d.search(q)
			})
		}
	})
	ui.Row().Style(nativeReadingWidth, kit.Line, s.Gap(4)).Children(func() {
		d.chapterTabs()
		field := kit.SearchField(d.within).Placeholder("在文档中查找…")
		field.Label("在文档中查找").Style(kit.Fill, s.Height(29))
		field.OnTextKey(func(key ui.TextKey) bool {
			switch key.Key {
			case ui.KeyEscape:
				if d.within.Peek() != "" {
					d.within.Set("")
					return true
				}
			case ui.KeyEnter:
				if debounce != nil {
					stopTimer()
					d.search(strings.TrimSpace(d.within.Peek()))
				} else if key.Mods&ui.Shift != 0 {
					d.visit(d.match.Peek() - 1)
				} else {
					d.visit(d.match.Peek() + 1)
				}
				return true
			}
			return false
		})
		ui.Shortcut(ui.Cmd, ui.KeyF, func() { field.Focus(); field.SetTextSelection(0, len(d.within.Peek())) })
		ui.Show(d.finding.Get, func() { kit.Spinner(13) })
		ui.Show(func() bool { return term() != "" && !d.finding.Get() }, func() {
			ui.Text(func() string {
				q, n := term(), len(d.matches.Get())
				if utf8.RuneCountInString(q) > 256 {
					return "最多 256 字"
				}
				if n == 0 {
					if strings.Contains(strings.ToLower(d.item.Title), strings.ToLower(q)) {
						return "仅标题匹配"
					}
					return "无匹配"
				}
				return fmt.Sprintf("%d / %d", d.match.Get()+1, n)
			}).Style(kit.Meta, kit.NoWrap)
			kit.IconButton("ChevronUp", "上一处匹配", func() { d.visit(d.match.Peek() - 1) }, nativeTool).Disabled(func() bool { return d.match.Get() <= 0 })
			kit.IconButton("ChevronDown", "下一处匹配", func() { d.visit(d.match.Peek() + 1) }, nativeTool).Disabled(func() bool { return d.match.Get()+1 >= len(d.matches.Get()) })
		})
	})
}
