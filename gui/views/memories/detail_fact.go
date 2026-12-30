package memories

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

// detail is the detail column: the chosen fact or document, or nothing.
func (p *page) detail() {
	ui.Show(func() bool { return !p.inList() && !p.editing.Get() }, func() {
		ui.Row().Style(s.Padding(10, 24, 0, 24), s.NoShrink(true)).Children(func() {
			kit.Notice("Crosshair", theme.Info, func() string { return "当前查看的记忆不在筛选结果里" }, func() {
				kit.Button("查看列表首条", func() {
					if items := p.items.Peek(); len(items) > 0 {
						p.choose(items[0].Key)
						p.subject.Set(items[0])
					}
				}, kit.ButtonOptions{Small: true})
				kit.Button("清除筛选", func() {
					key := p.subject.Peek().Key
					p.clearFilters()
					p.view.Set(viewAll)
					p.project.Set("")
					p.pendingSelect = key
				}, kit.ButtonOptions{Small: true, Variant: kit.Ghost})
			})
		})
	})
	ui.DynamicOn(func() string { s := p.subject.Get(); return s.Key + "|" + s.Doc }, func(k string) {
		sub := p.subject.Peek()
		switch {
		case sub.Key == "":
			kit.EmptyState("MousePointerClick", "选一条记忆查看", nil)
		case sub.Doc != "":
			p.docDetail(sub.Doc, sub.Scope)
		default:
			p.factDetail(sub.Key)
		}
	})
}

// fact is the detail's fact, following the subject as it is read again.
func (p *page) fact() app.Fact { return p.subject.Get().Fact }

// factDetail shows a fact: its header, then its meta, recall, related facts and history; or its edit.
func (p *page) factDetail(key string) {
	ui.Show(p.editing.Get, func() { p.factEdit() }, func() { p.factRead(key) })
}

