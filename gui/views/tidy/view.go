// Package tidy is the organize page, a review workbench after Kioku's: on the left what waits for a
// decision (findings to review one by one, findings that can be handled in a batch, by kind), the
// background consolidation (captures, batches, the log) and the slimming proposal; in the middle the
// list; on the right the review desk with its decision bar (A apply, E edit then apply, D dismiss).
package tidy

import (
	"fmt"
	"hash/maphash"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

const pageKey = "organize"

// Views of the organize page.
const (
	viewAll      = "all"
	viewReview   = model.GroupReview
	viewBatch    = model.GroupBatch
	viewCaptures = "captures"
	viewJobs     = "jobs"
	viewLog      = "log"
	viewSlim     = "slim"
	kindPrefix   = "kind:"
)

var findingNames = map[string]string{
	app.FindingNearDuplicate:  "近似重复",
	app.FindingTooLong:        "超长条目",
	app.FindingExpiredPlanned: "过期计划",
	app.FindingLowAdoption:    "低采纳",
	app.FindingRegistry:       "失效项目",
}

var findingIcons = map[string]string{
	app.FindingNearDuplicate:  "Split",
	app.FindingTooLong:        "Scissors",
	app.FindingExpiredPlanned: "CalendarClock",
	app.FindingLowAdoption:    "TrendingDown",
	app.FindingRegistry:       "FolderOpen",
}

var kindOrder = []string{app.FindingNearDuplicate, app.FindingTooLong, app.FindingExpiredPlanned, app.FindingLowAdoption, app.FindingRegistry}

func viewName(v string) string {
	switch {
	case v == viewAll:
		return "全部待处理"
	case v == viewReview:
		return "逐条核对"
	case v == viewBatch:
		return "可批量处理"
	case v == viewCaptures:
		return "待整理捕获"
	case v == viewJobs:
		return "整理批次"
	case v == viewLog:
		return "整理日志"
	case v == viewSlim:
		return "瘦身提案"
	case strings.HasPrefix(v, kindPrefix):
		return findingNames[v[len(kindPrefix):]]
	}
	return v
}

// item is a row of the organize list.
type item struct {
	Key     string
	Finding model.Finding
	Capture app.PendingCapture
	Job     app.SyncJobInfo
	Log     app.SyncLogEntry
	// Scope is the slimming proposal's scope ("" every project).
	Scope string
	What  string // finding, capture, job, log, slim
}

// page is the organize page's state.
type page struct {
	m *model.Model
	c *ui.Context

	view    *ui.Signal[string]
	project *ui.Signal[string]
	query   *ui.Signal[string]

	queue   *ui.Signal[queuePage]
	request uint64
	level   *ui.Signal[int]
	// handled hides findings already acted on until the next sweep drops them.
	handled *ui.Signal[map[string]bool]

	items   *ui.Memo[[]item]
	cursor  *ui.Signal[string]
	chosen  *ui.Set[string]
	subject *ui.Signal[item]

	fullscreen    *ui.Signal[bool]
	editing       *ui.Signal[bool]
	list          *ui.ListElement[item, string]
	pendingSelect string

	slim      *slimState
	pruneOpen *ui.Signal[bool]
	drop      *dropState
}

func (p *page) active() bool { return p.m.Page.Peek() == model.PageOrganize }

// View is the organize page.
func View(m *model.Model) {
	view, _ := m.SavedView(pageKey)
	if view == "" {
		view = viewAll
	}
	p := &page{
		m: m, c: ui.Current(),
		view:       ui.NewSignal(view),
		project:    ui.NewSignal(""),
		query:      ui.NewSignal(""),
		queue:      ui.NewSignalFunc(queuePage{}, nil),
		level:      ui.NewSignal(0),
		handled:    ui.NewSignalFunc(map[string]bool{}, nil),
		cursor:     ui.NewSignal(""),
		chosen:     ui.NewSet[string](),
		subject:    ui.NewSignalFunc(item{}, nil),
		fullscreen: ui.NewSignal(false),
		editing:    ui.NewSignal(false),
		pruneOpen:  ui.NewSignal(false),
	}
	p.slim = newSlim(p)
	p.items = ui.NewMemoFunc(p.build, nil)
	_, list := m.Panes().Panes(pageKey, true)
	kit.Workbench{Label: "整理", List: p.listPane, Detail: p.detail, ListWidth: list, Fullscreen: p.fullscreen}.View()

	p.watchQueue()
	// A new sweep shows the findings again as they are.
	ui.Watch(func() time.Time { return m.Pending.Get().At }, func(_, _ time.Time) { p.handled.Set(map[string]bool{}) })
	ui.Watch(func() string { return keysOf(p.items.Get()) }, func(_, _ string) { p.afterLoad() })
	ui.Watch(p.cursor.Get, func(key, _ string) {
		for _, it := range p.items.Peek() {
			if it.Key == key {
				if p.subject.Peek().Key != key {
					p.editing.Set(false)
				}
				p.subject.Set(it)
				return
			}
		}
	})
	ui.Watch(m.Nav.Get, func(t, _ model.Target) {
		if t.Page == model.PageOrganize {
			p.navigate(t)
		}
	})
	PruneDialog(m, p.pruneOpen)
	p.dropDialog()
	p.shortcuts()
}

func keysOf(items []item) string {
	var b strings.Builder
	for _, it := range items {
		b.WriteString(it.Key)
		b.WriteByte('\n')
	}
	return b.String()
}

// findings are the findings shown (not yet handled, in the project filter).
func (p *page) findings() []model.Finding {
	handled := p.handled.Get()
	proj := p.project.Get()
	var out []model.Finding
	for _, f := range p.m.Pending.Get().Findings {
		if handled[f.Fingerprint] || (proj != "" && f.Project() != proj) {
			continue
		}
		out = append(out, f)
	}
	return out
}

func (p *page) count(match func(model.Finding) bool) int {
	n := 0
	for _, f := range p.findings() {
		if match(f) {
			n++
		}
	}
	return n
}

// build lists the rows of the view.
func (p *page) build() []item {
	v := p.view.Get()
	q := strings.ToLower(strings.TrimSpace(p.query.Get()))
	has := func(parts ...string) bool {
		if q == "" {
			return true
		}
		return strings.Contains(strings.ToLower(strings.Join(parts, "\n")), q)
	}
	var out []item
	switch {
	case v == viewCaptures:
		for _, c := range p.queue.Get().caps {
			if has(c.Text, c.ProjectName) {
				key := fmt.Sprintf("c:%d:%x", c.ID, maphash.String(queueSeed, c.Text))
				out = append(out, item{Key: key, What: "capture", Capture: c})
			}
		}
	case v == viewJobs:
		for _, j := range p.queue.Get().jobs {
			if has(strings.Join(j.Projects, " "), j.Source) {
				// A queued job can transition to review without changing its DB id.
				key := fmt.Sprintf("j:%d:%d:%d:%s:%x", j.ID, j.RetryAt, j.Failures, j.FailureKind, maphash.String(queueSeed, j.Preview))
				out = append(out, item{Key: key, What: "job", Job: j})
			}
		}
	case v == viewLog:
		lv := p.level.Get()
		for i, e := range p.queue.Get().logs {
			if (lv == 1 && e.Level != "warn" && e.Level != "error") || (lv == 2 && e.Level != "error") {
				continue
			}
			if has(e.Kind, kindName(e.Kind), e.Project, e.Detail) {
				out = append(out, item{Key: fmt.Sprintf("l:%d:%s", i, e.Timestamp), What: "log", Log: e})
			}
		}
	case v == viewSlim:
		out = append(out, item{Key: "s:", What: "slim"})
		for _, pr := range p.m.Projects.Get() {
			if pr.Status == app.ProjectActive && pr.ActiveFacts > 0 && has(pr.Name, pr.Key) {
				out = append(out, item{Key: "s:" + pr.Key, What: "slim", Scope: pr.Key})
			}
		}
	default:
		var review, batch []item
		for _, f := range p.findings() {
			switch {
			case v == viewReview && f.Group != model.GroupReview, v == viewBatch && f.Group != model.GroupBatch:
				continue
			case strings.HasPrefix(v, kindPrefix) && f.Kind != v[len(kindPrefix):]:
				continue
			}
			text := f.Registry.Name + f.Registry.Root
			for _, r := range f.Facts {
				text += "\n" + r.Content
			}
			if !has(text, findingNames[f.Kind]) {
				continue
			}
			it := item{Key: "f:" + f.Fingerprint, What: "finding", Finding: f}
			if f.Group == model.GroupReview {
				review = append(review, it)
			} else {
				batch = append(batch, it)
			}
		}
		out = append(review, batch...)
	}
	return out
}

func (p *page) afterLoad() {
	items := p.items.Peek()
	idx := func(key string) int { return slices.IndexFunc(items, func(it item) bool { return it.Key == key }) }
	if k := p.pendingSelect; k != "" {
		if i := idx(k); i >= 0 {
			p.pendingSelect = ""
			p.choose(items[i])
			return
		}
	}
	if i := idx(p.cursor.Peek()); i >= 0 {
		if !p.editing.Peek() {
			p.subject.Set(items[i])
		}
		return
	}
	if p.editing.Peek() {
		return
	}
	if current := p.subject.Peek(); current.What == "job" || current.What == "capture" {
		for _, it := range items {
			if it.What == current.What && (it.What == "job" && it.Job.ID == current.Job.ID ||
				it.What == "capture" && it.Capture.ID == current.Capture.ID) {
				p.choose(it)
				return
			}
		}
	}
	if len(items) > 0 {
		p.choose(items[0])
		return
	}
	p.cursor.Set("")
	p.subject.Set(item{})
}

func (p *page) choose(it item) {
	p.cursor.Set(it.Key)
	p.chosen.Replace(it.Key)
	p.subject.Set(it)
	if p.list != nil {
		if i := slices.IndexFunc(p.items.Peek(), func(x item) bool { return x.Key == it.Key }); i >= 0 {
			p.list.ScrollTo(i, 0)
		}
	}
}

func (p *page) setView(v string) {
	if p.view.Peek() == v {
		if v == viewReview || v == viewBatch || strings.HasPrefix(v, kindPrefix) {
			v = viewAll
		}
	}
	p.editing.Set(false)
	p.view.Set(v)
	p.cursor.Set("")
	p.chosen.Clear()
	p.m.SaveView(pageKey, v, "")
}

func (p *page) navigate(t model.Target) {
	if t.View != "" {
		p.view.Set(t.View)
	}
	if t.AllProjects {
		p.project.Set("")
	}
	if t.Project != "" {
		if t.View == viewSlim {
			p.pendingSelect = "s:" + t.Project
		} else {
			p.project.Set(t.Project)
		}
	}
	if t.Query != "" {
		p.query.Set(t.Query)
	}
	if t.Item != "" {
		p.pendingSelect = "f:" + t.Item
	}
	p.editing.Set(false)
	p.cursor.Set("")
	p.afterLoad()
}

// next moves on after an item is handled: the row after it, or the one before at the end.
func (p *page) handledNow(fps ...string) {
	items := p.items.Peek()
	cur := p.cursor.Peek()
	i := slices.IndexFunc(items, func(it item) bool { return it.Key == cur })
	h := map[string]bool{}
	for k, v := range p.handled.Peek() {
		h[k] = v
	}
	for _, fp := range fps {
		h[fp] = true
	}
	p.editing.Set(false)
	p.handled.Set(h)
	rest := p.items.Peek()
	switch {
	case len(rest) == 0:
		p.cursor.Set("")
		p.subject.Set(item{})
	case i >= 0 && i < len(rest):
		p.choose(rest[i])
	default:
		p.choose(rest[len(rest)-1])
	}
	p.m.Reload()
	p.m.RefreshPending()
}

func (p *page) move(delta int) {
	items := p.items.Peek()
	if len(items) == 0 || p.editing.Peek() {
		return
	}
	i := slices.IndexFunc(items, func(it item) bool { return it.Key == p.cursor.Peek() })
	i = min(max(i+delta, 0), len(items)-1)
	p.choose(items[i])
}

// Modes of the organize list, the tabs at its top.
const (
	modePending    = "pending"
	modeBackground = "background"
	modeSlim       = "slim"
)

// modeOf is the tab a view belongs to.
func modeOf(v string) string {
	switch v {
	case viewCaptures, viewJobs, viewLog:
		return modeBackground
	case viewSlim:
		return modeSlim
	}
	return modePending
}

// kindOf is the pending view's chip of a view: "" every finding, or a kind.
func kindOf(v string) string {
	if strings.HasPrefix(v, kindPrefix) {
		return v[len(kindPrefix):]
	}
	return ""
}

// listPane is the list column: the tabs, then the list of the tab chosen, then the foot.
func (p *page) listPane() {
	m := p.m
	n := func(f func() int) func() string { return func() string { return fmt.Sprint(f()) } }
	kit.ListTabs(func() string { return modeOf(p.view.Get()) }, func(mode string) {
		switch mode {
		case modeBackground:
			if modeOf(p.view.Peek()) != modeBackground {
				p.setView(viewLog)
			}
		case modeSlim:
			p.setView(viewSlim)
		default:
			p.setView(viewAll)
		}
	}, func() []kit.ChipOption {
		ss := m.SyncStatus.Get()
		return []kit.ChipOption{
			{Key: modePending, Label: "待处理", Count: n(func() int { return len(p.findings()) }),
				Tone: func() s.Color { return theme.Danger }},
			{Key: modeBackground, Label: "后台整理", Count: func() string {
				if ss.PausedJobs > 0 {
					return fmt.Sprintf("挂起 %d", ss.PausedJobs)
				}
				if ss.LoadError != "" {
					return "读取失败"
				}
				if ss.PendingJobs > 0 {
					return fmt.Sprintf("%d 批", ss.PendingJobs)
				}
				if ss.PendingCaptures > 0 {
					return fmt.Sprintf("%d 条", ss.PendingCaptures)
				}
				return ""
			}, Tone: func() s.Color {
				if ss.PausedJobs > 0 {
					return theme.Warning
				}
				return theme.InkFaint
			}},
			{Key: modeSlim, Label: "瘦身提案"},
		}
	})
	ui.DynamicOn(func() string { return modeOf(p.view.Get()) }, func(mode string) {
		switch mode {
		case modeBackground:
			p.backgroundHead()
		case modeSlim:
			kit.FilterBar(p.query, "筛选项目…", p.active, nil)
		default:
			p.pendingHead()
		}
	})
	ui.Column().Style(kit.Fill, s.Width(s.Fill)).Children(func() {
		ui.Show(func() bool { return len(p.items.Get()) == 0 }, func() {
			ui.Dynamic(func() {
				if modeOf(p.view.Get()) == modeBackground {
					q := p.queue.Get()
					switch {
					case q.loading || q.view != p.view.Get():
						kit.Loading()
						return
					case q.failure != "":
						kit.EmptyState("TriangleAlert", viewName(q.view)+"读取失败", func() {
							kit.Button("重新读取", m.Reload, kit.ButtonOptions{Small: true})
						})
						return
					}
				}
				switch p.view.Get() {
				case viewCaptures:
					kit.EmptyState("CircleDashed", "没有待整理的捕获", nil)
				case viewJobs:
					kit.EmptyState("Layers", "没有排队的批次", nil)
				case viewLog:
					kit.EmptyState("ScrollText", "还没有整理记录", nil)
				default:
					if !p.m.Pending.Get().Ready {
						kit.Skeleton(6)
						return
					}
					kit.EmptyState("CircleCheck", "记忆很整洁", nil)
				}
			})
		}, func() {
			l := ui.List(p.items, func(it item) string { return it.Key }, func(it item, r ui.ListRow) { p.row(it, r) }).
				Select(p.cursor).SelectMany(p.chosen).Label("整理列表")
			l.Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
			kit.ChosenRows(l)
			p.list = l
		})
	})
	ui.Show(func() bool { return p.chosen.Len() > 1 }, func() { p.batchBar() })
	kit.ListFoot(func() {
		ui.Dynamic(func() {
			ss := m.SyncStatus.Get()
			switch {
			case m.SyncBusy.Get() != "" || ss.Running:
				kit.Spinner(13)
				ui.Text("正在整理").Style(kit.Small)
				kit.LinkButton("", "取消", func() {
					if m.SyncCancel != nil {
						m.SyncCancel()
					}
				})
			default:
				ui.Text("上次整理 " + kit.Ago(ss.LastSyncAt)).Style(kit.Faint)
			}
			if pd := m.Pending.Get(); pd.Ready {
				ui.Text("· 上次体检 " + kit.Ago(pd.At)).Style(kit.Faint)
			}
		})
	}, m.HelpOpen, m.SettingsOpen)
}

// pendingHead is the top of the pending tab: the filter, the kinds, and the counts.
func (p *page) pendingHead() {
	kit.FilterBar(p.query, "筛选发现…", p.active, func() {
		kit.BarButton("RefreshCw", "重新体检", func() { p.m.RefreshPending(); kit.Note(p.c, "已重新体检") }, nil)
	})
	kindChip := ui.NewSignal(kindOf(p.view.Peek()))
	ui.Watch(func() string { return kindOf(p.view.Get()) }, func(k, _ string) { kindChip.Set(k) })
	ui.Watch(kindChip.Get, func(k, _ string) {
		if k == kindOf(p.view.Peek()) {
			return
		}
		if k == "" {
			p.setView(viewAll)
		} else {
			p.setView(kindPrefix + k)
		}
	})
	kit.ChipBar(kindChip, func() []kit.ChipOption {
		out := []kit.ChipOption{{Key: "", Label: "全部", Count: func() string { return fmt.Sprint(len(p.findings())) }}}
		for _, k := range kindOrder {
			c := p.count(func(f model.Finding) bool { return f.Kind == k })
			if c == 0 && kindOf(p.view.Get()) != k {
				continue
			}
			tone := theme.Danger
			if model.GroupOf(k) == model.GroupBatch {
				tone = theme.Success
			}
			out = append(out, kit.ChipOption{Key: k, Label: findingNames[k], Count: func() string { return fmt.Sprint(c) },
				Tone: func() s.Color { return tone }})
		}
		return out
	})
	kit.MetaRow(func() {
		ui.Text(func() string {
			return fmt.Sprintf("逐条核对 %d · 可批量 %d", p.count(func(f model.Finding) bool { return f.Group == model.GroupReview }),
				p.count(func(f model.Finding) bool { return f.Group == model.GroupBatch }))
		}).Style(kit.OneLine)
	}, func() {
		ui.Show(func() bool { return p.project.Get() != "" }, func() {
			kit.LinkButton("X", func() string { return "项目：" + p.m.ScopeName(p.project.Get()) }, func() { p.project.Set("") })
		})
		ui.Show(func() bool { return p.batchable() > 1 }, func() {
			kit.LinkButton("SquareCheck", "全选可批量", func() {
				var keys []string
				for _, it := range p.items.Peek() {
					if it.What == "finding" && it.Finding.Group == model.GroupBatch {
						keys = append(keys, it.Key)
					}
				}
				p.chosen.Replace(keys...)
			})
		})
	})
}

// backgroundHead is the top of the background tab: the state of the consolidation, its actions, and
// which of its lists shows.
func (p *page) backgroundHead() {
	m := p.m
	count := func(n int64) string {
		if m.SyncStatus.Get().LoadError != "" {
			return "—"
		}
		return fmt.Sprint(n)
	}
	ui.Column().Style(s.Gap(10), s.Padding(12, 14), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Line)).Children(func() {
		ui.Row().Style(kit.Line, s.Gap(18), s.Wrap(true), s.GapY(6)).Children(func() {
			stat := func(label string, v func() string, tone func() s.Color) {
				ui.Column().Style(s.Gap(2)).Children(func() {
					ui.Text(v).Style(s.Font(theme.Mono), s.FontSize(18), s.FontWeight(s.Semibold), s.TextColor(tone))
					ui.Text(label).Style(kit.Faint)
				})
			}
			ink := func() s.Color { return theme.Ink }
			stat("待整理捕获", func() string { return count(m.SyncStatus.Get().PendingCaptures) }, ink)
			stat("排队批次", func() string { return count(m.SyncStatus.Get().PendingJobs) }, ink)
			stat("挂起批次", func() string { return count(m.SyncStatus.Get().PausedJobs) }, func() s.Color {
				if m.SyncStatus.Get().PausedJobs > 0 {
					return theme.Warning
				}
				return theme.Ink
			})
			stat("整理模型", func() string {
				if m.SyncStatus.Get().LoadError != "" {
					return "未知"
				}
				if m.SyncStatus.Get().LLMError != "" {
					return "未就绪"
				}
				return "就绪"
			}, func() s.Color {
				if m.SyncStatus.Get().LoadError != "" || m.SyncStatus.Get().LLMError != "" {
					return theme.Warning
				}
				return theme.Success
			})
		})
		ui.Row().Style(kit.Line, s.Gap(6)).Children(func() {
			p.syncButton(false)
			ui.Show(func() bool { return m.SyncStatus.Get().RetryableJobs() > 0 }, func() {
				kit.Button("恢复挂起", func() { p.runSync(true) }, kit.ButtonOptions{Icon: "RotateCcw"}).Disabled(func() bool { return m.SyncBlocked() }).Tooltip("恢复可重试的批次，跳过待核对批次")
			})
		})
	})
	sub := ui.NewSignal(p.view.Peek())
	ui.Watch(p.view.Get, func(v, _ string) {
		if modeOf(v) == modeBackground {
			sub.Set(v)
		}
	})
	ui.Watch(sub.Get, func(v, _ string) {
		if v != p.view.Peek() {
			p.setView(v)
		}
	})
	kit.ChipBar(sub, func() []kit.ChipOption {
		ss := m.SyncStatus.Get()
		return []kit.ChipOption{
			{Key: viewLog, Label: "整理日志"},
			{Key: viewCaptures, Label: "待整理捕获", Count: func() string { return count(ss.PendingCaptures) }},
			{Key: viewJobs, Label: "整理批次", Count: func() string { return count(ss.PendingJobs + ss.PausedJobs) }},
		}
	})
	ui.Show(func() bool { return p.queue.Get().limited && p.view.Get() != viewLog }, func() {
		kit.MetaRow(func() {
			ui.Text(fmt.Sprintf("仅显示前 %d 项", queueLimit)).Style(kit.OneLine)
		}, nil)
	})
	ui.Show(func() bool { return p.view.Get() == viewLog && p.queue.Get().failure == "" }, func() {
		kit.MetaRow(func() {
			ui.Text(func() string {
				if p.queue.Get().limited {
					return fmt.Sprintf("最近 %d 条中显示 %d 条", queueLimit, len(p.items.Get()))
				}
				return fmt.Sprintf("%d 条记录", len(p.items.Get()))
			}).Style(kit.OneLine)
		}, func() {
			ui.Segmented(p.level, "全部", "警告", "错误").Label("日志级别")
		})
	})
}

