package memories

import (
	"context"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

const nativePassageSize = 1800

var nativeReadingWidth = s.Of(s.Width(s.Fill), s.MinWidth(0), s.MaxWidth(800))
var nativeTool = kit.ButtonOptions{Small: true, Variant: kit.Ghost}

type nativePassage struct {
	at, next int
	text     string
}

// A reader owns at most three adjacent passages. Its bookmark is metadata
// only. Each seek, extension and document lookup checks the same version.
type nativeDocument struct {
	*sharedScope
	grant        app.SharedGrant
	item         app.SharedNativeItem
	pos          *nativePosition
	close        func()
	libraryQuery string
	hit          int

	raw, details, outline    *ui.Signal[bool]
	readBusy, finding, stale *ui.Signal[bool]
	within                   *ui.Signal[string]
	matches                  *ui.Signal[[]int32]
	match                    *ui.Signal[int]
	pages                    *ui.Signal[[]nativePassage]
	current                  *ui.Signal[nativePassage]
	seek, lookup, copying    context.CancelFunc
}

func (w *sharedScope) nativeReader(grant app.SharedGrant, item app.SharedNativeItem, enabled bool, pos *nativePosition, closeReader func()) {
	start, version := item.CharOffset, item.Version
	restoring := pos != nil && pos.ref == item.Ref && pos.version != "" && (version == "" || pos.version == version)
	if restoring {
		start, version = pos.charOffset, pos.version
	}
	term, preferMemory := "", false
	if w.nativeUI != nil {
		term = w.nativeUI.query.Peek()
		preferMemory = !restoring && w.nativeUI.kind.Peek() == "memory" && start == 0
	} else if w.tab.Peek() == sharedFind && w.searchPosition != nil {
		term = w.findState.Query
	}
	d := &nativeDocument{sharedScope: w, grant: grant, item: item, pos: pos, hit: item.CharOffset, close: closeReader, libraryQuery: strings.TrimSpace(term),
		raw: ui.NewSignal(false), details: ui.NewSignal(false), outline: ui.NewSignal(false),
		readBusy: ui.NewSignal(false), finding: ui.NewSignal(false), stale: ui.NewSignal(false),
		within: ui.NewSignal(""), matches: ui.NewSignalFunc([]int32(nil), nil), match: ui.NewSignal(-1)}
	if closeReader != nil {
		back := &nativeReaderBack{close: d.dismiss}
		w.reader = back
		ui.OnCleanup(func() {
			if w.reader == back {
				w.reader = nil
			}
		})
	}
	ui.OnCleanup(func() { d.stop() })
	type firstRead struct {
		doc app.SharedNativeDetail
		at  int
	}
	sharedLoad(nil, func(ctx context.Context, _ int) (firstRead, error) {
		doc, err := d.read(ctx, start, nativePassageSize, version)
		at := start
		if err == nil && preferMemory && doc.HasMemory && doc.Kind == "summary" && doc.MemoryOffset > 0 {
			at = doc.MemoryOffset
			doc, err = d.read(ctx, at, nativePassageSize, doc.Version)
		}
		return firstRead{doc, at}, err
	}, func(initial firstRead) {
		doc := initial.doc
		d.item = doc.Item
		lead := nativePassage{initial.at, doc.NextChar, doc.Body}
		d.pages = ui.NewSignalFunc([]nativePassage{lead}, nil)
		d.current = ui.NewSignal(lead)
		d.bookmarkPassage(lead, restoring)
		ui.Show(d.stale.Get, func() {
			kit.EmptyState("RefreshCw", "来源已变化，请刷新后重新查看", func() {
				kit.Button("刷新来源", w.reload, nativeTool)
				if closeReader != nil {
					kit.Button("返回列表", closeReader, nativeTool)
				}
			})
		}, func() {
			d.header(doc)
			ui.Show(func() bool { return len(d.pages.Get()) > 0 }, func() {
				d.body()
				d.footer()
				w.nativeActions(grant, doc, enabled)
			}, func() { kit.Loading() })
		})
	})
}

func (d *nativeDocument) stop() {
	if d.seek != nil {
		d.seek()
	}
	if d.copying != nil {
		d.copying()
	}
	if d.lookup != nil {
		d.lookup()
	}
}

func (d *nativeDocument) invalidate() {
	d.stop()
	d.stale.Set(true)
	d.pages.Set(nil)
	d.current.Set(nativePassage{})
	d.matches.Set(nil)
	d.outline.Set(false)
	d.details.Set(false)
	if b := d.nativeUI; b != nil && b.selected.Peek() == d.item.Ref {
		if b.cancel != nil {
			b.cancel()
		}
		b.loading.Set(false)
		b.problem.Set("来源已变化，请刷新后重新查看")
		b.counts.Set(nil)
		b.result.Set(app.SharedNativePage{})
		b.pos.ref = ""
		b.selected.Set("")
		b.full.Set(false)
	}
}

func (d *nativeDocument) read(ctx context.Context, at, chars int, version string) (app.SharedNativeDetail, error) {
	g := d.grant
	doc, err := d.api.NativeRead(ctx, app.SharedReadInput{Grant: g.ID, Ref: d.item.Ref, CharOffset: at, Chars: chars})
	if err != nil {
		return app.SharedNativeDetail{}, err
	}
	if doc.Grant != g.ID || doc.Ref != d.item.Ref || doc.Agent != g.Agent || doc.ProjectKey != g.ProjectKey || version != "" && version != doc.Version {
		return app.SharedNativeDetail{}, fmt.Errorf("来源已变化，请刷新后重新查看")
	}
	return doc, nil
}

func (d *nativeDocument) dismiss() {
	if d.within.Peek() != "" {
		d.within.Set("")
		return
	}
	if d.nativeUI != nil && d.nativeUI.full.Peek() {
		d.nativeUI.full.Set(false)
		return
	}
	if d.close != nil {
		d.close()
	}
}

func (d *nativeDocument) header(doc app.SharedNativeDetail) {
	d.sourceDialog()
	d.outlineDialog()
	ui.Column().Style(s.Width(s.Fill), s.Padding(10, 16), s.Align(s.Center), s.Gap(7), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Line)).Children(func() {
		ui.Row().Style(nativeReadingWidth, kit.Line, s.Gap(3)).Children(func() {
			ui.Text(doc.Title).Style(kit.HeadTitle, kit.Fill, kit.OneLine).Selectable().TooltipTruncated()
			d.nativeSessionButton(d.grant, doc)
			kit.IconButton("ListTree", "文档目录", func() { d.outline.Set(true) }, nativeTool)
			kit.IconButton("Info", "来源详情", func() { d.details.Set(true) }, nativeTool)
			kit.IconButton("FileText", "切换原文与排版", func() { d.raw.Set(!d.raw.Peek()) }, nativeTool).Checked(d.raw.Get).Style(s.When(d.raw.Get, s.Background(theme.Selected)))
			if p := d.nativeUI; p != nil {
				ui.Show(p.full.Get, func() {
					kit.IconButton("Minimize2", "退出全屏", func() { p.full.Set(false) }, nativeTool)
				}, func() {
					kit.IconButton("Maximize2", "全屏阅读", func() { p.full.Set(true) }, nativeTool)
				})
			}
			if d.close != nil {
				kit.IconButton("X", "关闭原文", func() {
					if d.nativeUI != nil {
						d.nativeUI.full.Set(false)
					}
					d.close()
				}, nativeTool)
			}
		})
		ui.Row().Style(nativeReadingWidth, kit.Line, s.Gap(6)).Children(func() {
			kit.ClientIcon(d.grant.Agent, 14)
			kind := nativeKind(doc.Kind)
			if doc.HasMemory && doc.Kind == "summary" {
				kind = "客户端记忆与摘要"
			}
			ui.Text(d.grantName(d.grant)+" · "+kind).Style(kit.Small, kit.OneLine, kit.Fill).Tooltip(d.grant.Path)
			ui.Text(sharedTime(doc.UpdatedAt)).Style(kit.Small, kit.NoWrap)
		})
		d.findBar()
	})
}

