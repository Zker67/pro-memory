package memories

import (
	"context"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

const (
	sharedActive = iota
	sharedNative
	sharedFind
	sharedReview
	sharedGrants
)

type sharedPanel struct {
	*page
	tab, refresh    *ui.Signal[int]
	busy, factsOpen *ui.Signal[bool]
	alive           bool
	findQuery       *ui.Signal[string]
	pendingFind     *model.SearchRoute
	trace           *ui.Signal[app.SharedTraceInput]
	owner           *ui.Signal[string]
	findRequest     *ui.Signal[int]
	focusFind       *ui.Signal[int]
	reader          *nativeReaderBack
	nativeBack      func() bool
	nativeTarget    *app.SharedNativeItem
	fromSession     string
}

type sharedScope struct {
	*sharedPanel
	key, name, root string
	api             *app.SharedMemory
	*searchPosition
	agent        *ui.Signal[string]
	nativeView   *nativeViewState
	nativeUI     *nativeWorkbench
	resumeNative app.SharedNativeInput
	libraryScope string
}

func canShare(pr app.ProjectInfo) bool {
	return pr.Status == app.ProjectActive && pr.Role != app.RoleReference && pr.Root != "" && !pr.Missing
}

func (w *sharedPanel) reload() { w.refresh.Update(func(r int) int { return r + 1 }) }

// Requests belong to the current visible selection. Canceling a request
// also discards its response if it was already queued on the UI thread.
func sharedLoad[Q comparable, T any](query func() Q, work func(context.Context, Q) (T, error), draw func(T)) {
	type result struct {
		value T
		err   error
	}
	c := ui.Current()
	data := ui.NewSignal[*result](nil)
	var cancel context.CancelFunc
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
	})
	run := func(q, _ Q) {
		if cancel != nil {
			cancel()
		}
		ctx, stop := context.WithCancel(context.Background())
		cancel = stop
		data.Set(nil)
		kit.Async(c, func() (T, error) { return work(ctx, q) }, func(v T, err error) {
			if ctx.Err() == nil {
				data.Set(&result{v, err})
			}
			stop()
		})
	}
	if query == nil {
		var zero Q
		run(zero, zero)
	} else {
		ui.Watch(query, run)
	}
	ui.Dynamic(func() {
		got := data.Get()
		if got == nil {
			kit.Loading()
			return
		}
		if got.err != nil {
			ui.Column().Style(s.Padding(18)).Children(func() {
				kit.Notice("TriangleAlert", theme.Warning, func() string { return got.err.Error() }, nil)
			})
			return
		}
		draw(got.value)
	})
}

// A submitted write belongs to the service. Leaving the page must not
// abort a user's decision or replay it when the page is opened again.
func (w *sharedPanel) change(label string, work func(context.Context) error, done func()) {
	if w.busy.Peek() {
		return
	}
	w.busy.Set(true)
	kit.Async(w.c, func() (struct{}, error) { return struct{}{}, work(context.Background()) }, func(_ struct{}, err error) {
		if w.alive {
			w.busy.Set(false)
		}
		if err != nil {
			kit.Fail(w.c, "未能"+label, err)
			return
		}
		if w.alive {
			if done != nil {
				done()
			}
			w.reload()
		}
		kit.Done(w.c, "已"+label, "")
	})
}

func shortShared(text string, n int) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > n {
		return string(r[:n]) + "…"
	}
	return text
}

func sharedTime(ts int64) string {
	if ts <= 0 {
		return "时间未知"
	}
	return time.Unix(ts, 0).Local().Format("2006-01-02 15:04")
}

func (w *sharedScope) scopeLabel(scope string) string {
	if scope == "global" {
		return "全局"
	}
	if w.name != "" {
		return w.name
	}
	return "当前项目"
}

func (w *sharedScope) needProject() {
	kit.EmptyState("Folder", "请选择一个已登记项目以继续", func() {
		kit.Button("管理项目", func() { w.m.Navigate(model.Target{Page: model.PageProjects}) })
	})
}

const sharedLimit = 20

