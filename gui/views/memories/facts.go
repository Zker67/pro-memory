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

// CategoryNames are the facts' categories as shown.
var CategoryNames = map[string]string{
	"decision": "决策", "pitfall": "踩坑", "workflow": "流程", "preference": "偏好", "planned": "计划", "fact": "事实",
}

func categoryName(c string) string {
	if n, ok := CategoryNames[c]; ok {
		return n
	}
	return c
}

func categoryTone(c string) s.Color {
	switch c {
	case "decision":
		return theme.Info
	case "pitfall":
		return theme.Danger
	case "planned":
		return theme.Warning
	case "workflow":
		return theme.Success
	}
	return theme.InkSoft
}

var statusNames = []string{"活跃", "过期计划", "已取代", "已删除"}
var statusKeys = []string{app.StatusActive, "expired", app.StatusSuperseded, app.StatusDeleted}

// row is a fact as listed: browsing, a literal hit (Snippet) or a recalled card (Score).
type row struct {
	Fact    app.Fact
	Snippet string
	Score   float64
	Ref     string // the other project a cross-project result comes from
}

type query struct {
	Scope    string
	Status   int
	Category string
	Text     string
	Exact    bool
	Wide     bool
	Rev      int
}

var (
	factRow = s.Of(s.Gap(6), s.Padding(12, 14), s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Line), s.Hover(s.Background(theme.Hover)))
	actions = s.Of(kit.Line, s.Gap(2), s.Opacity(0), s.GroupHover(s.Opacity(1)), s.GroupFocusWithin(s.Opacity(1)))
)

