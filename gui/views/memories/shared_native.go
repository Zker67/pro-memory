package memories

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

// Keep only navigation choices while the project is open. Content and
// permissions are always read again from the scoped service.
type nativeViewState struct {
	filter          string
	discoveryAgent  string
	discoveryOffset int
	positions       map[string]nativePosition
}

type nativePosition struct {
	search       app.SharedNativeInput
	previous     []int
	ref, version string
	charOffset   int
	generation   int
}

func clientFilter(s string) string {
	return strings.Map(func(c rune) rune {
		switch c {
		case ' ', '-', '_', '/':
			return -1
		}
		return c
	}, strings.ToLower(strings.TrimSpace(s)))
}

func nativeKind(kind string) string {
	switch kind {
	case "document":
		return "自选文档"
	case "summary":
		return "平台摘要"
	case "instruction":
		return "指令文件"
	default:
		return "客户端记忆"
	}
}

func (w *sharedScope) clients(cfg app.SharedSettings) {
	grouped := make(map[string][]app.SharedGrant)
	for _, g := range cfg.Grants {
		grouped[g.Agent] = append(grouped[g.Agent], g)
	}
	clients := app.ListMemoryClients()
	if len(clients) == 0 {
		kit.EmptyState("BookOpen", "暂无客户端", nil)
		return
	}
	// Show clients with visible sources first. A source represents a
	// location, not a memory count, so never turn it into an item badge.
	slices.SortStableFunc(clients, func(a, b app.MemoryClient) int {
		if (len(grouped[a.Agent]) == 0) == (len(grouped[b.Agent]) == 0) {
			return 0
		}
		if len(grouped[a.Agent]) > 0 {
			return -1
		}
		return 1
	})
	current := func() string {
		if key := w.agent.Get(); key != "" {
			return key
		}
		return clients[0].Agent
	}
	ui.Row().Style(kit.Fill, s.Width(s.Fill), s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(s.Width(171), s.NoShrink(true), s.BorderWidth(0, 1, 0, 0), s.BorderColor(theme.Line), s.Background(theme.Rail)).Children(func() {
			filter := ui.NewSignal(w.nativeView.filter)
			ui.OnCleanup(func() { w.nativeView.filter = filter.Peek() })
			choose := func(key string) {
				if key != current() {
					pos := w.nativeView.positions[w.libraryScope+"/"+key]
					w.grantID.Set(pos.search.Grant)
					w.agent.Set(key)
				}
			}
			matches := func(cl app.MemoryClient, q string) bool {
				return strings.Contains(clientFilter(cl.Label), q) || strings.Contains(clientFilter(cl.Agent), q)
			}
			field := kit.SearchField(filter)
			field.Placeholder("筛选客户端").Label("筛选原生记忆客户端").Style(s.Margin(9, 8, 0), s.Height(30))
			field.OnSubmit(func() {
				q := clientFilter(filter.Peek())
				if w.busy.Peek() || q == "" {
					return
				}
				for _, cl := range clients {
					if matches(cl, q) {
						choose(cl.Agent)
						return
					}
				}
			})
			ui.DynamicOn(filter.Get, func(q string) {
				q = clientFilter(q)
				kit.NavColumn(func() {
					last := ""
					for _, cl := range clients {
						if !matches(cl, q) {
							continue
						}
						group := "未发现"
						if len(grouped[cl.Agent]) > 0 {
							group = "有资料"
						}
						if last != group {
							ui.Text(group).Style(kit.Label, s.Padding(7, 8, 5))
							last = group
						}
						kit.NavItem(kit.NavItemOptions{Label: cl.Label, Image: kit.ClientImage(cl.Agent), Icon: "Bot", Level: 1, Tip: cl.Label + " · " + cl.Hint,
							Selected: func() bool { return cl.Agent == current() },
							OnClick:  func() { choose(cl.Agent) },
						}).Disabled(w.busy.Get)
					}
					if last == "" {
						ui.Text("没有匹配的客户端").Style(kit.Small)
						kit.Button("清除筛选", func() { filter.Set("") }, kit.ButtonOptions{Small: true, Icon: "X"})
					}
				}, nil)
			})
		})
		ui.Column().Style(kit.Fill, s.MinWidth(0)).Children(func() {
			ui.DynamicOn(current, func(agent string) {
				for _, cl := range clients {
					if cl.Agent == agent {
						w.nativeClient(cl, grouped[agent], cfg.Enabled)
						return
					}
				}
			})
		})
	})
}