// batchable counts the rows of the list that can be handled in a batch.
func (p *page) batchable() int {
	n := 0
	for _, it := range p.items.Get() {
		if it.What == "finding" && it.Finding.Group == model.GroupBatch {
			n++
		}
	}
	return n
}

func (p *page) row(it item, r ui.ListRow) {
	chosen := r.Selected
	muted := func(c s.Color) s.Attr { return kit.OnRow(chosen, c, theme.OnSelectedMuted) }
	line2 := func(_, text string, _ s.Color) {
		ui.Text(text).Style(s.FontSize(theme.TextSM), kit.OneLine, muted(theme.InkMuted))
	}
	title := func(text string, when string) {
		ui.Row().Style(s.Align(s.Start), s.Gap(8)).Children(func() {
			ui.Text(text).Style(s.FontSize(theme.TextBase), s.FontWeight(s.Medium), s.LineHeight(1.45), s.MaxLines(2), kit.Fill)
			if when != "" {
				ui.Text(when).Style(s.FontSize(theme.TextSM), kit.NoWrap, muted(theme.InkFaint))
			}
		})
	}
	icon, tone := "Layers", theme.InkSoft
	switch it.What {
	case "finding":
		icon, tone = findingIcons[it.Finding.Kind], theme.Danger
		if it.Finding.Group == model.GroupBatch {
			tone = theme.Success
		}
	case "capture":
		icon, tone = "CircleDashed", theme.Info
	case "job":
		icon, tone = "Layers", theme.Warning
	case "log":
		icon, tone = "ScrollText", levelTone(it.Log.Level)
	case "slim":
		icon, tone = "WandSparkles", theme.Info
	}
	ui.Row().Style(s.Align(s.Start), s.Gap(10), s.Width(s.Fill)).Children(func() {
		if it.What == "capture" {
			kit.RowPicture(kit.ClientImage(it.Capture.Host), icon, tone)
		} else {
			kit.RowIcon(icon, tone)
		}
		ui.Column().Style(kit.Fill, s.Gap(4)).Children(func() { p.rowBody(it, r, title, line2, muted) })
	})
}

