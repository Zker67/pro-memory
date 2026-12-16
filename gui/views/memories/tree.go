package memories

import (
	"fmt"
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

// node is a row of the scope tree: a group header or a scope.
type node struct {
	ID     string // header:<name> or the scope key
	Header bool
	Key    string
	Name   string
	Icon   string
	Depth  int
	Count  int64
	Repo   bool
	Faded  bool
}

var (
	rowStyle = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Height(32), s.Padding(0, 8), s.Radius(theme.RadiusMD),
		s.TextColor(theme.InkSoft), s.Cursor(s.CursorPointer), s.Hover(s.Background(theme.Hover), s.TextColor(theme.Ink)), s.Width(s.Fill))
	rowOn = s.Of(s.Background(theme.Selected), s.TextColor(theme.Ink), s.FontWeight(s.Semibold), s.Hover(s.Background(theme.Selected)))
)

func buildTree(projects []app.ProjectInfo, globalCount int64, filter string) []node {
	out := []node{{ID: app.GlobalKey, Key: app.GlobalKey, Name: "全局档案", Icon: "Globe", Count: globalCount}}
	item := func(p app.ProjectInfo, depth int) node {
		icon := "Folder"
		switch {
		case p.Role == app.RoleHub:
			icon = "Layers"
		case p.Role == app.RoleReference:
			icon = "Link2"
		case p.Mode == "repo":
			icon = "FolderGit2"
		}
		return node{ID: p.Key, Key: p.Key, Name: p.Name, Icon: icon, Depth: depth, Count: p.ActiveFacts, Repo: p.Mode == "repo", Faded: p.Missing || p.Status != app.ProjectActive}
	}
	byName := func(ps []app.ProjectInfo) {
		sort.SliceStable(ps, func(i, j int) bool { return strings.ToLower(ps[i].Name) < strings.ToLower(ps[j].Name) })
	}
	if f := strings.ToLower(strings.TrimSpace(filter)); f != "" {
		var hits []app.ProjectInfo
		for _, p := range projects {
			if strings.Contains(strings.ToLower(p.Name+" "+p.Aliases+" "+p.Root+" "+p.Realm), f) {
				hits = append(hits, p)
			}
		}
		byName(hits)
		if !strings.Contains("全局档案 global", f) {
			out = out[:0]
		}
		for _, p := range hits {
			out = append(out, item(p, 0))
		}
		return out
	}

	var active, archived []app.ProjectInfo
	for _, p := range projects {
		if p.Status == app.ProjectActive {
			active = append(active, p)
		} else {
			archived = append(archived, p)
		}
	}
	realms := map[string][]app.ProjectInfo{}
	var names []string
	for _, p := range active {
		if _, ok := realms[p.Realm]; !ok {
			names = append(names, p.Realm)
		}
		realms[p.Realm] = append(realms[p.Realm], p)
	}
	sort.Slice(names, func(i, j int) bool {
		if (names[i] == "") != (names[j] == "") {
			return names[j] == ""
		}
		return names[i] < names[j]
	})
	for _, realm := range names {
		group := realms[realm]
		title := realm
		if title == "" {
			title = "未分组"
		}
		if len(names) > 1 || realm != "" {
			out = append(out, node{ID: "header:" + realm, Header: true, Name: title})
		}
		inGroup := map[string]bool{}
		for _, p := range group {
			inGroup[p.Key] = true
		}
		children := map[string][]app.ProjectInfo{}
		var tops []app.ProjectInfo
		for _, p := range group {
			if p.ParentKey != "" && inGroup[p.ParentKey] {
				children[p.ParentKey] = append(children[p.ParentKey], p)
			} else {
				tops = append(tops, p)
			}
		}
		byName(tops)
		var walk func(p app.ProjectInfo, depth int)
		walk = func(p app.ProjectInfo, depth int) {
			out = append(out, item(p, depth))
			kids := children[p.Key]
			byName(kids)
			for _, k := range kids {
				walk(k, depth+1)
			}
		}
		for _, p := range tops {
			walk(p, 0)
		}
	}
	if len(archived) > 0 {
		byName(archived)
		out = append(out, node{ID: "header:archived", Header: true, Name: "已归档"})
		for _, p := range archived {
			out = append(out, item(p, 0))
		}
	}
	return out
}

func tree(m *model.Model, notes *notesPane) {
	filter := ui.NewSignal("")
	rows := ui.NewMemoFunc(func() []node {
		return buildTree(m.Projects.Get(), m.GlobalActive.Get(), filter.Get())
	}, nil)
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(theme.Paper)).Children(func() {
		ui.Row().Style(s.Padding(12, 10, 8, 10), s.NoShrink(true)).Children(func() {
			ui.SearchField(filter).Placeholder("筛选项目").Label("筛选项目").Style(s.Width(s.Fill))
		})
		ui.Show(func() bool { return len(rows.Get()) == 0 }, func() {
			kit.Empty("Search", "没有匹配的项目", "")
		}, func() {
			ui.List(rows, func(n node) string { return n.ID }, func(n node, _ ui.ListRow) {
				if n.Header {
					ui.Text(n.Name).Style(kit.Label, s.FontSize(theme.TextXS), s.Padding(12, 10, 4, 10), kit.OneLine)
					return
				}
				treeRow(m, notes, n)
			}).Label("记忆范围").Style(kit.Fill, s.Padding(0, 6, 10, 6))
		})
	})
}

func treeRow(m *model.Model, notes *notesPane, n node) {
	label := n.Name
	ui.ButtonBase().Label(label).FocusRing(false).
		Style(rowStyle, s.PaddingLeft(8+float32(n.Depth)*14), s.When(func() bool { return m.Scope.Get() == n.Key }, rowOn)).
		OnClick(func() {
			m.Scope.Set(n.Key)
			m.SavePrefs()
		}).Children(func() {
		kit.Icon(n.Icon, 15).Style(s.TextColor(theme.InkFaint))
		ui.Text(n.Name).Style(kit.Fill, kit.OneLine, s.When(n.Faded, s.TextColor(theme.InkFaint)))
		ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(theme.Warning), s.NoShrink(true)).
			Hidden(func() bool { return !notes.hasDraft(n.Key) }).Label("有未保存的笔记").Tooltip("有未保存的笔记")
		if n.Count > 0 {
			ui.Text(fmt.Sprint(n.Count)).Style(kit.Meta, s.TextColor(theme.InkFaint))
		}
	})
}
