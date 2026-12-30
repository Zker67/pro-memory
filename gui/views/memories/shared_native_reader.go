package memories

import (
	"fmt"
	"path/filepath"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

// Keep the same scroll view when the reader opens and closes. Reopening
// a location always resolves the original reference against the new page.
func (w *sharedScope) nativeRows(page app.SharedNativePage, offset *ui.Signal[int], grants map[string]app.SharedGrant, source string, enabled bool, pos *nativePosition) {
	if len(page.Items) == 0 {
		kit.EmptyState("Search", "没有匹配的记忆", nil)
		sharedPager(offset, page.Total)
		return
	}
	grantFor := func(item app.SharedNativeItem) app.SharedGrant {
		if item.Grant != "" {
			return grants[item.Grant]
		}
		return grants[source]
	}
	initial := slices.IndexFunc(page.Items, func(i app.SharedNativeItem) bool { return pos.ref != "" && i.Ref == pos.ref })
	selected := ui.NewSignal(initial)
	closeReader := func() { pos.ref = ""; selected.Set(-1) }
	size := ui.Current().Size()
	ui.Row().Style(kit.Fill, s.Width(s.Fill), s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(s.Width(func() s.Length {
			if selected.Get() < 0 {
				return s.Fill
			}
			return s.Px(max(238, min(340, size.Get().Width*0.265)))
		}), s.NoShrink(true), s.Background(theme.Rail)).Children(func() {
			ui.ScrollView().Style(kit.Fill, s.Padding(8), s.Gap(4)).Children(func() {
				heading := ""
				for i, item := range page.Items {
					if kind := nativeKind(item.Kind); kind != heading {
						first := heading == ""
						heading = kind
						ui.Row().Style(kit.Line, s.Padding(6, 12, 4)).Children(func() {
							ui.Text(kind).Style(kit.Label, kit.Fill)
							if first {
								ui.Show(func() bool { return selected.Get() < 0 }, func() { ui.Text("选择一条查看详情").Style(kit.Small) })
							}
						})
					}
					g := grantFor(item)
					on := func() bool { return selected.Get() == i }
					choose := func() {
						if pos.ref != item.Ref {
							pos.ref, pos.version, pos.charOffset = item.Ref, item.Version, item.CharOffset
						}
						selected.Set(i)
					}
					// Once the reader opens, keep the compact rows focused on
					// provenance, not a stale excerpt from a previous passage.
					ui.DynamicOn(func() bool { return selected.Get() < 0 }, func(wide bool) {
						meta := sharedTime(item.UpdatedAt)
						if wide && item.Snippet != "" {
							meta = shortShared(item.Snippet, 118)
						}
						if len(grants) > 1 || w.libraryScope != "project" {
							meta = w.projectName(g.ProjectKey) + " · " + filepath.Base(g.Path) + " · " + meta
						}
						sharedRow(item.Title, meta, g.Agent, on, choose)
					})
				}
			})
			sharedPager(offset, page.Total)
		})
		ui.DynamicOn(selected.Get, func(i int) {
			if i < 0 {
				return
			}
			ui.Column().Style(kit.Fill, s.MinWidth(0), s.BorderWidth(0, 0, 0, 1), s.BorderColor(theme.Line)).Children(func() {
				item := page.Items[i]
				g := grantFor(item)
				if g.ID == "" {
					kit.EmptyState("RefreshCw", "来源已变化，请刷新", func() { kit.Button("返回列表", closeReader) })
					return
				}
				w.nativeReader(g, item, enabled, pos, closeReader)
			})
		})
	})
}

// The previous item's cleanup can follow the new reader's mount.
type nativeReaderBack struct{ close func() }

func (w *sharedScope) nativeReader(grant app.SharedGrant, item app.SharedNativeItem, enabled bool, pos *nativePosition, closeReader func()) {
	const size = 1800
	start, version := item.CharOffset, item.Version
	if pos != nil && pos.ref == item.Ref && pos.version != "" && (version == "" || version == pos.version) {
		start, version = pos.charOffset, pos.version
	}
	offset := ui.NewSignal(start)
	header := func(item app.SharedNativeItem) {
		ui.Column().Style(s.Padding(12, 16, 8), s.Gap(4)).Children(func() {
			ui.Row().Style(kit.Line, s.Gap(6)).Children(func() {
				ui.Text(item.Title).Style(kit.Title, kit.Fill, kit.OneLine).TooltipTruncated()
				if closeReader != nil {
					back := &nativeReaderBack{close: closeReader}
					w.reader = back
					ui.OnCleanup(func() {
						if w.reader == back {
							w.reader = nil
						}
					})
					kit.IconButton("X", "关闭原文", closeReader, kit.ButtonOptions{Small: true, Variant: kit.Ghost})
				}
			})
			ui.Text(w.grantName(grant)+" · "+nativeKind(item.Kind)+" · "+sharedTime(item.UpdatedAt)).Style(kit.Small, kit.OneLine).Tooltip(grant.Path)
		})
	}
	if item.Title != "" {
		header(item)
	}
	sharedLoad(func() app.SharedReadInput {
		return app.SharedReadInput{Grant: grant.ID, Ref: item.Ref, CharOffset: offset.Get(), Chars: size}
	}, w.api.NativeRead, func(doc app.SharedNativeDetail) {
		// A reader may have been opened from a search result before a
		// client account or its project binding changed.
		if doc.Grant != grant.ID || doc.Ref != item.Ref || doc.Agent != grant.Agent || doc.ProjectKey != grant.ProjectKey || version != "" && version != doc.Version {
			kit.EmptyState("RefreshCw", "来源已变化，请刷新后重新查看", nil)
			return
		}
		if item.Title == "" {
			header(doc.Item)
		}
		version = doc.Version
		if pos != nil && pos.ref == item.Ref {
			pos.version = version
			pos.charOffset = offset.Peek()
		}
		ui.ScrollView().Style(kit.Fill, s.Padding(8, 20)).Children(func() {
			ui.Text(doc.Body).Style(kit.Body, s.Width(s.Fill)).Selectable()
		})
		ui.Row().Style(kit.Line, s.Padding(8, 12), s.Wrap(true)).Children(func() {
			at := offset.Peek()
			label := fmt.Sprintf("第 %d 段", at/size+1)
			if at%size != 0 {
				label = fmt.Sprintf("第 %d 字起", at+1)
			}
			ui.Text(label).Style(kit.Small, kit.Fill)
			if item.CharOffset > 0 && at != item.CharOffset {
				kit.Button("回到命中处", func() { offset.Set(item.CharOffset) }, kit.ButtonOptions{Small: true, Variant: kit.Ghost})
			}
			kit.Button("复制本段", func() { w.c.WriteClipboard(doc.Body); kit.Note(w.c, "已复制本段") }, kit.ButtonOptions{Small: true, Icon: "Copy", Variant: kit.Ghost})
			if offset.Peek() > 0 {
				kit.Button("上一段", func() { offset.Set(max(0, offset.Peek()-size)) }, kit.ButtonOptions{Small: true})
			}
			if doc.NextChar > offset.Peek() {
				kit.Button("下一段", func() { offset.Set(doc.NextChar) }, kit.ButtonOptions{Small: true})
			}
		})
		w.nativeActions(grant, doc, enabled)
	})
}
