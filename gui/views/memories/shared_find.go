package memories

import (
	"context"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

const findLimit = 10

// Only the identifying fields survive a trip to the evidence page. Resolve
// them against fresh results before opening a document again.
func findIdentity(hit app.SharedFindHit) app.SharedFindHit {
	return app.SharedFindHit{
		Source: hit.Source, ID: hit.ID, Grant: hit.Grant, Ref: hit.Ref,
		Session: hit.Session, MessageID: hit.MessageID, Version: hit.Version,
		CharOffset: hit.CharOffset, ProjectKey: hit.ProjectKey,
	}
}

func findDefaults(query string) app.SharedFindInput {
	return app.SharedFindInput{Query: strings.TrimSpace(query), Scope: "project", Limit: findLimit}
}

func findFiltered(q app.SharedFindInput) bool {
	return q.Source != "" || q.Agent != "" || q.PromptsOnly || q.Exact || q.IncludeDuplicates || q.Scope != "project"
}

// A prompts-only search temporarily narrows the selected source. Switching
// it off restores the previous choice, including a mixed-source search.
func effectiveFindSource(q app.SharedFindInput) string {
	if q.PromptsOnly {
		return "history"
	}
	return q.Source
}

func findSetSource(q *app.SharedFindInput, source string) {
	q.Source = source
	if source == "" || source == "memory" {
		q.Agent = ""
	}
	if source == "memory" {
		q.Scope = "project"
	}
	if source != "history" {
		q.PromptsOnly = false
	}
	if source != "" && source != "history" {
		q.Exact = false
		q.IncludeDuplicates = false
	}
}

func findSource(key string) string {
	switch key {
	case "memory":
		return "记忆"
	case "fact":
		return "生效事实"
	case "profile":
		return "开场档案"
	case "native":
		return "原生记忆"
	case "history":
		return "历史会话"
	case "":
		return "全部来源"
	default:
		return key
	}
}

// SearchTarget keeps snippets out of navigation state. A transcript can
// jump directly to its message and still return to the original result.
func (pr SearchWorkspace) SearchTarget(query, source string, hit app.SharedFindHit) model.Target {
	key := pr.Key
	if key == "" {
		key = app.GlobalKey
	}
	ref := model.SearchRoute{Source: source, Hit: findIdentity(hit)}
	t := model.Target{Page: model.PageMemories, View: "unified", Project: key, Query: query, Find: &ref}
	if hit.Source == "history" {
		t.Page, t.View, t.Item = model.PageHistory, "from-unified", hit.Session
		t.MessageID, t.CharOffset = hit.MessageID, hit.CharOffset
	}
	return t
}

func (w *sharedScope) find() {
	// A global view cannot silently widen the selected workspace to every
	// conversation. Broader history access always requires a separate choice.
	query := strings.TrimSpace(w.findQuery.Peek())
	if w.pendingFind != nil {
		w.findState = findDefaults(query)
		findSetSource(&w.findState, w.pendingFind.Source)
		w.findSelection = w.pendingFind.Hit
		w.pendingFind = nil
	} else if w.findState.Limit == 0 || w.findState.Query != query {
		w.findState = findDefaults(query)
		w.findSelection = app.SharedFindHit{}
	}
	draft := ui.NewSignal(query)
	in := ui.NewSignal(w.findState)
	retry := ui.NewSignal(0)
	grouped := ui.NewSignal(w.findGrouped)
	setQuery := func(q app.SharedFindInput) {
		w.findState = q
		w.findSelection = app.SharedFindHit{}
		w.findQuery.Set(q.Query)
		in.Set(q)
	}
	apply := func(fn func(*app.SharedFindInput)) {
		q := in.Peek()
		fn(&q)
		q.Query = strings.TrimSpace(draft.Peek())
		q.Offset = 0
		if q != in.Peek() {
			setQuery(q)
		}
	}
	submit := func() {
		q := in.Peek()
		text := strings.TrimSpace(draft.Peek())
		if text == q.Query {
			if text != "" {
				retry.Set(retry.Peek() + 1)
			}
			return
		}
		q.Query, q.Offset = text, 0
		setQuery(q)
	}
	// SearchField's built-in clear button and Escape both update the draft.
	// Clearing must cancel the request too, without searching every keystroke.
	ui.Watch(draft.Get, func(text, _ string) {
		if strings.TrimSpace(text) == "" && in.Peek().Query != "" {
			submit()
		}
	})
	reset := func() { apply(func(q *app.SharedFindInput) { *q = findDefaults("") }) }
	ui.Row().Style(kit.Line, s.Padding(12, 18, 8), s.Gap(8)).Children(func() {
		field := kit.SearchField(draft).Placeholder("搜索记忆、原生记忆和历史会话")
		field.Label("统一检索关键词")
		field.Style(kit.Fill)
		field.OnSubmit(submit)
		// A direct hit opens the reader. Focusing the input here makes
		// Escape clear the query instead of returning to the same list.
		openingHit := w.findSelection.Source != ""
		ui.Watch(w.focusFind.Get, func(_, _ int) {
			if !openingHit {
				field.Focus()
			}
			openingHit = false
		})
		kit.Button("检索", submit, kit.ButtonOptions{Icon: "Search", Variant: kit.Primary}).
			Disabled(func() bool { return strings.TrimSpace(draft.Get()) == "" }).
			Tooltip("回车检索，重复提交可刷新当前页")
		ui.Show(func() bool { return findFiltered(in.Get()) }, func() {
			kit.Button("重置筛选", reset, kit.ButtonOptions{Small: true, Variant: kit.Ghost})
		})
	})
	w.findFilters(in, apply)
	ui.Box().Style(kit.Divider)
	searchDraftHint(draft, func() string { return in.Get().Query })
	type request struct {
		Query app.SharedFindInput
		Retry int
	}
	sharedLoad(func() request { return request{in.Get(), retry.Get()} }, func(ctx context.Context, r request) (app.SharedFindPage, error) {
		q := r.Query
		q.Source = effectiveFindSource(q)
		if q.Query == "" || w.key == "" && q.Scope == "project" && q.Source == "history" {
			return app.SharedFindPage{}, nil
		}
		return w.api.WithHistoryScope(q.Scope).WithNativeScope(q.Scope).Find(ctx, q)
	}, func(page app.SharedFindPage) {
		w.findPage(in.Peek(), page, grouped, setQuery)
	})
}

func (w *sharedScope) findFilters(in *ui.Signal[app.SharedFindInput], apply func(func(*app.SharedFindInput))) {
	ui.Row().Style(kit.Line, s.Padding(0, 18, 10), s.Gap(6), s.Wrap(true)).Children(func() {
		menuButton := kit.ButtonOptions{Small: true, Icon: "ChevronDown"}
		kit.Button(func() string {
			q := in.Get()
			q.Source = effectiveFindSource(q)
			if q.Agent != "" && q.Source == "" {
				return "原生记忆与会话"
			}
			return findSource(q.Source)
		}, nil, menuButton).PopoverMenuButton(func(menu *ui.Menu) {
			for _, key := range []string{"", "memory", "native", "history"} {
				menu.Item(findSource(key)).Radio(effectiveFindSource(in.Peek()) == key).OnClick(func() {
					apply(func(q *app.SharedFindInput) { findSetSource(q, key) })
				})
			}
		})
		hasClients := func() bool { src := in.Get().Source; return src == "" || src == "history" || src == "native" }
		hasHistory := func() bool { src := in.Get().Source; return src == "" || src == "history" }
		ui.Show(hasClients, func() {
			kit.Button(func() string {
				if key := in.Get().Agent; key != "" {
					return clientName(key)
				}
				return "全部客户端"
			}, nil, menuButton).PopoverMenuButton(func(menu *ui.Menu) {
				selectClient := func(key string) { apply(func(q *app.SharedFindInput) { q.Agent = key }) }
				menu.Item("全部客户端").Radio(in.Peek().Agent == "").OnClick(func() { selectClient("") })
				for _, client := range app.ListMemoryClients() {
					menu.Item(client.Label).Radio(in.Peek().Agent == client.Agent).OnClick(func() { selectClient(client.Agent) })
				}
			})
			w.readScopePicker(func() string { return in.Get().Scope }, func() string { return effectiveFindSource(in.Get()) }, func(key string) { apply(func(q *app.SharedFindInput) { q.Scope = key }) })
		})
		ui.Show(hasHistory, func() {
			toggle := func(name string, on func() bool, change func(*app.SharedFindInput)) ui.Element {
				return kit.Button(name, func() { apply(change) }, kit.ButtonOptions{Small: true, Variant: kit.Ghost}).Checked(on).Style(s.When(on, s.Background(theme.Selected), s.TextColor(theme.OnSelected)))
			}
			toggle("会话精确匹配", func() bool { return in.Get().Exact }, func(q *app.SharedFindInput) { q.Exact = !q.Exact })
			toggle("只看我的提问", func() bool { return in.Get().PromptsOnly }, func(q *app.SharedFindInput) {
				q.PromptsOnly = !q.PromptsOnly
			})
			toggle("含会话副本", func() bool { return in.Get().IncludeDuplicates }, func(q *app.SharedFindInput) {
				q.IncludeDuplicates = !q.IncludeDuplicates
			}).Tooltip("同时检索客户端和子代理副本中保留的消息，不改变提炼范围。")
		})
	})
}

func (w *sharedScope) findPage(q app.SharedFindInput, page app.SharedFindPage, grouped *ui.Signal[bool], setQuery func(app.SharedFindInput)) {
	if effectiveFindSource(q) == "history" && w.key == "" && q.Scope == "project" {
		kit.EmptyState("History", "请选择项目或切换到全部会话", nil)
		return
	}
	if q.Query == "" {
		kit.EmptyState("Search", "输入关键词，按回车检索", nil)
		return
	}
	if page.DiscoveryIncomplete {
		kit.Notice("TriangleAlert", theme.Warning, func() string { return "部分原生来源未能确认，请核实后刷新" }, nil)
	}
	if len(page.Unavailable) > 0 {
		var names []string
		for _, key := range page.Unavailable {
			names = append(names, findSource(key))
		}
		ui.Row().Style(kit.Line, s.Padding(6, 18), s.Gap(8), s.Wrap(true)).Children(func() {
			ui.Text("部分结果不可用 · "+strings.Join(names, "、")).Style(kit.Small, kit.Fill, s.TextColor(theme.Warning))
			counts, shown := map[string]int{}, map[string]int{}
			for _, gap := range page.NativeGaps {
				if gap.NextScanOffset > 0 {
					counts[gap.Agent]++
				}
			}
			for _, gap := range page.NativeGaps {
				if gap.NextScanOffset > 0 && page.NextOffset == 0 {
					shown[gap.Agent]++
					name := clientName(gap.Agent)
					if counts[gap.Agent] > 1 {
						name += fmt.Sprintf(" · 来源 %d", shown[gap.Agent])
					}
					kit.Button("继续扫描 "+name, func() {
						w.libraryScope = q.Scope
						w.resumeNative = app.SharedNativeInput{Agent: gap.Agent, Grant: gap.Grant, Query: q.Query, ScanOffset: gap.NextScanOffset}
						w.agent.Set(gap.Agent)
						w.tab.Set(sharedNative)
					}, kit.ButtonOptions{Small: true})
				}
			}
		})
	}
	if len(page.Items) == 0 && q.Offset == 0 {
		w.findSelection = app.SharedFindHit{}
		title := "没有匹配项，请调整关键词或来源"
		if page.DiscoveryIncomplete {
			title = "已核实的来源暂无匹配项"
		}
		if len(page.Unavailable) > 0 {
			title = "部分来源不可用，其他来源没有匹配项"
			for _, gap := range page.NativeGaps {
				if gap.NextScanOffset > 0 {
					title = "当前批次没有匹配项，可继续扫描原生来源"
					break
				}
			}
		}
		kit.EmptyState("Search", title, func() {
			if !q.PromptsOnly && (q.Source == "" || q.Source == "native") {
				kit.Button("查看可用来源", func() { w.tab.Set(sharedGrants) })
			}
		})
		return
	}
	if len(page.Items) == 0 {
		w.findSelection = app.SharedFindHit{}
		kit.EmptyState("Search", "本页已无匹配项", func() {
			kit.Button("返回第一页", func() { q.Offset = 0; setQuery(q) })
		})
		resultPager(q.Offset, 0, q.Limit, 0, func(next int) { q.Offset = next; setQuery(q) })
		return
	}
	index := -1
	for i, hit := range page.Items {
		if findIdentity(hit) == w.findSelection {
			index = i
			break
		}
	}
	if index < 0 {
		w.findSelection = app.SharedFindHit{}
	}
	selected := ui.NewSignal(index)
	ui.Row().Style(kit.Fill, s.Width(s.Fill), s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(s.Width(s.Percent(38)), s.MinWidth(245), s.MaxWidth(390), s.NoShrink(true), s.BorderWidth(0, 1, 0, 0), s.BorderColor(theme.Line), s.Background(theme.Rail)).Children(func() {
			w.findRows(page.Items, selected, grouped)
			resultPager(q.Offset, len(page.Items), q.Limit, page.NextOffset, func(next int) { q.Offset = next; setQuery(q) })
		})
		ui.Column().Style(kit.Fill, s.MinWidth(0)).Children(func() {
			ui.DynamicOn(selected.Get, func(i int) {
				if i < 0 {
					kit.EmptyState("BookOpen", "选择一项查看原文或依据", nil)
					return
				}
				w.withNativeScope(q.Scope).result(page.Items[i], func() {
					w.findSelection = app.SharedFindHit{}
					selected.Set(-1)
				})
			})
		})
	})
}