func (p *page) rowBody(it item, r ui.ListRow, title func(string, string), line2 func(string, string, s.Color), muted func(s.Color) s.Attr) {
	switch it.What {
	case "finding":
		f := it.Finding
		r.Element().ContextMenu(func(mn *ui.Menu) { p.findingMenu(mn, f) })
		title(findingTitle(f), "")
		tone := theme.Danger
		if f.Group == model.GroupBatch {
			tone = theme.Success
		}
		line2(findingIcons[f.Kind], findingNames[f.Kind]+" · "+p.impact(f), tone)
	case "capture":
		c := it.Capture
		title(clip(c.Text, 120), kit.Ago(time.Unix(c.CreatedAt, 0)))
		role := "用户"
		if c.Role == "assistant" {
			role = "助手"
		}
		line2("Folder", c.ProjectName+" · "+c.Host+" · "+role, theme.InkMuted)
	case "job":
		j := it.Job
		title(fmt.Sprintf("批次 #%d · %d 条消息", j.ID, j.Messages), "")
		ui.Dynamic(func() {
			state := jobState(j, p.m.SyncBlocked())
			line2("Layers", state+" · "+strings.Join(j.Projects, "、"), theme.Warning)
		})
	case "log":
		e := it.Log
		title(kindName(e.Kind)+func() string {
			if e.Project != "" {
				return " · " + e.Project
			}
			return ""
		}(), logWhen(e))
		if e.Detail != "" {
			ui.Text(e.Detail).Style(s.FontSize(theme.TextSM), s.MaxLines(2), muted(theme.InkMuted))
		}
		r.Element().ContextMenu(func(mn *ui.Menu) {
			mn.Item("复制详情").OnClick(func() { p.c.WriteClipboard(logText(e)) })
		})
	case "slim":
		if it.Scope == "" {
			title("全部项目", "")
			line2("Layers", "所有有记忆的项目，含全局档案", theme.InkMuted)
		} else {
			pr, _ := p.m.Project(it.Scope)
			title(pr.Name, "")
			line2("Folder", fmt.Sprintf("%d 条记忆", pr.ActiveFacts), theme.InkMuted)
		}
	}
}

