package memories

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
)

// addScope is where a new memory goes: the project the list is filtered by, or the window's scope.
func (p *page) addScope() string {
	if k := p.project.Peek(); k != "" {
		return k
	}
	return p.m.Scope.Peek()
}

// addDialog writes a new memory by hand (新建记忆).
func (p *page) addDialog() {
	m := p.m
	c := p.c
	cat := ui.NewSignal("事实")
	tags := ui.NewSignal("")
	content := ui.NewSignal("")
	save := func() {
		key := ""
		for k, v := range CategoryNames {
			if v == cat.Peek() {
				key = k
			}
		}
		f, err := m.Svc.AddFact(p.addScope(), key, tags.Peek(), content.Peek())
		if err != nil {
			kit.Fail(c, "新建失败", err)
			return
		}
		m.AddFactOpen.Set(false)
		content.Set("")
		tags.Set("")
		m.Reload()
		msg := "笔记已同步刷新"
		if f.ExpiresAt > 0 {
			msg = "计划类记忆有效期至 " + time.Unix(f.ExpiresAt, 0).Format("2006-01-02")
		}
		kit.Done(c, "已新建记忆", msg)
		m.Navigate(model.Target{Page: model.PageMemories, Item: f.ID})
	}
	kit.Dialog(m.AddFactOpen, kit.DialogOptions{
		Title: "新建记忆",
		Width: 480,
		Body: func() {
			ui.Text(func() string {
				m.Scope.Get()
				p.project.Get()
				return "写入：" + m.ScopeName(p.addScope())
			}).Style(kit.Small)
			field("分类", func() {
				ui.Select(cat, []string{"决策", "踩坑", "流程", "偏好", "计划", "事实"}).Label("分类").Style(s.Width(160))
			})
			field("内容", func() {
				ui.TextArea(content).Lines(3, 8).Placeholder("一句话写清一个稳定结论，不要写密钥").Label("记忆内容").Style(s.Width(s.Fill)).Focus()
			})
			field("标签", func() {
				ui.TextInput(tags).Placeholder("可选，逗号分隔").Label("标签").Style(s.Width(s.Fill))
			})
		},
		Footer: func() {
			kit.Button("取消", func() { m.AddFactOpen.Set(false) })
			kit.Button("保存记忆", save, kit.ButtonOptions{Variant: kit.Primary}).Disabled(func() bool { return strings.TrimSpace(content.Get()) == "" })
		},
	})
}

func field(label string, control func()) {
	ui.Column().Style(s.Gap(6)).Children(func() {
		ui.Text(label).Style(kit.Label)
		control()
	})
}
