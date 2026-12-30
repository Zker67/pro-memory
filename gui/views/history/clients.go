package history

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

type clientGroups struct {
	active, other []app.SourceSpec
	unknown       bool
	grants        string
}

// Enumerate registered readers, never the user's home. Only an explicit
// directory grant can move a client into the selectable session filters.
func (p *page) groupClients() clientGroups {
	cfg := p.m.Config.Get()
	groups := clientGroups{unknown: p.m.SyncStatus.Get().LoadError != ""}
	roots := cfg.Collector.ActiveRoots()
	var grants strings.Builder
	active := make(map[string]bool)
	if !groups.unknown && cfg.Service.Enabled {
		// The sidebar groups accounts by client, while any individual grant
		// change must invalidate positions and in-flight reads.
		for _, key := range slices.Sorted(maps.Keys(roots)) {
			if roots[key] != "" {
				active[app.SourceBase(key)] = true
				grants.WriteString(key + "\x00" + roots[key] + "\x00")
			}
		}
	}
	for _, spec := range sourceSpecs {
		if active[spec.ID] {
			groups.active = append(groups.active, spec)
		} else {
			groups.other = append(groups.other, spec)
		}
	}
	groups.grants = grants.String()
	return groups
}

func (p *page) connectionCount() string {
	group := p.clients.Get()
	if group.unknown {
		return "接入状态未知"
	}
	return fmt.Sprintf("已接入 %d / %d", len(group.active), len(sourceSpecs))
}

func (p *page) configureSource(host string) {
	p.drawer.Set(false)
	p.m.OpenSourceSettings(app.SourceBase(host))
}

func (p *page) clientDirectory() {
	large := func() bool { return len(p.clients.Get().active) > 8 }
	hasOther := func() bool { return len(p.clients.Get().other) > 0 }
	expanded := func() bool { return hasOther() && p.discover.Get() }
	query := ui.NewSignal("")
	scroll := ui.NewScrollState()
	ui.ButtonBase().Label("查看支持的客户端").FocusRing(false).Checked(expanded).
		Style(kit.Line, s.Height(30), s.Gap(4), s.Padding(0, 9), s.Radius(theme.RadiusMD), s.Cursor(s.CursorPointer),
			s.TextColor(theme.InkSoft), s.Hover(s.Background(theme.Hover))).
		OnClick(func() {
			if !ui.Untrack(hasOther) {
				p.sourceSettings()
				return
			}
			query.Set("")
			p.discover.Set(!p.discover.Peek())
		}).Children(func() {
		ui.Text(p.connectionCount).Style(kit.Small, kit.Fill, kit.OneLine)
		ui.Dynamic(func() {
			switch {
			case !hasOther():
				ui.Text("管理").Style(kit.Small)
				kit.Icon("Settings", 13)
			case expanded():
				ui.Text("收起").Style(kit.Small)
				kit.Icon("ChevronUp", 13)
			default:
				ui.Text("查看全部").Style(kit.Small)
				kit.Icon("ChevronDown", 13)
			}
		})
	})
	searchable := func() bool { return large() || expanded() }
	ui.Show(searchable, func() {
		ui.Dynamic(func() {
			label := "搜索其他客户端"
			if large() {
				label = "搜索客户端"
			}
			kit.SearchField(query).Placeholder(label+"…").Label(label).
				Style(s.Width(s.Fill), s.Height(29), s.Margin(3, 0, 5, 0), s.FontSize(theme.TextMD))
		})
	})
	// Small directories keep the active shortcuts visible during discovery.
	// A large directory uses the search box to find any registered reader.
	filtered := ui.NewMemoFunc(func() clientGroups {
		q := strings.ToLower(strings.TrimSpace(query.Get()))
		filter := func(specs []app.SourceSpec) []app.SourceSpec {
			if q == "" {
				return specs
			}
			var matches []app.SourceSpec
			for _, spec := range specs {
				if strings.Contains(strings.ToLower(spec.Name+" "+spec.ID+" "+spec.Example), q) {
					matches = append(matches, spec)
				}
			}
			return matches
		}
		out := clientGroups{active: p.clients.Get().active}
		if large() {
			out.active = filter(out.active)
		}
		if expanded() || large() && q != "" {
			out.other = filter(p.clients.Get().other)
		}
		return out
	}, nil)
	ui.Watch(searchable, func(on, _ bool) {
		if !on {
			query.Set("")
		}
	})
	ui.Watch(query.Get, func(_, _ string) { scroll.ScrollTo(0, 0) })
	ui.Watch(expanded, func(open, _ bool) {
		if open && ui.Untrack(large) {
			// Level-1 navigation items are 32 DIPs tall with a 2 DIP gap.
			scroll.ScrollTo(0, 34*float32(len(p.clients.Peek().active)))
		} else {
			scroll.ScrollTo(0, 0)
		}
	})
	narrow := kit.Narrow(p.c)
	key := func(spec app.SourceSpec) string { return spec.ID }
	ui.ScrollView().TrackScroll(scroll).Style(s.Width(s.Fill), s.MaxHeight(func() s.Length {
		if narrow() {
			return s.Px(202)
		}
		return s.Px(270)
	}), s.Gap(2), s.NoShrink(true)).Children(func() {
		ui.For(func() []app.SourceSpec { return filtered.Get().active }, key, p.connectedClient)
		ui.For(func() []app.SourceSpec { return filtered.Get().other }, key, p.otherClient)
		ui.Show(func() bool {
			return len(filtered.Get().other) == 0 && query.Get() != "" && (!large() || len(filtered.Get().active) == 0)
		}, func() { ui.Text("没有匹配的客户端").Style(kit.Small, s.Padding(6, 8)) })
	})
}