func findingTitle(f model.Finding) string {
	if f.Kind == app.FindingRegistry {
		return f.Registry.Name
	}
	if len(f.Facts) > 0 {
		return f.Facts[0].Content
	}
	return findingNames[f.Kind]
}

// impact says in a few words what the finding is about.
func (p *page) impact(f model.Finding) string {
	where := ""
	if len(f.Facts) > 0 {
		where = p.m.ScopeName(scopeOfRef(f.Facts[0]))
	}
	switch f.Kind {
	case app.FindingNearDuplicate:
		return fmt.Sprintf("%d 条近似 · %s", len(f.Facts), where)
	case app.FindingTooLong:
		return fmt.Sprintf("%d 字，超出 %d 字 · %s", runes(f.Facts[0].Content), runes(f.Facts[0].Content)-app.MaxFactRunes, where)
	case app.FindingExpiredPlanned:
		days := int(time.Since(time.Unix(f.Facts[0].ExpiresAt, 0)).Hours() / 24)
		return fmt.Sprintf("已过期 %d 天 · %s", max(days, 0), where)
	case app.FindingLowAdoption:
		return fmt.Sprintf("注入 %d 次 · 采纳 %d 次 · %s", f.Facts[0].Recalled, f.Facts[0].Used, where)
	case app.FindingRegistry:
		return pruneReason(f.Registry.Reason) + " · " + f.Registry.Root
	}
	return where
}