// SearchCaption keeps source labels and match quality consistent in both views.
func SearchCaption(hit app.SharedFindHit, projectName func(string) string) (string, string) {
	sub := findSource(hit.Source)
	if hit.Agent != "" {
		sub += " · " + clientName(hit.Agent)
	}
	if hit.Source == "native" {
		sub += " · " + projectName(hit.ProjectKey) + " · " + nativeKind(hit.Kind)
	} else if hit.Source == "fact" || hit.Source == "history" && hit.ProjectKey != "" {
		sub += " · " + projectName(hit.ProjectKey)
	}
	if hit.Relaxed {
		sub += " · 近似匹配"
	}
	title := hit.Snippet
	if title == "" {
		title = hit.Title
	}
	if hit.Source == "profile" {
		title = strings.TrimPrefix(strings.TrimSpace(title), "# ")
	}
	return title, sub
}

// Group only this page. Keep the original index as the selection key so
// regrouping never opens another result or fetches additional documents.
func (w *sharedScope) findRows(items []app.SharedFindHit, selected *ui.Signal[int], grouped *ui.Signal[bool]) {
	var order []string
	groups := map[string][]int{}
	for i, hit := range items {
		group := hit.Source
		if group == "profile" || group == "fact" {
			group = "memory"
		}
		if len(groups[group]) == 0 {
			order = append(order, group)
		}
		groups[group] = append(groups[group], i)
	}
	if len(order) > 1 {
		ui.Row().Style(kit.Line, s.Padding(6, 12, 0), s.Gap(6)).Children(func() {
			ui.Text(fmt.Sprintf("本页 %d 类来源", len(order))).Style(kit.Small, kit.Fill)
			kit.Button("按来源分组", func() {
				w.findGrouped = !grouped.Peek()
				grouped.Set(w.findGrouped)
			}, kit.ButtonOptions{Small: true, Variant: kit.Ghost}).
				Checked(grouped.Get).Style(s.When(grouped.Get, s.Background(theme.Selected), s.TextColor(theme.OnSelected)))
		})
	}
	ui.DynamicOn(grouped.Get, func(bySource bool) {
		ui.ScrollView().Style(kit.Fill, s.Padding(8), s.Gap(4)).Children(func() {
			row := func(i int) {
				hit := items[i]
				title, sub := SearchCaption(hit, w.projectName)
				draw := func() {
					sharedRow(title, sub, hit.Agent, func() bool { return selected.Get() == i }, func() {
						w.findSelection = findIdentity(hit)
						selected.Set(i)
					})
				}
				if selected.Peek() == i {
					ui.Column().Style(s.Width(s.Fill)).Children(draw).ScrollIntoView(ui.ScrollIntoViewOptions{})
				} else {
					draw()
				}
			}
			if !bySource || len(order) < 2 {
				for i := range items {
					row(i)
				}
				return
			}
			for _, src := range order {
				ui.Text(fmt.Sprintf("%s · %d", findSource(src), len(groups[src]))).Style(kit.Label, s.Padding(8, 10, 2))
				for _, i := range groups[src] {
					row(i)
				}
			}
		})
	})
}