func facts(m *model.Model) {
	c := ui.Current()
	text := ui.NewSignal("")
	submitted := ui.NewSignal("")
	modeIdx := ui.NewSignal(0) // 0 recall, 1 exact
	wide := ui.NewSignal(false)
	status := ui.NewSignal(0)
	category := ui.NewSignal("全部分类")
	explain := ui.NewSignal(false)

	rows := ui.NewSignalFunc[[]row](nil, nil)
	loading := ui.NewSignal(true)
	summary := ui.NewSignal("")
	notice := ui.NewSignal("")
	total := ui.NewSignal(0)
	recallRes := ui.NewSignalFunc[*app.RecallResult](nil, nil)
	seq := 0

	q := func() query {
		cat := category.Get()
		if cat == "全部分类" {
			cat = ""
		}
		for k, v := range CategoryNames {
			if v == cat {
				cat = k
			}
		}
		return query{Scope: m.Scope.Get(), Status: status.Get(), Category: cat, Text: submitted.Get(), Exact: modeIdx.Get() == 1, Wide: wide.Get(), Rev: m.Revision.Get()}
	}
	load := func(qq query, offset int) {
		seq++
		mine := seq
		if offset == 0 {
			loading.Set(true)
		}
		notice.Set("")
		svc := m.Svc
		type result struct {
			rows    []row
			total   int
			summary string
			notice  string
			recall  *app.RecallResult
		}
		kit.Async(c, func() (result, error) {
			var r result
			switch {
			case qq.Text == "":
				list, err := svc.Facts(app.FactFilter{Key: qq.Scope, Status: statusKeys[qq.Status], Category: qq.Category})
				if err != nil {
					return r, err
				}
				for _, f := range list {
					r.rows = append(r.rows, row{Fact: f})
				}
				r.total = len(list)
				r.summary = fmt.Sprintf("%d 条", len(list))
			case qq.Exact:
				switch app.ExactQueryProblem(qq.Text) {
				case "too_short":
					r.notice = "纯英文数字的精确匹配至少要 2 个字符"
					return r, nil
				}
				res, err := svc.ExactSearch(context.Background(), qq.Scope, qq.Text, qq.Wide, offset, 50)
				if err != nil {
					return r, err
				}
				for _, h := range res.Hits {
					rr := row{Fact: h.Fact, Snippet: h.Snippet}
					if h.Fact.ProjectKey != "" && h.Fact.ProjectKey != qq.Scope {
						rr.Ref = h.Fact.ProjectKey
					}
					r.rows = append(r.rows, rr)
				}
				r.total = res.Total
				r.summary = fmt.Sprintf("精确匹配 %d 条", res.Total)
				if res.Total == 0 && app.LooksNatural(qq.Text) {
					r.notice = "没有字面命中。这更像一句话，试试「智能召回」。"
				}
			default:
				res, err := svc.Recall(context.Background(), app.RecallOptions{Key: qq.Scope, Query: qq.Text, CrossProject: qq.Wide, Limit: 20})
				if err != nil {
					return r, err
				}
				for _, f := range res.Facts {
					rr := row{Fact: f, Score: f.Score}
					if f.Scope == "project" && f.ProjectKey != qq.Scope {
						rr.Ref = res.ProjectNames[f.ProjectKey]
						if rr.Ref == "" {
							rr.Ref = f.ProjectKey
						}
					}
					r.rows = append(r.rows, rr)
				}
				r.total = len(r.rows)
				r.summary = fmt.Sprintf("召回 %d 条 · %s", len(r.rows), modeName(res.ModeUsed))
				if res.FallbackErr != "" {
					r.notice = "决策模型不可用，已回退本地检索：" + res.FallbackErr
				}
				r.recall = &res
			}
			return r, nil
		}, func(r result, err error) {
			if mine != seq {
				return
			}
			loading.Set(false)
			if err != nil {
				rows.Set(nil)
				summary.Set("")
				notice.Set(model.HumanError(err))
				return
			}
			if offset > 0 {
				rows.Set(append(append([]row(nil), rows.Peek()...), r.rows...))
			} else {
				rows.Set(r.rows)
			}
			total.Set(r.total)
			summary.Set(r.summary)
			notice.Set(r.notice)
			recallRes.Set(r.recall)
		})
	}
	ui.Watch(q, func(qq, _ query) { load(qq, 0) })
	ui.Watch(text.Get, func(t, _ string) {
		if strings.TrimSpace(t) == "" {
			submitted.Set("")
		}
	})

	forgetting := ui.NewSignalFunc[*app.Fact](nil, nil)
	forgetOpen := ui.NewSignal(false)
	verify := func(f app.Fact) {
		got, err := m.Svc.VerifyFact(f.ID)
		if err != nil || len(got) == 0 {
			kit.Fail(c, "复核失败", err)
			return
		}
		m.Reload()
		if got[0].ExpiresAt > 0 {
			kit.Done(c, "已复核", "计划有效期延到 "+time.Unix(got[0].ExpiresAt, 0).Format("2006-01-02"))
			return
		}
		kit.Done(c, "已复核")
	}

	ui.Column().Style(kit.Fill, s.Padding(0, 20, 16, 20), s.Gap(10)).Children(func() {
		ui.Row().Style(kit.Line, s.NoShrink(true), s.Wrap(true), s.GapY(6)).Children(func() {
			ui.SearchField(text).Placeholder(func() string {
				if modeIdx.Get() == 1 {
					return "精确匹配 IP、端口、配置键…（回车）"
				}
				return "用一句话找记忆…（回车）"
			}).OnSubmit(func() { submitted.Set(strings.TrimSpace(text.Peek())) }).Label("搜索记忆").Style(s.Grow(1), s.MinWidth(220), s.Basis(260))
			ui.Segmented(modeIdx, "智能召回", "精确匹配").Label("检索方式")
			ui.Switch(wide, "含其他项目").Tooltip("同一场域内的其他项目也参与检索")
			kit.Button("新建记忆", func() { m.AddFactOpen.Set(true) }, kit.ButtonOptions{Icon: "Plus"})
		})
		ui.Row().Style(kit.Line, s.NoShrink(true)).Children(func() {
			ui.Show(func() bool { return submitted.Get() == "" }, func() {
				ui.Segmented(status, statusNames...).Label("状态")
				ui.Select(category, append([]string{"全部分类"}, "决策", "踩坑", "流程", "偏好", "计划", "事实")).Label("分类")
			}, func() {
				ui.Text(func() string { return "“" + submitted.Get() + "”" }).Style(kit.Heading, kit.OneLine, s.MaxWidth(360))
				kit.Button("清除搜索", func() { text.Set(""); submitted.Set("") }, kit.ButtonOptions{Small: true, Variant: kit.Ghost, Icon: "X"})
			})
			ui.Box().Style(s.Grow(1))
			ui.Show(func() bool { return recallRes.Get() != nil && submitted.Get() != "" && modeIdx.Get() == 0 }, func() {
				ui.Switch(explain, "得分明细")
			})
			ui.Text(summary).Style(kit.Meta, kit.NoWrap)
		})
		ui.Show(func() bool { return notice.Get() != "" }, func() {
			ui.Row().Style(kit.Line, kit.Well, s.NoShrink(true)).Children(func() {
				kit.Icon("Info", 14).Style(kit.Soft)
				ui.Text(notice).Style(kit.Small, kit.Fill)
				ui.Show(func() bool { return modeIdx.Get() == 1 && strings.Contains(notice.Get(), "智能召回") }, func() {
					kit.Button("切到智能召回", func() { modeIdx.Set(0) }, kit.ButtonOptions{Small: true})
				})
			})
		})
		ui.Show(func() bool {
			return explain.Get() && recallRes.Get() != nil && submitted.Get() != "" && modeIdx.Get() == 0
		}, func() {
			ui.Dynamic(func() { explainPanel(recallRes.Get()) })
		})
		ui.Column().Style(kit.Fill, s.BorderWidth(1), s.BorderColor(theme.Line), s.Radius(theme.RadiusMD), s.Background(theme.Sheet), s.Overflow(s.Clip)).Children(func() {
			ui.Show(loading, func() { kit.Loading() }, func() {
				ui.Show(func() bool { return len(rows.Get()) == 0 }, func() {
					if submitted.Peek() != "" {
						kit.Empty("Search", "没有找到相关记忆", "")
					} else {
						kit.Empty("BookOpenText", "这里还没有记忆", "对话里的稳定结论会在后台整理时写进来，也可以手动新建。")
					}
				}, func() {
					list := ui.List(rows, func(r row) string { return r.Fact.ID }, func(r row, _ ui.ListRow) {
						factItem(m, r, verify, func(f app.Fact) { forgetting.Set(&f); forgetOpen.Set(true) })
					}).Label("记忆列表").Style(s.Grow(1), s.MinHeight(0))
					list.EndReached(func(int) {
						qq := ui.Untrack(q)
						if qq.Exact && qq.Text != "" && len(rows.Peek()) < total.Peek() {
							load(qq, len(rows.Peek()))
						}
					})
				})
			})
		})
	})

	kit.Confirm(forgetOpen, kit.ConfirmOptions{
		Title:        "遗忘这条记忆？",
		Text:         fmt.Sprintf("它会从笔记和召回中移除，并在 %d 天内作为防复活墓碑保留，期间后台整理不会把它写回来。", m.Svc.Config().Sync.TombstoneDays),
		ConfirmLabel: "遗忘这条记忆",
		Destructive:  true,
		Body: func() {
			if f := forgetting.Peek(); f != nil {
				ui.Text(f.Content).Style(kit.Well, kit.Body, s.MaxLines(6))
			}
		},
		OnConfirm: func() {
			f := forgetting.Peek()
			if f == nil {
				return
			}
			if _, err := m.Svc.ForgetFact(f.ID); err != nil {
				kit.Fail(c, "遗忘失败", err)
				return
			}
			m.Reload()
			kit.Done(c, "已遗忘", "笔记已同步刷新")
		},
	})
	addFactDialog(m)
}