// Keep the identifying end of the path visible. The full location
// remains available on hover, via copy and in the permissions panel.
func sourceLocation(path string) string {
	dir := filepath.Dir(path)
	parent := filepath.Base(dir)
	if len([]rune(path)) <= 44 || dir == filepath.Dir(dir) {
		return path
	}
	return filepath.Join("…", parent, filepath.Base(path))
}

func (w *sharedScope) nativeClient(client app.MemoryClient, grants []app.SharedGrant, enabled bool) {
	adding := ui.NewSignal(false)
	addButton := func() {
		kit.Button("添加自定义来源", func() { adding.Set(true) }, kit.ButtonOptions{Icon: "Plus", Small: true}).Disabled(w.busy.Get)
	}
	ui.Show(adding.Get, func() {
		ui.ScrollView().Style(kit.Fill, s.Padding(16, 20, 20), s.Gap(12)).Children(func() {
			kit.LinkButton("Undo2", "返回原生记忆", func() { adding.Set(false) })
			w.grantForm(client)
		})
	}, func() {
		if len(grants) == 0 {
			kit.EmptyState("BookOpen", "未发现 "+client.Label+" 的原生记忆或指令", func() {
				kit.Button("刷新来源", w.reload, kit.ButtonOptions{Small: true, Icon: "RefreshCw"}).Disabled(w.busy.Get)
				addButton()
			})
			return
		}
		initial := ""
		for _, g := range grants {
			if g.ID == w.grantID.Peek() {
				initial = g.ID
			}
		}
		if len(grants) == 1 {
			initial = grants[0].ID
		}
		source := ui.NewSignal(initial)
		pick := func(id string) { w.grantID.Set(id); source.Set(id) }
		ui.Row().Style(kit.Line, s.Padding(10, 14, 8), s.Gap(8)).Children(func() {
			if len(grants) > 1 {
				kit.Button(func() string {
					for _, g := range grants {
						if g.ID == source.Get() {
							return shortShared(filepath.Base(g.Path), 24)
						}
					}
					return fmt.Sprintf("全部 %d 个来源", len(grants))
				}, nil, kit.ButtonOptions{Icon: "ChevronDown"}).PopoverMenuButton(func(menu *ui.Menu) {
					menu.Item("全部来源").Radio(source.Peek() == "").OnClick(func() { pick("") })
					for _, g := range grants {
						menu.Item(w.grantName(g) + " · " + g.Path).Radio(source.Peek() == g.ID).OnClick(func() { pick(g.ID) })
					}
				})
			}
			ui.DynamicOn(source.Get, func(id string) {
				for _, g := range grants {
					if g.ID != id {
						continue
					}
					access := ""
					if g.ProjectKey != "" && g.ProjectKey != w.key {
						access = "跨项目只读"
					} else if g.Writable {
						access = "CLI / MCP 可写"
					}
					if access != "" {
						access = " · " + access
					}
					ui.Text(w.projectName(g.ProjectKey)+access).Style(kit.Small, kit.NoWrap)
					ui.Text(sourceLocation(g.Path)).Style(kit.Small, kit.OneLine, kit.Fill).Tooltip(g.Path)
					kit.IconButton("Copy", "复制来源路径", func() { w.c.WriteClipboard(g.Path); kit.Note(w.c, "已复制来源路径") }, kit.ButtonOptions{Small: true, Variant: kit.Ghost})
					return
				}
				ui.Text(client.Label).Style(kit.Small, kit.OneLine, kit.Fill)
			})
			addButton()
		})
		w.nativeResults(client.Agent, grants, source, enabled)
	})
}

