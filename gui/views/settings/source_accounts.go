package settings

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

func hasDirectory(cfg app.Config, host string) bool {
	return cfg.Collector.Roots[host] != "" || len(cfg.Collector.ExtraRoots[host]) > 0
}

func (l *sourceList) extraChanged(host string) bool {
	key := "collector.extra_roots." + host
	return l.texts[key] != nil && l.texts[key].Get() != l.base.Get()[key]
}

func (l *sourceList) hasExtraDraft(host string) bool {
	v := l.texts["collector.extra_roots."+host]
	return v != nil && v.Get() != ""
}

// Only the picker and configValues produce this value. Paths stay separate
// even when a folder name contains a comma, quote or list separator.
func extraDirs(raw string) []string {
	var paths []string
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &paths)
	}
	return paths
}

func (l *sourceList) extraEditor(d app.SourceSpec, primary *ui.Signal[string]) {
	draft := l.texts["collector.extra_roots."+d.ID]
	ui.Row().Style(kit.Line).Children(func() {
		ui.Text("其他账号可单独添加。清空主目录不影响下方的账号目录。").Style(kit.Small, kit.Fill)
		kit.Button("添加账号目录", func() {
			path, err := pickSourceDir(d.Name)
			if err != nil {
				kit.Fail(l.c, "选择目录失败", err)
				return
			}
			if path == "" {
				return
			}
			paths := extraDirs(draft.Peek())
			key := app.SourceGrantID(d.ID, path)
			if key == app.SourceGrantID(d.ID, strings.TrimSpace(primary.Peek())) ||
				slices.ContainsFunc(paths, func(p string) bool { return key == app.SourceGrantID(d.ID, p) }) {
				kit.Note(l.c, "此目录已在列表中")
				return
			}
			draft.Set(app.ExtraRootsValue(append(paths, path)))
		}, kit.ButtonOptions{Small: true}).Label("添加 " + d.Name + " 账号目录").
			Disabled(func() bool { return len(extraDirs(draft.Get())) >= app.MaxExtraRoots })
	})
	ui.Dynamic(func() {
		dirs := extraDirs(draft.Get())
		if len(dirs) == 0 {
			return
		}
		status := l.m.SyncStatus.Get().SourceDirectories
		saved := l.m.Config.Get().Collector
		if path := strings.TrimSpace(primary.Get()); path != "" && saved.Roots[d.ID] == path {
			if primaryStatus, ok := status[d.ID]; ok {
				name, _ := sourceState(primaryStatus.State)
				ui.Text(fmt.Sprintf("主目录 · %s · %d 个文件", name, primaryStatus.Files)).Style(kit.Small)
			}
		}
		ui.ScrollView().Label(d.Name+" 其他账号目录").Style(s.MaxHeight(144), s.Gap(4)).Children(func() {
			for i, dir := range dirs {
				ui.Row().Style(kit.Line, s.NoShrink(true)).Children(func() {
					ui.Text(dir).Style(kit.Small, kit.Fill, kit.OneLine).Tooltip(dir)
					if part, ok := status[app.SourceGrantID(d.ID, dir)]; ok {
						name, tone := sourceState(part.State)
						kit.Tag(name, tone)
						ui.Text(fmt.Sprintf("%d 个文件", part.Files)).Style(kit.Small, kit.NoWrap)
					} else if !slices.Contains(saved.ExtraRoots[d.ID], dir) {
						kit.Tag("待保存", theme.Info)
					}
					kit.Button("移除", func() {
						draft.Set(app.ExtraRootsValue(slices.Delete(slices.Clone(dirs), i, i+1)))
					}, kit.ButtonOptions{Small: true, Variant: kit.Ghost}).Label(fmt.Sprintf("移除 %s 账号目录 %d", d.Name, i+1)).
						Tooltip("保存后停止读取此目录，不删除原始会话")
				})
			}
		})
	})
}
