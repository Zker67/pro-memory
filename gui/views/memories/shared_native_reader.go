package memories

import (
	"fmt"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type nativeReaderBack struct{ close func() }

func (b *nativeWorkbench) detail() {
	ui.DynamicOn(b.selected.Get, func(ref string) {
		if ref == "" {
			ui.Show(func() bool { return b.loading.Get() && len(b.result.Get().Items) == 0 }, func() {
				kit.Loading()
			}, func() {
				ui.Dynamic(func() {
					p := b.result.Get()
					if p.Counts["all"] == 0 {
						kit.EmptyState("BookOpen", "原生记忆", func() { kit.LinkButton("FolderOpen", "管理来源", func() { b.selectTab(sharedGrants) }) })
						return
					}
					b.overview(p.Counts)
				})
			})
			return
		}
		for _, item := range b.result.Peek().Items {
			if item.Ref != ref {
				continue
			}
			g, ok := b.grants[item.Grant]
			if !ok || g.Agent != item.Agent || g.ProjectKey != item.ProjectKey {
				break
			}
			b.nativeReader(g, item, b.cfg.Enabled, b.pos, func() {
				b.pos.ref = ""
				b.selected.Set("")
				b.full.Set(false)
			})
			return
		}
		kit.EmptyState("RefreshCw", "来源已变化，请刷新", func() { kit.Button("刷新来源", b.reload) })
	})
}

// The landing page is a table of contents. All numbers come from the
// filtered inventory; selecting a type never reads the documents.
func (b *nativeWorkbench) overview(counts map[string]int) {
	ui.ScrollView().Style(kit.Fill, s.Padding(26, 24), s.Gap(12)).Children(func() {
		ui.Row().Style(kit.Line).Children(func() {
			title := "全部客户端"
			if a := b.agent.Peek(); a != "" {
				title = clientName(a)
				kit.ClientIcon(a, 22)
			} else {
				kit.Icon("BookOpen", 20)
			}
			ui.Text(title).Style(kit.PageHead, kit.Fill, kit.OneLine)
			kit.LinkButton("FolderOpen", "管理来源", func() { b.selectTab(sharedGrants) })
		})
		summary := "可见资料"
		if b.query.Peek() != "" {
			summary = "匹配资料"
		}
		if b.partial() || b.request.ScanOffset > 0 {
			summary = "本批已找到"
		}
		ui.Text(fmt.Sprintf("%s · %d 项", summary, counts["all"])).Style(kit.Label)
		ui.Box().Style(kit.Divider)
		for _, entry := range []struct{ key, icon, title, info string }{
			{"memory", "Brain", "客户端记忆", "保存的偏好、项目记录与补充笔记"},
			{"summary", "FileText", "平台摘要", "客户端整理的概览与会话摘要"},
			{"instruction", "ListChecks", "指令文件", "个人设置与项目规则"},
			{"document", "Folder", "自选文档", "手动添加的参考资料"},
		} {
			if counts[entry.key] == 0 {
				continue
			}
			selected := func() bool { return b.kind.Get() == entry.key }
			ui.ButtonBase().Label("筛选"+entry.title).Checked(selected).OnClick(func() { b.kind.Set(entry.key) }).Style(
				kit.Line, s.Padding(12, 10), s.Width(s.Fill), s.Radius(theme.RadiusMD), s.Cursor(s.CursorPointer),
				s.Hover(s.Background(theme.Hover)), s.When(selected, s.Background(theme.Selected)),
			).Children(func() {
				kit.Icon(entry.icon, 16)
				ui.Column().Style(kit.Fill, s.Gap(4)).Children(func() {
					ui.Text(entry.title).Style(kit.Heading)
					ui.Text(entry.info).Style(kit.Small, s.Width(s.Fill))
				})
				ui.Text(fmt.Sprint(counts[entry.key])).Style(kit.Meta)
				kit.Icon("ChevronRight", 14)
			})
		}
		if counts["memory"]+counts["summary"]+counts["instruction"]+counts["document"] > counts["all"] {
			ui.Text("同一条目可包含记忆和摘要，合计只计一次。").Style(kit.Small, s.Width(s.Fill))
		}
		ui.Box().Style(kit.Divider)
		if len(b.result.Peek().Items) > 0 {
			ui.Text("选择一条查看详情").Style(kit.Small)
		}
	})
}