func (w *sharedScope) nativeResults(agent string, grants []app.SharedGrant, source *ui.Signal[string], enabled bool) {
	key := w.libraryScope + "/" + agent
	pos := w.nativeView.positions[key]
	if w.resumeNative.Grant != "" {
		pos = nativePosition{search: w.resumeNative}
		w.resumeNative = app.SharedNativeInput{}
	}
	if pos.search.Grant != source.Peek() || pos.search.Agent != agent {
		pos = nativePosition{}
	}
	offset, query := ui.NewSignal(pos.search.Offset), ui.NewSignal(pos.search.Query)
	scan := ui.NewSignal(pos.search.ScanOffset)
	previous := pos.previous
	if scan.Peek() > 0 && len(previous) == 0 {
		previous = []int{0}
	}
	// Refreshes also happen in source management while the reader is
	// unmounted. Never use an old version or offset after that boundary.
	if current := w.refresh.Peek(); pos.generation != current {
		pos.version, pos.charOffset, pos.generation = "", 0, current
	}
	ui.OnCleanup(func() {
		pos.search = app.SharedNativeInput{Agent: agent, Grant: source.Peek(), Offset: offset.Peek(), Query: query.Peek(), ScanOffset: scan.Peek()}
		pos.previous = previous
		w.nativeView.positions[key] = pos
	})
	reset := func() { previous = nil; pos.ref = ""; offset.Set(0); scan.Set(0) }
	retry := ui.NewSignal(0)
	activeSource := source.Peek()
	ui.Watch(source.Get, func(id, _ string) {
		if id != activeSource {
			activeSource = id
			reset()
		}
	})
	draft := ui.NewSignal(pos.search.Query)
	ui.Row().Style(kit.Line, s.Padding(0, 14, 10)).Children(func() {
		label := "搜索此来源的记忆"
		if len(grants) > 1 {
			label = "搜索所选来源"
		}
		submit := func() {
			text := strings.TrimSpace(draft.Peek())
			if text == query.Peek() {
				// A repeated submit must re-read the source even on page one.
				pos.ref = ""
				retry.Update(func(v int) int { return v + 1 })
				return
			}
			reset()
			query.Set(text)
		}
		search := kit.SearchField(draft)
		search.Placeholder(label).Label(label).Style(kit.Fill, s.Height(30))
		search.OnSubmit(submit)
		ui.Watch(draft.Get, func(next, _ string) {
			if strings.TrimSpace(next) == "" && query.Peek() != "" {
				submit()
			}
		})
		kit.IconButton("Search", label+"并查询", submit)
		ui.Show(func() bool { return query.Get() != "" }, func() {
			kit.Button("清除检索", func() { draft.Set("") }, kit.ButtonOptions{Icon: "X", Small: true, Variant: kit.Ghost})
		})
	})
	searchDraftHint(draft, query.Get)
	byID := make(map[string]app.SharedGrant)
	for _, g := range grants {
		byID[g.ID] = g
	}
	type request struct {
		input app.SharedNativeInput
		retry int
	}
	sharedLoad(func() request {
		in := app.SharedNativeInput{Grant: source.Get(), Query: query.Get(), Limit: sharedLimit, Offset: offset.Get()}
		if in.Grant == "" {
			in.Agent = agent
		} else {
			in.ScanOffset = scan.Get()
		}
		return request{in, retry.Get()}
	}, func(ctx context.Context, r request) (app.SharedNativePage, error) {
		return w.api.NativeList(ctx, r.input)
	}, func(page app.SharedNativePage) {
		if page.Unavailable > 0 || page.Skipped > 0 {
			notice := fmt.Sprintf("部分结果未显示 · %d 个来源不可用，跳过 %d 项", page.Unavailable, page.Skipped)
			if source.Peek() == "" {
				notice += " · 请选择单个来源检查或继续扫描"
			}
			ui.Text(notice).Style(kit.Small, s.TextColor(theme.Warning), s.Padding(2, 14, 8))
		}
		if source.Peek() != "" && (page.NextScanOffset > scan.Peek() || len(previous) > 0) {
			ui.Row().Style(kit.Line, s.Padding(2, 14, 8), s.Gap(8)).Children(func() {
				ui.Text(fmt.Sprintf("第 %d 批 · 本批匹配 %d 条", len(previous)+1, page.Total)).Style(kit.Small, kit.Fill)
				if len(previous) > 0 {
					kit.Button("上一批", func() {
						last := len(previous) - 1
						prev := previous[last]
						previous = previous[:last]
						offset.Set(0)
						scan.Set(prev)
					}, kit.ButtonOptions{Small: true})
				}
				if page.NextScanOffset > scan.Peek() && page.NextOffset == 0 {
					kit.Button("继续扫描", func() {
						previous = append(previous, scan.Peek())
						offset.Set(0)
						scan.Set(page.NextScanOffset)
					}, kit.ButtonOptions{Small: true})
				}
			})
		}
		slices.SortStableFunc(page.Items, func(a, b app.SharedNativeItem) int { return strings.Compare(b.Kind, a.Kind) })
		w.nativeRows(page, offset, byID, source.Peek(), enabled, &pos)
	})
}