func (d *nativeDocument) sourceDialog() {
	g := d.grant
	kit.Dialog(d.details, kit.DialogOptions{Title: "来源详情", Width: 500, Dismissable: true, Body: func() {
		kit.ClientMeta(g.Agent, d.grantName(g))
		sharedBlock("原始标题", d.item.Title)
		source := "手动添加"
		if app.AutomaticNativeSource(g) {
			source = "自动识别"
		}
		if g.ProjectKey == "" {
			source += " · 全局来源"
		} else {
			source += " · 所属项目 " + d.projectName(g.ProjectKey)
		}
		sharedBlock("来源归属", source)
		sharedBlock("来源位置", g.Path)
		if d.item.Version != "" {
			ui.Text("内容标识 · " + shortShared(d.item.Version, 18)).Style(kit.Small).Tooltip(d.item.Version)
		}
		if stamp := sharedTime(d.item.UpdatedAt); stamp != "" {
			sharedBlock("更新时间", stamp)
		}
		if g.ProjectKey != "" && g.ProjectKey != d.key {
			ui.Text("跨项目仅可阅读，请切换到所属项目后操作。").Style(kit.Small)
		} else if !d.item.CanEdit {
			ui.Text("此原件仅可阅读。").Style(kit.Small)
		}
	}, Footer: func() {
		kit.Button("复制来源位置", func() { d.c.WriteClipboard(g.Path); kit.Note(d.c, "已复制来源位置") }, nativeTool)
		d.nativeCitation(g, d.item)
		kit.Button("完成", func() { d.details.Set(false) }, nativeTool)
	}})
}