func sharedSplit(left, right func()) {
	ui.Row().Style(kit.Fill, s.Width(s.Fill), s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(s.Width(s.Percent(32)), s.MinWidth(270), s.MaxWidth(390), s.NoShrink(true), s.BorderWidth(0, 1, 0, 0), s.BorderColor(theme.Line), s.Background(theme.Rail)).Children(left)
		ui.Column().Style(kit.Fill, s.MinWidth(0)).Children(right)
	})
}

func sharedSearch(label string, initial string, run func(string)) {
	draft := ui.NewSignal(initial)
	submit := func() { run(strings.TrimSpace(draft.Peek())) }
	ui.Row().Style(kit.Line, kit.Fill, s.Gap(6)).Children(func() {
		in := kit.SearchField(draft).Placeholder(label)
		in.Label(label)
		in.Style(kit.Fill, s.Height(30))
		in.OnSubmit(submit)
		kit.IconButton("Search", label+"并查询", submit)
	})
}

func sharedPager(offset *ui.Signal[int], total int) {
	ui.Row().Style(kit.Line, s.Padding(8, 12), s.Gap(6), s.BorderWidth(1, 0, 0, 0), s.BorderColor(theme.Line)).Children(func() {
		ui.Text(fmt.Sprintf("共 %d 条", total)).Style(kit.Small, kit.Fill)
		if total > sharedLimit || offset.Peek() > 0 {
			kit.Button("上一页", func() { offset.Set(max(0, offset.Peek()-sharedLimit)) }, kit.ButtonOptions{Small: true}).Disabled(func() bool { return offset.Get() == 0 })
			kit.Button("下一页", func() { offset.Set(offset.Peek() + sharedLimit) }, kit.ButtonOptions{Small: true}).Disabled(func() bool { return offset.Get()+sharedLimit >= total })
		}
	})
}

func sharedRow(label, subtitle, agent string, on func() bool, click func()) {
	ui.ButtonBase().Label(label).OnClick(click).Checked(on).Style(s.Width(s.Fill), s.Radius(theme.RadiusMD), s.Padding(10, 12), s.Gap(5), s.Direction(s.Vertical),
		s.Cursor(s.CursorPointer), s.Hover(s.Background(theme.Hover)), s.When(on, s.Background(theme.Selected))).Children(func() {
		ui.Text(shortShared(label, 50)).Style(kit.Body, s.Width(s.Fill))
		ui.Row().Style(kit.Line, s.Gap(5), s.Width(s.Fill)).Children(func() {
			if agent != "" {
				kit.ClientIcon(agent, 14)
			}
			ui.Text(subtitle).Style(kit.Small, kit.OneLine, kit.Fill)
		})
	})
}

func sharedBlock(label, body string) {
	ui.Column().Style(s.Gap(6), s.Width(s.Fill)).Children(func() {
		ui.Text(label).Style(kit.Label)
		ui.Text(body).Style(kit.Body, s.Width(s.Fill)).Selectable()
	})
}

func sharedList[T any](offset *ui.Signal[int], total int, items []T, first bool, empty string, row func(T) (string, string, string), detail func(T), group func(T) string) {
	if len(items) == 0 {
		kit.EmptyState("Search", empty, nil)
		sharedPager(offset, total)
		return
	}
	initial := -1
	if first {
		initial = 0
	}
	selected := ui.NewSignal(initial)
	sharedSplit(func() {
		ui.ScrollView().Style(kit.Fill, s.Padding(8), s.Gap(4)).Children(func() {
			heading := ""
			for i, item := range items {
				if group != nil && group(item) != heading {
					heading = group(item)
					ui.Text(heading).Style(kit.Label, s.Padding(8, 12, 4))
				}
				label, sub, agent := row(item)
				sharedRow(label, sub, agent, func() bool { return selected.Get() == i }, func() { selected.Set(i) })
			}
		})
		sharedPager(offset, total)
	}, func() {
		ui.DynamicOn(selected.Get, func(i int) {
			if i < 0 {
				kit.EmptyState("BookOpen", "选择一条查看详情", nil)
				return
			}
			detail(items[i])
		})
	})
}

func (w *sharedScope) withSettings(draw func(app.SharedSettings)) {
	sharedLoad(nil, func(ctx context.Context, _ int) (app.SharedSettings, error) { return w.api.Settings(ctx) }, draw)
}