func scopeOfRef(r app.FactRef) string {
	if r.Scope == "global" || r.ProjectKey == "" {
		return app.GlobalKey
	}
	return r.ProjectKey
}

func runes(s string) int { return len([]rune(strings.TrimSpace(s))) }

func pruneReason(r string) string {
	if r == "ephemeral" {
		return "临时目录"
	}
	return "目录已不存在"
}

// chosenFindings are the findings of the rows chosen.
func (p *page) chosenFindings() []model.Finding {
	var out []model.Finding
	for _, it := range p.items.Peek() {
		if it.What == "finding" && p.chosen.PeekHas(it.Key) {
			out = append(out, it.Finding)
		}
	}
	return out
}

func (p *page) batchBar() {
	kit.BatchBar(func() string { return fmt.Sprintf("已选 %d 条", p.chosen.Len()) }, func() {
		ui.Show(func() bool {
			return slices.ContainsFunc(p.chosenFindings(), func(f model.Finding) bool { return f.Kind == app.FindingExpiredPlanned })
		}, func() {
			kit.Button("续期", func() { p.batchVerify() }, kit.ButtonOptions{Small: true, Icon: "BadgeCheck"})
		})
		kit.Button("遗忘", func() { p.batchForget() }, kit.ButtonOptions{Small: true, Variant: kit.Danger, Icon: "Trash2"})
		kit.Button("忽略", func() { p.batchDismiss() }, kit.ButtonOptions{Small: true, Icon: "EyeOff"})
		kit.IconButton("X", "取消选择", func() { p.chosen.Replace(p.cursor.Peek()) }, kit.ButtonOptions{Small: true})
	})
}

