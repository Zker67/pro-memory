package settings

import (
	"path/filepath"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

var pickWorkDir = func() (string, error) { return pickDirectory("选择工作目录") }

type folderRow struct {
	path      string
	mode      *ui.Signal[string]
	recursive *ui.Signal[bool]
}

func newFolderRow(rule app.FolderRule) folderRow {
	return folderRow{rule.Path, ui.NewSignal(rule.Mode), ui.NewSignal(rule.Recursive)}
}

// Keep the draft across tab switches, including edits to a parent's exceptions.
type folderDraft struct {
	m    *model.Model
	base []app.FolderRule
	rows *ui.Signal[[]folderRow]
}

func newFolderDraft(m *model.Model) *folderDraft {
	d := &folderDraft{m: m, rows: ui.NewSignalFunc[[]folderRow](nil, nil)}
	d.reset()
	ui.Watch(m.Revision.Get, func(_, _ int) {
		if slices.Equal(d.values(), d.base) && !slices.Equal(m.Svc.FolderRules(), d.base) {
			d.reset()
		}
	})
	return d
}

func (d *folderDraft) reset() {
	d.base = d.m.Svc.FolderRules()
	rows := make([]folderRow, len(d.base))
	for i, rule := range d.base {
		rows[i] = newFolderRow(rule)
	}
	d.rows.Set(rows)
}

func (d *folderDraft) values() []app.FolderRule {
	rows := d.rows.Peek()
	out := make([]app.FolderRule, len(rows))
	for i, r := range rows {
		out[i] = app.FolderRule{Path: r.path, Mode: r.mode.Peek(), Recursive: r.recursive.Peek()}
	}
	return out
}

func (d *folderDraft) dirty() bool {
	rows := d.rows.Get()
	if len(rows) != len(d.base) {
		return true
	}
	for i, r := range rows {
		if r.path != d.base[i].Path || r.mode.Get() != d.base[i].Mode || r.recursive.Get() != d.base[i].Recursive {
			return true
		}
	}
	return false
}

func (d *folderDraft) view() {
	c := ui.Current()
	card("工作目录规则", func() {
		ui.Text("按会话的工作目录匹配，适用于本机所有客户端。子目录有自己的规则时，优先使用子目录的设置。").Style(kit.Small, s.Width(s.Fill))
		ui.Text("「仅保留历史」允许采集和搜索会话，停止自动提炼、注入和召回。「完全关闭」还会停止采集。「正常使用」沿用全局和客户端设置。").Style(kit.Small, s.Width(s.Fill))
		ui.Row().Style(kit.Line, s.Padding(10, 0)).Children(func() {
			kit.Button("添加目录", func() {
				path, err := pickWorkDir()
				if err != nil {
					kit.Fail(c, "选择工作目录失败", err)
					return
				}
				if path == "" {
					return
				}
				for _, r := range d.rows.Peek() {
					if r.path == path {
						kit.Note(c, "此目录已在列表中")
						return
					}
				}
				row := newFolderRow(app.FolderRule{Path: path, Mode: "history", Recursive: true})
				d.rows.Set(append([]folderRow{row}, d.rows.Peek()...))
			}, kit.ButtonOptions{Icon: "FolderOpen"})
			ui.Column().Style(kit.Fill)
			ui.Show(d.dirty, func() { kit.Tag("待保存", theme.Info) })
			kit.Button("还原", d.reset, kit.ButtonOptions{Variant: kit.Ghost}).Disabled(func() bool { return !d.dirty() })
			kit.Button("保存设置", func() {
				if err := d.m.Svc.SetFolderRulesFrom(d.values(), d.base); err != nil {
					d.m.Reload()
					kit.Fail(c, "保存目录规则失败", err)
					return
				}
				d.m.Reload()
				d.reset()
				kit.Done(c, "目录规则已保存", "已有记忆不会被删除")
			}, kit.ButtonOptions{Variant: kit.Primary}).Disabled(func() bool { return !d.dirty() })
		})
		ui.Dynamic(func() {
			rows := d.rows.Get()
			if len(rows) == 0 {
				ui.Text("未设置目录规则，所有目录沿用全局和客户端设置。").Style(kit.Small, s.Padding(10, 0))
			}
			for i, row := range rows {
				ui.Row().Style(rowStyle, s.Gap(10)).Children(func() {
					ui.Column().Style(labelCol).Children(func() {
						ui.Text(filepath.Base(row.path)).Style(kit.OneLine).Tooltip(row.path)
						ui.Text(row.path).Style(kit.Small, kit.OneLine).Tooltip(row.path)
					})
					ui.SelectNamed(row.mode, []string{"history", "off", "normal"}, func(mode string) string {
						switch mode {
						case "history":
							return "仅保留历史"
						case "off":
							return "完全关闭"
						default:
							return "正常使用"
						}
					}).Label("目录模式 " + row.path).Style(s.Width(144))
					ui.Switch(row.recursive, "包含子目录").Label("包含子目录 " + row.path)
					kit.Button("移除", func() {
						d.rows.Set(slices.Delete(slices.Clone(rows), i, i+1))
					}, kit.ButtonOptions{Variant: kit.Ghost, Small: true}).Label("移除规则 " + row.path)
				})
			}
		})
	})
}
