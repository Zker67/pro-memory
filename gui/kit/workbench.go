package kit

// The frame of a page: three panes (navigation | list | detail), or two (list | detail) for a page
// whose list needs no navigation column. After Kioku's WorkbenchShell
// (apps/web/src/components/WorkbenchShell.vue and assets/css/layout.css at commit 4634f1a, Apache-2.0;
// see NOTICE), re-implemented on MyGo splits: the panes can be dragged wider or narrower, and keep
// what the user chose.

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/theme"
)

// Default and bounding widths of a workbench's panes, and the window width under which the
// navigation pane becomes a drawer.
const (
	NavDefault  float32 = 232
	ListDefault float32 = 360
	// ListWide is the list's default width in a two-pane workbench.
	ListWide float32 = 440
	Compact  float32 = 1280
)

var (
	navPane    = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Background(theme.Rail), s.BorderWidth(0, 1, 0, 0), s.BorderColor(theme.Line), s.Overflow(s.Clip))
	listPane   = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Background(theme.Paper), s.BorderWidth(0, 1, 0, 0), s.BorderColor(theme.Line), s.Overflow(s.Clip))
	detailPane = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Background(theme.Paper), s.Overflow(s.Clip))
	splitFill  = s.Of(s.Width(s.Fill), s.Height(s.Fill))
	drawerPane = s.Of(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Bottom(0), s.Width(288), s.Background(theme.Rail),
		s.BorderWidth(0, 1, 0, 0), s.BorderColor(theme.Line),
		s.Enter(s.X(-24), s.Opacity(0)), s.Exit(s.X(-24), s.Opacity(0)),
		ui.Animate(&ui.Transition{Opacity: true, Pose: true, Animation: ui.Animation{Duration: 160 * time.Millisecond}}))
)

// Workbench describes a page laid out in three panes.
type Workbench struct {
	// Label names the frame for assistive technology.
	Label string
	// Nav, List and Detail make the panes' contents; each fills its pane, scrolling inside itself. A
	// nil Nav makes a two-pane workbench (NavWidth and NavDrawer are then unused).
	Nav, List, Detail func()
	// NavWidth and ListWidth hold the widths of the first two panes (see Panes).
	NavWidth, ListWidth *ui.Signal[float32]
	// Fullscreen hides the navigation and the list, for the detail to take the window.
	Fullscreen *ui.Signal[bool]
	// NavDrawer shows the navigation as a drawer over the list while the window is too narrow for
	// three panes.
	NavDrawer *ui.Signal[bool]
}

// Narrow reports whether the window is too narrow for three panes; a binding reading it follows it.
func Narrow(c *ui.Context) func() bool {
	size := c.Size()
	return func() bool { return size.Get().Width < Compact }
}

// View lays the workbench out where it is called.
func (w Workbench) View() {
	c := ui.Current()
	if w.Nav == nil {
		ui.Column().Label(w.Label).Style(Fill, s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Split(w.ListWidth, func() {
				ui.Column().Style(listPane).Children(w.List)
			}, func() {
				ui.Column().Style(detailPane).Children(w.Detail)
			}).Gap(0).Reset(ListWide).Collapsed(w.Fullscreen.Get).
				Limits(ui.SplitLimits{FirstMin: 320, FirstMax: 640, SecondMin: 420}).Style(splitFill)
		})
		return
	}
	narrow := ui.NewMemo(Narrow(c))
	navHidden := func() bool { return narrow.Get() || w.Fullscreen.Get() }
	ui.Watch(narrow.Get, func(n, _ bool) {
		if !n {
			w.NavDrawer.Set(false)
		}
	})
	ui.Column().Label(w.Label).Style(Fill, s.Width(s.Fill), s.Height(s.Fill), s.Position(s.Relative)).Children(func() {
		ui.Split(w.NavWidth, func() {
			ui.Column().Style(navPane).Children(w.Nav)
		}, func() {
			ui.Split(w.ListWidth, func() {
				ui.Column().Style(listPane).Children(w.List)
			}, func() {
				ui.Column().Style(detailPane).Children(w.Detail)
			}).Gap(0).Reset(ListDefault).Collapsed(w.Fullscreen.Get).
				Limits(ui.SplitLimits{FirstMin: 280, FirstMax: 480, SecondMin: 360}).Style(splitFill)
		}).Gap(0).Reset(NavDefault).Collapsed(navHidden).
			Limits(ui.SplitLimits{FirstMin: 180, FirstMax: 300}).Style(splitFill)

		// The drawer: the navigation over the list, closed by Escape or a press outside it.
		ui.Show(w.NavDrawer.Get, func() {
			ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Background(theme.Backdrop),
				s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)),
				ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: 160 * time.Millisecond}})).
				OnClick(func() { w.NavDrawer.Set(false) })
			ui.Column().Label("目录").Style(drawerPane).OnShortcut(0, ui.KeyEscape, func() { w.NavDrawer.Set(false) }).Children(w.Nav)
		})
	})
}

// Panes returns the widths a page's workbench keeps, read from and saved to the preferences under key
// (debounced while the user drags). A two-pane page (twoPane) keeps only its list's width.
func (p *PaneStore) Panes(key string, twoPane ...bool) (nav, list *ui.Signal[float32]) {
	nw, lw := NavDefault, ListDefault
	maxList := float32(480)
	if len(twoPane) > 0 && twoPane[0] {
		lw, maxList = ListWide, 640
		key += ":2"
	}
	if v, ok := p.Get(key); ok {
		if v[0] >= 180 && v[0] <= 300 {
			nw = v[0]
		}
		if v[1] >= 280 && v[1] <= maxList {
			lw = v[1]
		}
	}
	nav, list = ui.NewSignal(nw), ui.NewSignal(lw)
	c := ui.Current()
	var cancel func()
	save := func() {
		if cancel != nil {
			cancel()
		}
		cancel = c.After(400*time.Millisecond, func() {
			cancel = nil
			p.Set(key, [2]float32{nav.Peek(), list.Peek()})
		})
	}
	ui.Watch(nav.Get, func(_, _ float32) { save() })
	ui.Watch(list.Get, func(_, _ float32) { save() })
	return nav, list
}

// PaneStore keeps pane widths between launches; the model provides it.
type PaneStore struct {
	Get func(key string) ([2]float32, bool)
	Set func(key string, v [2]float32)
}