func resultPager(start, count, step, next int, move func(int)) {
	ui.Row().Style(kit.Line, s.Padding(8, 12), s.Gap(6), s.BorderWidth(1, 0, 0, 0), s.BorderColor(theme.Line)).Children(func() {
		label := fmt.Sprintf("第 %d–%d 条", start+1, start+count)
		if count == 0 {
			label = "本页为空"
		}
		ui.Text(label).Style(kit.Small, kit.Fill)
		if start > 0 {
			kit.Button("上一页", func() { move(max(0, start-step)) }, kit.ButtonOptions{Small: true})
		}
		if next > start {
			kit.Button("下一页", func() { move(next) }, kit.ButtonOptions{Small: true})
		}
	})
}

func (w *sharedScope) result(hit app.SharedFindHit, closeReader func()) {
	switch hit.Source {
	case "fact":
		sharedLoad(nil, func(ctx context.Context, _ int) (app.SharedFactPage, error) {
			return w.api.Search(ctx, app.SharedSearchInput{ID: hit.ID, Limit: 1})
		}, func(page app.SharedFactPage) {
			if len(page.Items) != 1 || hit.Version != "" && hit.Version != page.Items[0].Version {
				kit.EmptyState("RefreshCw", "记忆已变化，请刷新后重试", nil)
				return
			}
			w.fact(page.Items[0])
		})
	case "native":
		w.withSettings(func(cfg app.SharedSettings) {
			for _, g := range cfg.Grants {
				if g.ID == hit.Grant {
					item := app.SharedNativeItem{Ref: hit.Ref, Title: hit.Title, Kind: hit.Kind, Agent: g.Agent, UpdatedAt: hit.UpdatedAt, Version: hit.Version, CharOffset: hit.CharOffset}
					w.nativeReader(g, item, cfg.Enabled, nil, closeReader)
					return
				}
			}
			kit.EmptyState("RefreshCw", "这个来源已不可用，请刷新", nil)
		})
	case "profile":
		w.profileAt(hit.CharOffset)
	case "history":
		ui.ScrollView().Style(kit.Fill, s.Padding(20), s.Gap(12)).Children(func() {
			project := "未归属项目"
			if hit.ProjectKey != "" {
				project = w.projectName(hit.ProjectKey)
			}
			kit.ClientMeta(hit.Agent, clientName(hit.Agent)+" · "+project+" · "+sharedTime(hit.UpdatedAt))
			ui.Text(hit.Title).Style(kit.Title, s.Width(s.Fill)).Selectable()
			if hit.Snippet != "" {
				sharedBlock("命中片段", hit.Snippet)
			}
			kit.Button("打开原会话", func() { w.openMessage(hit.Session, hit.MessageID, hit.CharOffset) }, kit.ButtonOptions{Icon: "History", Variant: kit.Primary})
			if w.key != "" && hit.ProjectKey == w.key {
				kit.Button("查看关联记忆", func() { w.trace.Set(app.SharedTraceInput{Session: hit.Session, MessageID: hit.MessageID}) }, kit.ButtonOptions{Icon: "Brain"})
			}
		})
	}
}

// Keep the committed query visible until the user submits the edited text.
func searchDraftHint(draft *ui.Signal[string], query func() string) {
	ui.Show(func() bool { q := query(); return q != "" && strings.TrimSpace(draft.Get()) != q }, func() {
		ui.Row().Style(kit.Line, s.Padding(4, 18), s.Gap(6)).Children(func() {
			ui.Text(func() string { return "当前结果来自「" + shortShared(query(), 32) + "」" }).Style(kit.Small, kit.Fill, kit.OneLine)
			kit.Button("恢复关键词", func() { draft.Set(ui.Untrack(query)) }, kit.ButtonOptions{Small: true, Variant: kit.Ghost})
		})
	})
}