func (p *page) factRead(key string) {
	m := p.m
	deleted := func() bool { return p.fact().Status == app.StatusDeleted }
	superseded := func() bool { return p.fact().Status == app.StatusSuperseded }
	historyOpen := ui.NewSignal(false)
	var historyEl ui.Element

	active := func() bool { return !deleted() && !superseded() }
	kit.PaneHead(func() {
		ui.Row().Style(kit.Line, s.Gap(8), s.Wrap(true), s.GapY(6), s.MinHeight(32)).Children(func() {
			ui.Dynamic(func() {
				f := p.fact()
				chip := kit.InlineChip(categoryIcon(f.Category), CategoryName(f.Category), !active())
				if active() {
					chip.Tooltip("改分类").PopoverMenuButton(func(mn *ui.Menu) {
						for _, cat := range app.Categories {
							mn.Item(CategoryName(cat)).Radio(cat == f.Category).OnClick(func() { p.recategorize([]app.Fact{f}, cat) })
						}
					})
				}
				owner := kit.InlineChip(ownerIcon(f), m.ScopeName(scopeOf(f)), !active())
				if active() {
					owner.Tooltip("改归属").PopoverMenuButton(func(mn *ui.Menu) { p.ownerItems(mn, []app.Fact{f}) })
				}
			})
			ui.Show(deleted, func() { kit.Tag("已在回收站", theme.Danger) })
			ui.Show(superseded, func() { kit.Tag("已被新版本取代", theme.Warning) })
		})
	}, func() {
		ui.Show(func() bool { return !deleted() && !superseded() }, func() {
			kit.Button("编辑", func() { p.startEdit() }, kit.ButtonOptions{Variant: kit.Primary, Icon: "Pencil", Tip: "编辑（E）"})
			kit.Button("复核续期", func() { p.verify([]app.Fact{p.fact()}) }, kit.ButtonOptions{Icon: "BadgeCheck"})
			kit.Button("历史", func() {
				historyOpen.Set(true)
				historyEl.ScrollIntoView(ui.ScrollIntoViewOptions{})
			}, kit.ButtonOptions{Icon: "History"})
			kit.Button("遗忘", func() { p.askForget([]app.Fact{p.fact()}) }, kit.ButtonOptions{Variant: kit.Danger, Icon: "Trash2", Tip: "移入回收站（Delete）"})
		})
		ui.Show(deleted, func() {
			kit.Button("恢复", func() { p.restore([]string{p.fact().ID}, true) }, kit.ButtonOptions{Variant: kit.Primary, Icon: "Undo2"})
		})
		ui.Show(superseded, func() {
			kit.Button("打开最新版本", func() { p.openLatest(p.fact().ID) }, kit.ButtonOptions{Variant: kit.Primary, Icon: "ArrowRight"})
		})
		p.fullscreenButton()
	}, func() {
		ui.Row().Style(kit.Line, s.Gap(14), s.Wrap(true), s.GapY(6)).Children(func() {
			ui.Show(active, func() {
				kit.LinkButton("Search", "查看记忆来源", func() {
					fact := p.fact()
					target := model.Target{Page: model.PageMemories, View: "fact-evidence", Project: fact.ProjectKey, Item: fact.ID}
					if target.Project == app.GlobalKey {
						target.Project = ""
					}
					p.navigate(target)
				})
			})
			kit.CopyID("ID", func() string { return shortID(p.fact().ID) }, func() string { return p.fact().ID })
			kit.MetaItem("Clock", func() string {
				f := p.fact()
				return fmt.Sprintf("%s更新（%s）", ago(f.UpdatedAt), sourceName(f.Source))
			})
			ui.Show(func() bool { return len(m.Pending.Get().ByFact[p.fact().ID]) > 0 }, func() {
				kit.LinkButton("ListChecks", func() string { return fmt.Sprintf("待处理 %d", len(m.Pending.Get().ByFact[p.fact().ID])) }, func() {
					fs := m.Pending.Peek().ByFact[p.fact().ID]
					m.Navigate(model.Target{Page: model.PageOrganize, View: "all", Item: fs[0].Fingerprint})
				}).Style(s.TextColor(theme.Danger))
			})
		})
	})

	ui.ScrollView().Style(kit.PaneBody).Children(func() {
		ui.Text(func() string { return p.fact().Content }).Style(s.FontSize(16), s.LineHeight(1.8), s.TextColor(theme.Ink), s.MaxWidth(760)).
			Selectable()
		ui.Show(func() bool { return p.fact().IsExpiredPlanned(time.Now().Unix()) && !deleted() }, func() {
			kit.Notice("CalendarClock", theme.Warning, func() string {
				return "这条计划已于 " + time.Unix(p.fact().ExpiresAt, 0).Format("2006-01-02") + " 过期"
			}, func() {
				kit.Button("续期", func() { p.verify([]app.Fact{p.fact()}) }, kit.ButtonOptions{Small: true})
			})
		})
		ui.Show(deleted, func() {
			kit.Notice("Trash2", theme.Danger, func() string {
				days := m.Svc.Config().Sync.TombstoneDays
				left := days - int(time.Since(time.Unix(p.fact().DeletedAt, 0)).Hours()/24)
				return fmt.Sprintf("%s移入回收站；还有 %d 天内整理不会写回同样的内容", ago(p.fact().DeletedAt), max(left, 0))
			}, nil)
		})
		// Meta: tags, verification, validity.
		ui.Row().Style(kit.Line, s.Gap(10), s.Wrap(true), s.GapY(6)).Children(func() {
			ui.Dynamic(func() {
				f := p.fact()
				tags := tagList(f.Tags)
				if len(tags) > 0 {
					kit.MetaItem("Tag", "标签")
					for _, t := range tags {
						kit.TopicTag(t, nil)
					}
				}
				if f.VerifiedAt > 0 {
					kit.MetaItem("ShieldCheck", "已复核 "+ago(f.VerifiedAt))
				}
				if f.ExpiresAt > 0 {
					kit.MetaItem("CalendarClock", "有效期至 "+time.Unix(f.ExpiresAt, 0).Format("2006-01-02"))
				}
				kit.MetaItem("Clock", "创建于 "+kit.Date(f.CreatedAt))
				if f.RecalledCount == 0 {
					kit.MetaItem("Zap", "还没有被注入过")
				}
			})
		})
		// Recall.
		ui.Show(func() bool { return p.fact().RecalledCount > 0 }, func() {
			ui.Column().Style(s.Gap(8)).Children(func() {
				kit.SectionHead("召回", nil, nil)
				ui.Dynamic(func() {
					f := p.fact()
					ui.Text(fmt.Sprintf("注入 %d 次 · 采纳 %d 次 · 最近召回 %s", f.RecalledCount, f.UsedCount, ago(f.LastRecalledAt))).Style(kit.Small)
					rate := float32(f.UsedCount) / float32(f.RecalledCount)
					ui.Row().Style(kit.Line, s.Gap(8)).Children(func() {
						ui.Box().Style(s.Height(4), s.Width(220), s.Background(theme.Paper), s.BorderWidth(1), s.BorderColor(theme.Line)).Children(func() {
							ui.Box().Style(s.Height(s.Fill), s.Width(s.Percent(rate*100)), s.Background(theme.Ink))
						})
						ui.Text(fmt.Sprintf("采纳率 %.0f%%", rate*100)).Style(kit.Meta)
						if f.RecalledCount >= 5 && f.UsedCount == 0 {
							kit.Tag("低采纳", theme.Warning)
						}
					})
				})
			})
		})
		p.related()
		historyEl = p.history(historyOpen)
	})
}