func (p *page) connectedClient(spec app.SourceSpec) {
	id := spec.ID
	chosen := func() bool { return p.host.Get() == id }
	count := func() string { return p.sidebarCount(p.list.Get().HostCounts[id]) }
	ui.ButtonBase().Label(spec.Name).FocusRing(false).Checked(chosen).
		Style(kit.Line, s.Height(32), s.Width(s.Fill), s.Padding(0, 9), s.Gap(6), s.Radius(theme.RadiusMD),
			s.FontSize(theme.TextMD), s.TextColor(theme.InkSoft), s.Cursor(s.CursorPointer),
			s.Hover(s.Background(theme.Hover)), s.Pressed(s.Background(theme.Pressed)),
			s.When(chosen, s.Background(theme.Selected), s.TextColor(theme.OnSelected), s.FontWeight(s.Semibold))).
		Tooltip(func() string {
			tip := spec.Name
			if n := count(); n != "" {
				tip += " · " + n + " 个会话"
			}
			if status, _ := p.sourceState(id); status != "" {
				tip += " · " + status
			}
			if p.m.Config.Get().IsHostDisabled(id) {
				tip += " · Hook 已停用，会话采集不受影响"
			}
			return tip
		}).
		OnClick(func() { p.toggleScope(p.host, id) }).Children(func() {
		kit.ClientIcon(id, 16)
		ui.Text(spec.Name).Style(kit.Fill, kit.OneLine)
		ui.Text(func() string { label, _ := p.sourceState(id); return label }).Style(kit.NoWrap,
			s.FontSize(theme.TextXS), s.TextColor(func() s.Color { _, tone := p.sourceState(id); return tone }))
		ui.Text(count).Style(kit.Mono, kit.NoWrap, s.MinWidth(18), s.TextAlign(s.End),
			s.TextColor(theme.InkMuted), s.FontFeatures("tnum"))
	})
}

func (p *page) otherClient(spec app.SourceSpec) {
	kit.NavItem(kit.NavItemOptions{Level: 1, Image: kit.ClientImage(spec.ID), Icon: "Plug", Label: spec.Name, Tip: "设置 " + spec.Name + " · " + spec.Example,
		Count: func() string {
			cfg := p.m.Config.Get()
			if p.clients.Get().unknown {
				return "待核对"
			}
			if cfg.Collector.Roots[spec.ID] != "" || len(cfg.Collector.ExtraRoots[spec.ID]) > 0 {
				return "已暂停"
			}
			return "未接入"
		},
		OnClick: func() { p.configureSource(spec.ID) }})
}