// shortcuts are the page's keys: J/K move, A applies, E edits then applies, D dismisses.
func (p *page) shortcuts() {
	m := p.m
	free := func() bool {
		return p.active() && !m.SettingsOpen.Peek() && !m.HelpOpen.Peek() && !m.RecallOpen.Peek() && !p.pruneOpen.Peek()
	}
	reading := func() bool { return free() && !p.editing.Peek() }
	ui.Shortcut(0, ui.KeyJ, func() {
		if reading() {
			p.move(1)
		}
	})
	ui.Shortcut(0, ui.KeyK, func() {
		if reading() {
			p.move(-1)
		}
	})
	ui.Shortcut(0, ui.KeyA, func() {
		if reading() && p.subject.Peek().What == "finding" {
			p.apply(p.subject.Peek().Finding)
		}
	})
	ui.Shortcut(0, ui.KeyE, func() {
		if reading() && p.subject.Peek().What == "finding" {
			p.edit(p.subject.Peek().Finding)
		}
	})
	ui.Shortcut(0, ui.KeyD, func() {
		if reading() && p.subject.Peek().What == "finding" {
			p.dismiss(p.subject.Peek().Finding)
		}
	})
	ui.Shortcut(0, ui.KeyEscape, func() {
		if !free() {
			return
		}
		switch {
		case p.editing.Peek():
			p.editing.Set(false)
		case p.fullscreen.Peek():
			p.fullscreen.Set(false)
		case p.chosen.PeekLen() > 1:
			p.chosen.Replace(p.cursor.Peek())
		}
	})
}

