package tidy

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
)

// PruneDialog lists, then cleans up, scratch projects and projects whose directory is gone.
func PruneDialog(m *model.Model, open *ui.Signal[bool]) {
	c := ui.Current()
	kit.Dialog(open, kit.DialogOptions{
		Title:       "清理失效项目",
		Description: "临时目录的登记会被删除；目录已不存在但还有记忆的项目只会归档，不删记忆。",
		Width:       560,
		Body: func() {
			actions, err := m.Svc.PruneProjects(true)
			if err != nil {
				ui.Text(err.Error()).Style(kit.Small, s.TextColor(theme.Danger))
				return
			}
			if len(actions) == 0 {
				ui.Text("没有需要清理的项目。").Style(kit.Small)
				return
			}
			for _, a := range actions {
				ui.Row().Style(kit.Line, s.Padding(4, 0)).Children(func() {
					ui.Column().Style(kit.Fill, s.Gap(2)).Children(func() {
						ui.Text(a.Name).Style(s.FontWeight(s.Medium), kit.OneLine)
						ui.Text(a.Root).Style(kit.Meta, kit.OneLine)
					})
					if a.Action == "archive" {
						kit.Chip(fmt.Sprintf("归档（%d 条记忆）", a.ActiveFacts), theme.Warning)
					} else {
						kit.Chip("删除登记", theme.Danger)
					}
				})
			}
		},
		Footer: func() {
			kit.Button("取消", func() { open.Set(false) })
			kit.Button("清理这些项目", func() {
				actions, err := m.Svc.PruneProjects(false)
				open.Set(false)
				if err != nil {
					kit.Fail(c, "清理失败", err)
					return
				}
				m.Reload()
				kit.Done(c, fmt.Sprintf("已清理 %d 个项目", len(actions)))
			}, kit.ButtonOptions{Variant: kit.Danger})
		},
	})
}