func ownerIcon(f app.Fact) string {
	if scopeOf(f) == app.GlobalKey {
		return "Globe"
	}
	return "Folder"
}

// fullscreenButton toggles the detail taking the window.
func (p *page) fullscreenButton() {
	ui.Dynamic(func() {
		if p.fullscreen.Get() {
			kit.IconButton("Minimize2", "退出全屏（Esc）", func() { p.fullscreen.Set(false) })
		} else {
			kit.IconButton("Maximize2", "全屏", func() { p.fullscreen.Set(true) })
		}
	})
}

// related lists the facts near this one: its near-duplicate cluster, and others with its first tag.
func (p *page) related() {
	m := p.m
	id := p.subject.Peek().Fact.ID
	sameTag := ui.NewSignalFunc[[]app.Fact](nil, nil)
	f := p.subject.Peek().Fact
	if tags := tagList(f.Tags); len(tags) > 0 {
		svc := m.Svc
		q := app.FactQuery{View: app.ViewAll, Text: tags[0], Limit: 6, Projects: []string{scopeOf(f)}}
		kit.Async(p.c, func() (app.FactPage, error) { return svc.QueryFacts(context.Background(), q) }, func(pg app.FactPage, err error) {
			if err != nil {
				return
			}
			var out []app.Fact
			for _, o := range pg.Facts {
				if o.ID != id && len(out) < 5 {
					out = append(out, o)
				}
			}
			sameTag.Set(out)
		})
	}
	cluster := ui.NewMemoFunc(func() []app.FactRef {
		var out []app.FactRef
		for _, fd := range m.Pending.Get().ByFact[id] {
			if fd.Kind != app.FindingNearDuplicate {
				continue
			}
			for _, r := range fd.Facts {
				if r.ID != id {
					out = append(out, r)
				}
			}
		}
		return out
	}, nil)
	ui.Show(func() bool { return len(cluster.Get())+len(sameTag.Get()) > 0 }, func() {
		ui.Column().Style(s.Gap(6)).Children(func() {
			kit.SectionHead("相关记忆", func() string { return fmt.Sprint(len(cluster.Get()) + len(sameTag.Get())) }, nil)
			line := func(icon, tip, fid, content string) {
				ui.ButtonBase().Label(content).FocusRing(false).Style(kit.Line, s.Gap(8), s.Padding(6, 8), s.Width(s.Fill), s.Cursor(s.CursorPointer),
					s.BorderWidth(1), s.BorderColor(theme.LineMuted), s.Hover(s.Background(theme.Rail), s.BorderColor(theme.Line))).
					OnClick(func() { m.Navigate(model.Target{Page: model.PageMemories, Item: fid}) }).Children(func() {
					kit.Icon(icon, 13).Style(kit.Soft).Tooltip(tip)
					ui.Text(content).Style(kit.Small, s.TextColor(theme.Ink), kit.Fill, s.MaxLines(2))
				})
			}
			ui.Dynamic(func() {
				for _, r := range cluster.Get() {
					line("Split", "近似重复", r.ID, r.Content)
				}
				for _, o := range sameTag.Get() {
					line("Tag", "相同标签", o.ID, o.Content)
				}
			})
		})
	})
}