func modeName(mode string) string {
	switch {
	case strings.Contains(mode, "fallback"):
		return "本地（回退）"
	case mode == "decision":
		return "Jev 决策"
	}
	return "本地"
}

func factItem(m *model.Model, r row, verify func(app.Fact), forget func(app.Fact)) {
	c := ui.Current()
	f := r.Fact
	active := f.Status == app.StatusActive
	el := ui.Column().Group().Style(factRow).Children(func() {
		ui.Row().Style(kit.Line, s.Gap(6)).Children(func() {
			kit.Chip(categoryName(f.Category), categoryTone(f.Category))
			if r.Ref != "" {
				kit.Chip("来自 "+r.Ref, theme.Info)
			}
			if f.Scope == "global" && m.Scope.Peek() != app.GlobalKey {
				kit.Chip("全局", theme.InkSoft)
			}
			if f.IsExpiredPlanned(time.Now().Unix()) {
				kit.Chip("已过期", theme.Warning)
			}
			switch f.Status {
			case app.StatusSuperseded:
				kit.Chip("已取代", theme.InkFaint)
			case app.StatusDeleted:
				kit.Chip("墓碑", theme.Danger)
			}
			ui.Box().Style(s.Grow(1))
			ui.Row().Style(actions).Children(func() {
				if active {
					kit.IconButton("BadgeCheck", "复核续期", func() { verify(f) }, kit.ButtonOptions{Variant: kit.Ghost, Small: true})
				}
				kit.IconButton("Copy", "复制内容", func() { c.WriteClipboard(f.Content); kit.Note(c, "已复制") }, kit.ButtonOptions{Variant: kit.Ghost, Small: true})
				if active {
					kit.IconButton("Trash2", "遗忘", func() { forget(f) }, kit.ButtonOptions{Variant: kit.Ghost, Small: true})
				}
			})
			ui.Text(kit.Date(f.UpdatedAt)).Style(kit.Meta, s.TextColor(theme.InkFaint), kit.NoWrap)
		})
		body := f.Content
		if r.Snippet != "" {
			body = r.Snippet
		}
		ui.Text(body).Style(kit.Body, s.MaxLines(5))
		meta := []string{}
		if f.Tags != "" {
			meta = append(meta, "#"+strings.ReplaceAll(f.Tags, ",", " #"))
		}
		if f.RecalledCount > 0 {
			meta = append(meta, fmt.Sprintf("采纳 %d / 注入 %d", f.UsedCount, f.RecalledCount))
		}
		if f.ExpiresAt > 0 && f.Category == app.CategoryPlanned {
			meta = append(meta, "有效期至 "+time.Unix(f.ExpiresAt, 0).Format("2006-01-02"))
		}
		if r.Score > 0 {
			meta = append(meta, fmt.Sprintf("得分 %.2f", r.Score))
		}
		if len(meta) > 0 {
			ui.Text(strings.Join(meta, "　")).Style(kit.Faint)
		}
	})
	el.ContextMenu(func(menu *ui.Menu) {
		if active {
			menu.Item("复核续期").OnClick(func() { verify(f) })
		}
		menu.Item("复制内容").OnClick(func() { c.WriteClipboard(f.Content) })
		menu.Item("复制短 ID").OnClick(func() { c.WriteClipboard(shortID(f.ID)) })
		if active {
			menu.Separator()
			menu.Item("遗忘…").OnClick(func() { forget(f) }).Danger()
		}
	})
}

