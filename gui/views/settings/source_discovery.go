package settings

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/pkg/app"
)

var (
	suggestedSourceRoots = app.SuggestedSourceRoots
	findLocalSources     = app.FindLocalSources
)

// These paths come from platform conventions. Only the explicit find action
// below probes for files, and neither action persists a grant.
func defaultRoots(host string, draft *ui.Signal[string]) {
	roots := suggestedSourceRoots(host)
	if len(roots) == 0 {
		return
	}
	kit.Button("使用默认目录", func() { draft.Set(roots[0]) }, kit.ButtonOptions{Variant: kit.Ghost, Small: true}).
		Tooltip(roots[0]).Disabled(func() bool { return draft.Get() == roots[0] })
	if len(roots) > 1 {
		kit.IconButton("ChevronDown", "其他默认目录", nil, kit.ButtonOptions{Variant: kit.Ghost, Small: true}).
			PopoverMenuButton(func(menu *ui.Menu) {
				for _, path := range roots {
					menu.Item(path).Radio(draft.Peek() == path).OnClick(func() { draft.Set(path) })
				}
			})
	}
}

func (l *sourceList) findButton(found *ui.Signal[map[string]string]) {
	busy := ui.NewSignal(false)
	kit.Button(func() string {
		if busy.Get() {
			return "正在查找…"
		}
		return "查找本机来源"
	}, func() {
		request, find := l.m.SourceSettings.Peek(), findLocalSources
		busy.Set(true)
		found.Set(nil)
		kit.Async(l.c, func() (map[string]string, error) { return find(l.ctx) }, func(paths map[string]string, err error) {
			if l.ctx.Err() != nil {
				return
			}
			busy.Set(false)
			if request != l.m.SourceSettings.Peek() {
				return
			}
			if err != nil {
				kit.Fail(l.c, "查找本机来源失败", err)
				return
			}
			if paths == nil {
				paths = map[string]string{}
			}
			found.Set(paths)
		})
	}, kit.ButtonOptions{Small: true}).Disabled(busy).
		Tooltip("仅在常见位置查找会话文件，不读取正文。选择目录并保存后才开始采集")
}

func (l *sourceList) suggestions(dirs []app.SourceSpec, found *ui.Signal[map[string]string], selectSource func(string)) {
	ui.Dynamic(func() {
		paths := found.Get()
		if paths == nil {
			return
		}
		cfg := l.m.Config.Get()
		var available []app.SourceSpec
		for _, d := range dirs {
			key := "collector.root." + d.ID
			if paths[d.ID] != "" && !hasDirectory(cfg, d.ID) &&
				l.base.Get()[key] == "" && strings.TrimSpace(l.texts[key].Get()) == "" && !l.hasExtraDraft(d.ID) {
				available = append(available, d)
			}
		}
		ui.Column().Style(kit.Well, s.Gap(6)).Children(func() {
			ui.Row().Style(kit.Line).Children(func() {
				label := fmt.Sprintf("发现 %d 个可添加的来源，保存前不会采集。", len(available))
				if len(available) == 0 {
					label = "没有其他可添加的本机来源"
				}
				ui.Text(label).Style(kit.Small, kit.Fill)
				if len(available) > 1 {
					kit.Button("全部填入", func() {
						for _, d := range available {
							l.texts["collector.root."+d.ID].Set(paths[d.ID])
						}
						kit.Note(l.c, fmt.Sprintf("已填入 %d 个来源，请核对后保存", len(available)))
					}, kit.ButtonOptions{Small: true})
				}
				kit.Button("收起结果", func() { found.Set(nil) }, kit.ButtonOptions{Small: true, Variant: kit.Ghost})
			})
			if len(available) == 0 {
				return
			}
			ui.ScrollView().Label("发现的会话目录").Style(s.MaxHeight(154), s.Gap(6), s.Padding(0, 8, 0, 0)).Children(func() {
				for _, d := range available {
					path := paths[d.ID]
					ui.Row().Style(kit.Line, s.NoShrink(true)).Children(func() {
						kit.ClientIcon(d.ID, 16)
						ui.Text(d.Name).Style(kit.Label, s.Width(132), kit.OneLine).TooltipTruncated()
						ui.Text(path).Style(kit.Small, kit.OneLine, kit.Fill).Tooltip(path)
						kit.Button("填入", func() {
							l.texts["collector.root."+d.ID].Set(path)
							selectSource(d.ID)
						}, kit.ButtonOptions{Small: true}).Label("填入 " + d.Name + " 目录")
					})
				}
			})
		})
	})
}