// history lists every version of the fact (edits and merges), oldest first, with what changed.
func (p *page) history(open *ui.Signal[bool]) ui.Element {
	m := p.m
	id := p.subject.Peek().Fact.ID
	versions := ui.NewSignalFunc[[]app.Fact](nil, nil)
	svc := m.Svc
	kit.Async(p.c, func() ([]app.Fact, error) { return svc.FactLineage(id) }, func(v []app.Fact, err error) {
		if err == nil {
			versions.Set(v)
		}
	})
	return ui.Column().Style(s.Gap(8)).Children(func() {
		ui.ButtonBase().Label("历史").FocusRing(false).Style(kit.Line, s.Gap(6), s.Cursor(s.CursorPointer)).OnClick(func() { open.Set(!open.Peek()) }).Children(func() {
			kit.Icon("ChevronRight", 14).Style(s.Dynamic(func() s.Attr {
				if open.Get() {
					return s.Rotate(90)
				}
				return s.Attr{}
			}))
			kit.SectionHead("历史", func() string { return fmt.Sprint(max(len(versions.Get()), 1)) }, nil)
		})
		ui.Show(open.Get, func() {
			ui.Dynamic(func() {
				vs := versions.Get()
				if len(vs) <= 1 {
					ui.Text("只有这一个版本").Style(kit.Small)
					return
				}
				for i := len(vs) - 1; i >= 0; i-- {
					v := vs[i]
					ui.Column().Style(s.Gap(4), s.Padding(8, 10), s.BorderWidth(1), s.BorderColor(func() s.Color {
						if v.ID == id {
							return theme.LineStrong
						}
						return theme.Line
					}), s.Radius(theme.RadiusMD)).Children(func() {
						ui.Row().Style(kit.Line, s.Gap(6)).Children(func() {
							ui.Text(fmt.Sprintf("版本 %d", i+1)).Style(s.Font(theme.Mono), s.FontSize(theme.TextSM), s.FontWeight(s.Semibold))
							if v.ID == id {
								kit.Tag("正在查看", theme.InkSoft)
							}
							switch v.Status {
							case app.StatusActive:
								kit.Tag("当前", theme.Success)
							case app.StatusDeleted:
								kit.Tag("已遗忘", theme.Danger)
							}
							ui.Box().Style(s.Grow(1))
							ui.Text(kit.Date(v.UpdatedAt) + " · " + sourceName(v.Source)).Style(kit.Faint)
						})
						ui.Text(v.Content).Style(kit.Small, s.TextColor(theme.Ink)).Selectable()
						if i > 0 && vs[i-1].Content != v.Content {
							ui.Text("改动前："+vs[i-1].Content).Style(kit.Faint, s.MaxLines(3))
						}
						if v.ID != id {
							kit.LinkButton("ArrowRight", "打开这个版本", func() {
								p.subject.Set(item{Key: factKey(v.ID), Fact: v})
								p.cursor.Set(factKey(v.ID))
							})
						}
					})
				}
			})
		})
	})
}