// detail is the review desk.
func (p *page) detail() {
	ui.DynamicOn(func() string { return p.subject.Get().Key }, func(string) {
		it := p.subject.Peek()
		switch it.What {
		case "finding":
			p.findingDetail(it.Finding)
		case "capture":
			p.captureDetail(it.Capture)
		case "job":
			p.jobDetail(it.Job)
		case "log":
			p.logDetail(it.Log)
		case "slim":
			p.slimDetail(it.Scope)
		default:
			ui.Dynamic(func() {
				if modeOf(p.view.Get()) == modeBackground {
					q := p.queue.Get()
					if q.failure != "" {
						kit.Empty("TriangleAlert", "无法读取"+viewName(q.view), q.failure)
					} else if q.loading {
						kit.Loading()
					} else {
						kit.Empty("Layers", "没有选中的记录", "")
					}
					return
				}
				if p.m.SyncStatus.Get().LoadError != "" {
					kit.EmptyState("TriangleAlert", "无法读取整理状态", func() {
						kit.Button("重新读取", p.m.Reload, kit.ButtonOptions{Small: true})
					})
					return
				}
				p.overview()
			})
		}
	})
}

// overview is the detail with nothing chosen: the model, the queues, the last runs.
func (p *page) overview() {
	m := p.m
	ui.Column().Style(kit.Fill, s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(16), s.Padding(24)).Children(func() {
		kit.Icon("CircleCheck", 28).Style(s.TextColor(theme.Success))
		ui.Text("没有待处理的问题").Style(kit.Heading)
		ui.Column().Style(s.Gap(6), s.Width(320)).Children(func() {
			line := func(label string, v func() string, tone func() s.Color) {
				ui.Row().Style(kit.Spread).Children(func() {
					ui.Text(label).Style(kit.Small)
					ui.Text(v).Style(s.FontSize(theme.TextSM), s.TextColor(tone))
				})
			}
			ink := func() s.Color { return theme.Ink }
			line("整理模型", func() string {
				if m.SyncStatus.Get().LLMError != "" {
					return "未就绪"
				}
				return "已就绪"
			}, func() s.Color {
				if m.SyncStatus.Get().LLMError != "" {
					return theme.Warning
				}
				return theme.Success
			})
			line("待整理", func() string {
				ss := m.SyncStatus.Get()
				return fmt.Sprintf("%d 条捕获 · %d 个批次", ss.PendingCaptures, ss.PendingJobs)
			}, ink)
			line("上次整理", func() string { return kit.Ago(m.SyncStatus.Get().LastSyncAt) }, ink)
			line("上次体检", func() string { return kit.Ago(m.Pending.Get().At) }, ink)
		})
	})
}