func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func explainPanel(res *app.RecallResult) {
	if res == nil {
		return
	}
	ui.ScrollView().Style(kit.Well, s.MaxHeight(180), s.NoShrink(true), s.Gap(4)).Children(func() {
		head := "方式：" + modeName(res.ModeUsed)
		if tr := res.Trace; tr != nil {
			head += fmt.Sprintf("　策略：%s　候选池 %d　用时 %d ms", tr.Strategy, tr.PoolSize, tr.ElapsedMS)
		}
		if res.RouteSource != "" && res.RouteSource != "none" {
			var names []string
			for _, p := range res.RoutedProjects {
				names = append(names, p.Name)
			}
			head += "　路由（" + res.RouteSource + "）：" + strings.Join(names, "、")
		}
		ui.Text(head).Style(kit.Small)
		if res.Trace == nil {
			return
		}
		for _, cd := range res.Trace.Candidates {
			score := ""
			if cd.FitNoul > 0 {
				score += fmt.Sprintf("fit %.2f ", cd.FitNoul)
			}
			if cd.ChoiceProb > 0 {
				score += fmt.Sprintf("choice %.2f", cd.ChoiceProb)
			}
			mark := "　"
			if cd.Selected {
				mark = "✓"
			}
			ui.Text(fmt.Sprintf("%s %-18s %s", mark, strings.TrimSpace(score), cd.Preview)).Style(kit.Mono, s.FontSize(theme.TextXS), s.TextColor(theme.InkSoft), kit.OneLine)
		}
	})
}

func addFactDialog(m *model.Model) {
	c := ui.Current()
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
		f, err := m.Svc.AddFact(m.Scope.Peek(), key, tags.Peek(), content.Peek())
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
	}
	kit.Dialog(m.AddFactOpen, kit.DialogOptions{
		Title: "新建记忆",
		Width: 480,
		Body: func() {
			ui.Text(func() string { return "写入：" + m.ScopeName(m.Scope.Get()) }).Style(kit.Small)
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