// openLatest shows the newest version of a superseded fact.
func (p *page) openLatest(id string) {
	svc := p.m.Svc
	kit.Async(p.c, func() ([]app.Fact, error) { return svc.FactLineage(id) }, func(v []app.Fact, err error) {
		if err != nil || len(v) == 0 {
			kit.Fail(p.c, "找不到最新版本", err)
			return
		}
		for i := len(v) - 1; i >= 0; i-- {
			if v[i].Status == app.StatusActive {
				p.m.Navigate(model.Target{Page: model.PageMemories, Item: v[i].ID})
				return
			}
		}
		p.m.Navigate(model.Target{Page: model.PageMemories, Item: v[len(v)-1].ID})
	})
}

// edit holds a fact's draft.
type edit struct {
	content, category, tags, owner *ui.Signal[string]
	err, tombstoned, duplicate     *ui.Signal[string]
	busy                           *ui.Signal[bool]
	base                           app.Fact
}

var currentEdit *edit

func (p *page) startEdit() {
	f := p.fact()
	if f.ID == "" || f.Status != app.StatusActive {
		return
	}
	currentEdit = &edit{
		content: ui.NewSignal(f.Content), category: ui.NewSignal(CategoryName(f.Category)), tags: ui.NewSignal(f.Tags),
		owner: ui.NewSignal(scopeOf(f)), err: ui.NewSignal(""), tombstoned: ui.NewSignal(""), duplicate: ui.NewSignal(""),
		busy: ui.NewSignal(false), base: f,
	}
	p.editDirty.Set(false)
	p.editing.Set(true)
}

func (e *edit) changes() (app.FactEdit, int) {
	var out app.FactEdit
	n := 0
	if c := strings.TrimSpace(e.content.Get()); c != strings.TrimSpace(e.base.Content) {
		out.Content = &c
		n++
	}
	if c := categoryKey(e.category.Get()); c != e.base.Category {
		out.Category = &c
		n++
	}
	if t := normTags(e.tags.Get()); t != normTags(e.base.Tags) {
		out.Tags = &t
		n++
	}
	if o := e.owner.Get(); o != scopeOf(e.base) {
		out.ProjectKey = &o
		n++
	}
	return out, n
}

func normTags(t string) string { return strings.Join(tagList(t), ",") }

