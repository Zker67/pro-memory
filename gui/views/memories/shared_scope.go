package memories

import (
	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/egoist/mygo/ui"
)

// The scope always applies to both native sources and transcripts in a
// mixed search. Profiles and facts stay bound to the selected workspace.
func (w *sharedScope) readScopePicker(current func() string, source func() string, choose func(string)) {
	label := func(scope, src string) string {
		switch scope {
		case "realm":
			if src == "history" {
				return "同场域会话"
			}
			if src == "native" {
				return "同场域及全局"
			}
			return "同场域会话与原生记忆"
		case "all":
			if src == "history" {
				return "全部会话"
			}
			if src == "native" {
				return "全部项目"
			}
			return "全部会话与原生记忆"
		}
		if w.key == "" {
			if src == "history" {
				return "不含历史会话"
			}
			if src == "native" {
				return "仅全局来源"
			}
			return "全局来源 · 不含历史会话"
		}
		if src == "history" {
			return "当前项目会话"
		}
		if src == "native" {
			return "当前项目及全局"
		}
		return "当前项目会话与原生记忆"
	}
	kit.Button(func() string { return label(current(), source()) }, nil, kit.ButtonOptions{Small: true, Icon: "ChevronDown"}).Disabled(w.busy.Get).PopoverMenuButton(func(menu *ui.Menu) {
		src, active := ui.Untrack(source), ui.Untrack(current)
		for _, key := range []string{"project", "realm", "all"} {
			if key == "realm" && w.key == "" {
				continue
			}
			menu.Item(label(key, src)).Radio(key == active).OnClick(func() { choose(key) })
		}
	})
}

func (w *sharedScope) projectName(key string) string {
	if key == "" {
		return "全局"
	}
	if key == w.key && w.name != "" {
		return w.name
	}
	for _, pr := range w.m.Projects.Peek() {
		if pr.Key == key {
			return pr.Name
		}
	}
	return key
}