func (p *page) factEdit() {
	e := currentEdit
	if e == nil {
		return
	}
	m := p.m
	dirty := ui.NewMemo(func() bool { _, n := e.changes(); return n > 0 })
	ui.Watch(dirty.Get, func(d, _ bool) { p.editDirty.Set(d) })
	discard := func() {
		p.editing.Set(false)
		p.editDirty.Set(false)
	}
	save := func(override bool) {
		ch, n := e.changes()
		if n == 0 || e.busy.Peek() {
			return
		}
		if c := ch.Content; c != nil && (*c == "" || utf8.RuneCountInString(*c) > app.MaxFactRunes) {
			return
		}
		ch.OverrideTombstone = override
		e.busy.Set(true)
		e.err.Set("")
		e.tombstoned.Set("")
		e.duplicate.Set("")
		svc := m.Svc
		id := e.base.ID
		kit.Async(p.c, func() (app.Fact, error) { return svc.EditFact(id, ch) }, func(f app.Fact, err error) {
			e.busy.Set(false)
			if err != nil {
				text, tomb, dup := editError(err)
				e.err.Set(text)
				e.tombstoned.Set(tomb)
				e.duplicate.Set(dup)
				return
			}
			p.editDirty.Set(false)
			p.editing.Set(false)
			p.subject.Set(item{Key: factKey(f.ID), Fact: f})
			p.pendingSelect = factKey(f.ID)
			p.choose(factKey(f.ID))
			m.Reload()
			kit.Done(p.c, "已保存", "旧版本留在历史里")
		})
	}
	ui.Shortcut(ui.Cmd, ui.KeyS, func() {
		if p.active() && p.editing.Peek() {
			save(false)
		}
	})
	kit.EditHead(func() string { return "编辑中 · ID " + shortID(e.base.ID) }, func() {
		p.fullscreenButton()
		kit.Button("退出编辑", func() {
			if dirty.Peek() {
				kit.Note(p.c, "先保存或放弃改动")
				return
			}
			discard()
		}, kit.ButtonOptions{Small: true, Variant: kit.Ghost})
	})
	ui.ScrollView().Style(kit.PaneBody, s.Gap(14)).Children(func() {
		field := func(label string, fn func()) {
			ui.Column().Style(s.Gap(6)).Children(func() {
				ui.Text(label).Style(kit.Label)
				fn()
			})
		}
		field("正文", func() {
			ta := ui.TextArea(e.content).Lines(3, 10)
			ta.Label("编辑正文")
			ta.Style(s.Width(s.Fill), s.FontSize(theme.TextBase), s.Background(theme.Sheet))
			ta.AutoFocus()
			ui.Text(func() string { return fmt.Sprintf("%d / %d 字", runes(e.content.Get()), app.MaxFactRunes) }).Style(kit.Meta, s.TextColor(func() s.Color {
				if runes(e.content.Get()) > app.MaxFactRunes {
					return theme.Warning
				}
				return theme.InkFaint
			}))
		})
		field("分类", func() {
			var names []string
			for _, c := range app.Categories {
				names = append(names, CategoryName(c))
			}
			ui.Select(e.category, names).Label("分类").Style(s.Width(160))
		})
		field("标签", func() {
			ui.TextInput(e.tags).Placeholder("逗号分隔").Label("标签").Style(s.Width(s.Fill), s.MaxWidth(480))
		})
		field("归属", func() {
			owners := []string{"全局"}
			keys := []string{app.GlobalKey}
			for _, pr := range m.Projects.Peek() {
				if pr.Status == app.ProjectActive {
					owners = append(owners, pr.Name+" · "+pr.Key)
					keys = append(keys, pr.Key)
				}
			}
			shown := ui.NewSignal("全局")
			for i, k := range keys {
				if k == e.owner.Peek() {
					shown.Set(owners[i])
				}
			}
			ui.Watch(shown.Get, func(v, _ string) {
				for i, o := range owners {
					if o == v {
						e.owner.Set(keys[i])
					}
				}
			})
			ui.Select(shown, owners).Label("归属").Style(s.Width(320))
		})
		ui.Show(func() bool {
			return dirty.Get() && strings.TrimSpace(e.content.Get()) != strings.TrimSpace(e.base.Content)
		}, func() {
			ui.Column().Style(kit.Well, s.Gap(4)).Children(func() {
				ui.Text("改动前").Style(kit.Label)
				ui.Text(e.base.Content).Style(kit.Small)
			})
		})
	})
	ui.Show(func() bool { return e.err.Get() != "" }, func() {
		ui.Row().Style(s.Padding(0, 24, 8, 24), s.NoShrink(true)).Children(func() {
			kit.Notice("TriangleAlert", theme.Warning, e.err.Get, func() {
				ui.Show(func() bool { return e.tombstoned.Get() != "" }, func() {
					kit.Button("恢复那条", func() {
						tomb := e.tombstoned.Peek()
						discard()
						p.restore([]string{tomb}, true)
					}, kit.ButtonOptions{Small: true})
					kit.Button("仍然保存", func() { save(true) }, kit.ButtonOptions{Small: true, Variant: kit.Ghost})
				})
				ui.Show(func() bool { return e.duplicate.Get() != "" }, func() {
					kit.Button("打开那条", func() {
						dup := e.duplicate.Peek()
						discard()
						m.Navigate(model.Target{Page: model.PageMemories, Item: dup})
					}, kit.ButtonOptions{Small: true})
				})
				ui.Show(func() bool { return e.tombstoned.Get() == "" && e.duplicate.Get() == "" }, func() {
					kit.Button("载入最新", func() { discard(); p.openLatest(e.base.ID) }, kit.ButtonOptions{Small: true})
				})
			})
		})
	})
	kit.SaveBar(func() string {
		if e.busy.Get() {
			return "正在保存…"
		}
		if _, n := e.changes(); n > 0 {
			return fmt.Sprintf("%d 项未保存", n)
		}
		return "没有改动"
	}, dirty.Get, discard, func() { save(false) }, nil)
}
