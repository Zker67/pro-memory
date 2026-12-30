package memories

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/pkg/app"
)

// pageKey names the memory page in the preferences.
const pageKey = "memories"

// listQuery is everything the list depends on.
type listQuery struct {
	View, Project, Text, Realm, Sort string
	Cats, Flags                      string // joined, to keep the struct comparable
	Asc                              bool
	Rev                              int
}

// page is the memory page's state.
type page struct {
	m *model.Model
	c *ui.Context

	view    *ui.Signal[string]
	project *ui.Signal[string] // "" every scope, app.GlobalKey or a project key
	query   *ui.Signal[string]
	cats    *ui.Signal[[]string]
	flags   *ui.Signal[[]string]
	realm   *ui.Signal[string]
	sort    *ui.Signal[string] // "" the view's default
	asc     *ui.Signal[bool]

	docs    *ui.Signal[[]item]
	facts   *ui.Signal[[]item]
	items   *ui.Memo[[]item]
	total   *ui.Signal[int]
	hasMore *ui.Signal[bool]
	loading *ui.Signal[bool]
	notice  *ui.Signal[string]
	counts  *ui.Signal[app.NavCounts]
	// scopeCounts counts every scope (the navigation's numbers), whatever the scope chosen.
	scopeCounts *ui.Signal[app.NavCounts]
	// chip is the chip chosen under the filter: "" every category, a category, or chipTrash.
	chip *ui.Signal[string]
	// profile and projectNotes measure the global profile and the filtered project's notes, for the foot.
	profile      *ui.Signal[item]
	projectNotes *ui.Signal[item]

	cursor  *ui.Signal[string] // the key of the row the detail shows
	chosen  *ui.Set[string]    // the rows chosen (one, or several for a batch)
	subject *ui.Signal[item]   // what the detail shows (kept when it leaves the list)
	batch   *ui.Signal[bool]

	fullscreen     *ui.Signal[bool]
	sharedOpen     *ui.Signal[bool]
	panel          *sharedPanel
	bookmark       *searchPosition
	nativeBookmark *nativeViewState
	librarySearch  *searchPosition
	drawer         *ui.Signal[bool]
	editing        *ui.Signal[bool] // a fact is being edited
	editDirty      *ui.Signal[bool]

	notes *notesPane
	list  *ui.ListElement[item, string]

	pendingSelect string
	seq, docSeq   int
	forget        *forgetState
}

func (p *page) active() bool { return p.m.Page.Peek() == model.PageMemories && !p.sharedOpen.Peek() }

func newPage(m *model.Model) *page {
	view, project := viewAll, ""
	if v, proj := m.SavedView(pageKey); v != "" {
		if v == viewTrash {
			view = v
		}
		if proj == "" || m.HasScope(proj) {
			project = proj
		}
	}
	p := &page{
		m:            m,
		c:            ui.Current(),
		view:         ui.NewSignal(view),
		project:      ui.NewSignal(project),
		query:        ui.NewSignal(""),
		cats:         ui.NewSignalFunc[[]string](nil, slices.Equal),
		flags:        ui.NewSignalFunc[[]string](nil, slices.Equal),
		realm:        ui.NewSignal(""),
		sort:         ui.NewSignal(""),
		asc:          ui.NewSignal(false),
		docs:         ui.NewSignalFunc[[]item](nil, nil),
		facts:        ui.NewSignalFunc[[]item](nil, nil),
		total:        ui.NewSignal(0),
		hasMore:      ui.NewSignal(false),
		loading:      ui.NewSignal(true),
		notice:       ui.NewSignal(""),
		counts:       ui.NewSignalFunc(app.NavCounts{}, nil),
		scopeCounts:  ui.NewSignalFunc(app.NavCounts{}, nil),
		chip:         ui.NewSignal(chipFor(view, nil)),
		profile:      ui.NewSignalFunc(item{}, nil),
		projectNotes: ui.NewSignalFunc(item{}, nil),
		cursor:       ui.NewSignal(""),
		chosen:       ui.NewSet[string](),
		subject:      ui.NewSignalFunc(item{}, nil),
		batch:        ui.NewSignal(false),
		fullscreen:   ui.NewSignal(false),
		sharedOpen:   ui.NewSignal(false),
		drawer:       ui.NewSignal(false),
		editing:      ui.NewSignal(false),
		editDirty:    ui.NewSignal(false),
	}
	p.items = ui.NewMemoFunc(func() []item {
		return append(append([]item(nil), p.docs.Get()...), p.facts.Get()...)
	}, nil)
	return p
}

func (p *page) q() listQuery {
	return listQuery{
		View: p.view.Get(), Project: p.project.Get(), Text: strings.TrimSpace(p.query.Get()), Realm: p.realm.Get(), Sort: p.sort.Get(),
		Cats: strings.Join(p.cats.Get(), ","), Flags: strings.Join(p.flags.Get(), ","), Asc: p.asc.Get(), Rev: p.m.Revision.Get(),
	}
}

func split(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ",")
}

func (p *page) factQuery(q listQuery, offset int) app.FactQuery {
	fq := app.FactQuery{View: factView(q.View), Realm: q.Realm, Categories: split(q.Cats), Flags: split(q.Flags),
		Text: q.Text, Sort: q.Sort, Asc: q.Asc, Offset: offset, Limit: 200}
	if q.Project != "" {
		fq.Projects = []string{q.Project}
	}
	if fq.Sort == app.SortRelevance && q.Text == "" {
		fq.Sort = ""
	}
	return fq
}

// load reads the list's facts for q (from offset, for the next page) off the main thread.
func (p *page) load(q listQuery, offset int) {
	p.seq++
	mine := p.seq
	if offset == 0 {
		p.notice.Set("")
		if q.Text != "" && app.ExactQueryProblem(q.Text) == "too_short" {
			p.facts.Set(nil)
			p.total.Set(0)
			p.hasMore.Set(false)
			p.loading.Set(false)
			p.notice.Set("英文或数字至少输入 2 个字符")
			return
		}
	}
	fv := factView(q.View)
	if fv == "" {
		p.facts.Set(nil)
		p.total.Set(0)
		p.hasMore.Set(false)
		p.loading.Set(false)
		p.afterLoad()
		return
	}
	if offset == 0 && len(p.facts.Peek()) == 0 {
		p.loading.Set(true)
	}
	svc := p.m.Svc
	fq := p.factQuery(q, offset)
	kit.Async(p.c, func() (app.FactPage, error) { return svc.QueryFacts(context.Background(), fq) }, func(pg app.FactPage, err error) {
		if mine != p.seq {
			return
		}
		p.loading.Set(false)
		if err != nil {
			p.notice.Set(model.HumanError(err))
			return
		}
		rows := make([]item, 0, len(pg.Facts))
		for _, f := range pg.Facts {
			rows = append(rows, item{Key: factKey(f.ID), Fact: f})
		}
		if offset > 0 {
			rows = append(append([]item(nil), p.facts.Peek()...), rows...)
		}
		p.facts.Set(rows)
		p.total.Set(pg.Total)
		p.hasMore.Set(pg.HasMore)
		p.afterLoad()
	})
}

// loadCounts reads the navigation's counts and the documents the view lists.
func (p *page) loadCounts(q listQuery) {
	p.docSeq++
	mine := p.docSeq
	svc := p.m.Svc
	projects := p.m.Projects.Peek()
	type result struct {
		counts       app.NavCounts
		scope        app.NavCounts
		docs         []item
		profile      item
		projectNotes item
	}
	kit.Async(p.c, func() (result, error) {
		var r result
		all, err := svc.NavCounts(context.Background(), app.FactQuery{View: app.ViewAll, Realm: q.Realm})
		if err != nil {
			return r, err
		}
		r.scope = all
		r.counts = all
		if q.Project != "" {
			if r.counts, err = svc.NavCounts(context.Background(), app.FactQuery{View: app.ViewAll, Realm: q.Realm, Projects: []string{q.Project}}); err != nil {
				return r, err
			}
		}
		r.profile = measureDoc(svc, docProfile, app.GlobalKey, "全局档案")
		// The scope's session-start document heads its list: the global profile, or the project's notes.
		var doc item
		switch {
		case q.Project == app.GlobalKey:
			doc = r.profile
		case q.Project != "":
			name := "开场笔记"
			for _, pr := range projects {
				if pr.Key == q.Project {
					name = pr.Name + " 开场笔记"
				}
			}
			doc = measureDoc(svc, docNotes, q.Project, name)
			r.projectNotes = doc
		}
		textOK := q.Text == "" || strings.Contains(strings.ToLower(doc.Name+"\n"+doc.Content), strings.ToLower(q.Text))
		if doc.Key != "" && q.View == viewAll && textOK && len(split(q.Cats))+len(split(q.Flags)) == 0 {
			r.docs = []item{doc}
		}
		return r, nil
	}, func(r result, err error) {
		if mine != p.docSeq {
			return
		}
		if err != nil {
			p.notice.Set(model.HumanError(err))
			return
		}
		p.counts.Set(r.counts)
		p.scopeCounts.Set(r.scope)
		p.docs.Set(r.docs)
		p.profile.Set(r.profile)
		p.projectNotes.Set(r.projectNotes)
		p.afterLoad()
	})
}

// measureDoc reads a document and measures it against its caps.
func measureDoc(svc *app.Service, doc, scope, name string) item {
	it := item{Key: docItemKey(doc, scope), Doc: doc, Scope: scope, Name: name}
	notes, err := svc.Notes(scope)
	if err != nil {
		return it
	}
	switch doc {
	case docIndex:
		it.Content = svc.BootIndex(scope, notes.Content)
		it.Lines = strings.Count(strings.TrimSpace(it.Content), "\n") + 1
		if strings.TrimSpace(it.Content) == "" {
			it.Lines = 0
		}
		it.Bytes = len(it.Content)
	default:
		it.Content = notes.Content
		ms := svc.MeasureNotes(scope, notes.Content)
		it.Lines, it.Bytes, it.MaxLines, it.MaxBytes = ms.Lines, ms.Bytes, ms.MaxLines, ms.MaxBytes
	}
	return it
}

// afterLoad keeps the detail on its item, chooses the first row when nothing is chosen, and takes a
// pending choice (from Navigate) once its row is there.
func (p *page) afterLoad() {
	items := p.items.Peek()
	find := func(key string) (item, bool) {
		for _, it := range items {
			if it.Key == key {
				return it, true
			}
		}
		return item{}, false
	}
	if k := p.pendingSelect; k != "" {
		if it, ok := find(k); ok {
			p.pendingSelect = ""
			p.choose(it.Key)
			p.subject.Set(it)
			p.reveal(k)
			return
		}
	}
	cur := p.cursor.Peek()
	if it, ok := find(cur); ok {
		if p.editing.Peek() {
			return
		}
		p.subject.Set(it)
		return
	}
	if cur == "" && !p.loading.Peek() {
		if len(items) == 0 {
			p.subject.Set(item{})
			return
		}
		p.choose(items[0].Key)
		p.subject.Set(items[0])
		return
	}
	if cur != "" && !p.editing.Peek() {
		// The item left the list (filtered out, edited, forgotten): read it again for the detail.
		p.refreshSubject()
	}
}

// refreshSubject reads the detail's item again from the store.
func (p *page) refreshSubject() {
	sub := p.subject.Peek()
	if id := factID(sub.Key); id != "" {
		svc := p.m.Svc
		kit.Async(p.c, func() (app.Fact, error) { return svc.Fact(id) }, func(f app.Fact, err error) {
			if err == nil && p.subject.Peek().Key == sub.Key {
				p.subject.Set(item{Key: sub.Key, Fact: f})
			}
		})
		return
	}
	if sub.Doc != "" {
		p.subject.Set(measureDoc(p.m.Svc, sub.Doc, sub.Scope, sub.Name))
	}
}

// choose makes key the row the detail shows, alone in the choice.
func (p *page) choose(key string) {
	p.cursor.Set(key)
	if !p.batch.Peek() {
		p.chosen.Replace(key)
	}
}

func (p *page) reveal(key string) {
	if p.list == nil {
		return
	}
	for i, it := range p.items.Peek() {
		if it.Key == key {
			p.list.ScrollTo(i, 0)
			return
		}
	}
}

// inList tells whether the detail's item is in the list.
func (p *page) inList() bool {
	key := p.subject.Get().Key
	if key == "" {
		return true
	}
	return slices.ContainsFunc(p.items.Get(), func(it item) bool { return it.Key == key })
}

// chipTrash is the chip of the recycle bin.
const chipTrash = "trash"

// chipFor is the chip of a view and its categories.
func chipFor(view string, cats []string) string {
	switch {
	case view == viewTrash:
		return chipTrash
	case len(cats) == 1:
		return cats[0]
	}
	return ""
}

// applyChip makes the view and the categories follow the chip chosen.
func (p *page) applyChip(chip string) {
	if chip == chipFor(p.view.Peek(), p.cats.Peek()) {
		return
	}
	if !p.leaveEdit() {
		p.chip.Set(chipFor(p.view.Peek(), p.cats.Peek()))
		return
	}
	if chip == "" {
		p.cats.Set(nil)
	} else if chip != chipTrash {
		p.cats.Set([]string{chip})
	} else {
		p.cats.Set(nil)
	}
	v := viewAll
	if chip == chipTrash {
		v = viewTrash
	}
	p.view.Set(v)
	p.cursor.Set("")
	p.chosen.Clear()
	if v == viewTrash || p.sort.Peek() == app.SortDeleted {
		p.sort.Set("")
	}
	p.m.SaveView(pageKey, v, p.project.Peek())
}

// setView changes the view: every memory, or the recycle bin.
func (p *page) setView(v string) {
	if v != viewTrash {
		v = viewAll
	}
	if p.view.Peek() == v {
		return
	}
	if !p.leaveEdit() {
		return
	}
	p.view.Set(v)
	p.cursor.Set("")
	p.chosen.Clear()
	if v == viewTrash || p.sort.Peek() == app.SortDeleted {
		p.sort.Set("")
	}
	p.drawer.Set(false)
	p.m.SaveView(pageKey, v, p.project.Peek())
}

// setProject chooses the scope the list shows ("" every scope).
func (p *page) setProject(key string) {
	if p.project.Peek() == key {
		return
	}
	if !p.leaveEdit() {
		return
	}
	p.project.Set(key)
	p.cursor.Set("")
	p.chosen.Clear()
	p.drawer.Set(false)
	p.m.SaveView(pageKey, p.view.Peek(), key)
}

// filtersOn counts the filters on besides the view and the project.
func (p *page) filtersOn() int {
	n := len(p.cats.Get()) + len(p.flags.Get())
	if p.realm.Get() != "" {
		n++
	}
	return n
}

func (p *page) clearFilters() {
	p.chip.Set(chipFor(p.view.Peek(), nil))
	p.cats.Set(nil)
	p.flags.Set(nil)
	p.realm.Set("")
	p.query.Set("")
}

// leaveEdit ends a fact edit before the detail changes; it reports false while unsaved changes wait
// for the user to decide.
func (p *page) leaveEdit() bool {
	if !p.editing.Peek() {
		return true
	}
	if p.editDirty.Peek() {
		kit.Note(p.c, "先保存或放弃正在编辑的内容")
		return false
	}
	p.editing.Set(false)
	return true
}

// navigate acts on a target sent to the memory page.
func (p *page) navigate(t model.Target) {
	switch t.View {
	case "shared", "native", "unified", "history-evidence", "fact-evidence", "resume-unified":
		p.openShared(t)
		return
	case "memory-home":
		p.sharedOpen.Set(false)
		return
	}
	p.sharedOpen.Set(false)
	if !p.leaveEdit() {
		return
	}
	if t.View != "" {
		v := viewAll
		if t.View == viewTrash {
			v = viewTrash
		}
		p.view.Set(v)
		p.chip.Set(chipFor(v, p.cats.Peek()))
	}
	if t.AllProjects {
		p.project.Set("")
	}
	if t.Project != "" {
		p.project.Set(t.Project)
	}
	if t.Query != "" {
		p.query.Set(t.Query)
	}
	if t.Item == "" {
		p.cursor.Set("")
		p.m.SaveView(pageKey, p.view.Peek(), p.project.Peek())
		return
	}
	if doc, scope, ok := parseDocKey(t.Item); ok {
		// A document heads its scope's list; the boot index shows inside the project's notes.
		if doc == docIndex {
			t.Item = model.DocNotes + scope
		}
		p.view.Set(viewAll)
		p.cats.Set(nil)
		p.flags.Set(nil)
		p.query.Set("")
		p.chip.Set("")
		p.project.Set(scope)
		p.pendingSelect = t.Item
		p.m.SaveView(pageKey, p.view.Peek(), p.project.Peek())
		p.afterLoad()
		return
	}
	id := t.Item
	svc := p.m.Svc
	kit.Async(p.c, func() (app.Fact, error) { return svc.Fact(id) }, func(f app.Fact, err error) {
		if err != nil {
			kit.Fail(p.c, "找不到这条记忆", err)
			return
		}
		// Clear what would hide it.
		if f.Status == app.StatusDeleted {
			p.view.Set(viewTrash)
		} else {
			p.view.Set(viewAll)
		}
		if pr := p.project.Peek(); pr != "" && pr != scopeOf(f) {
			p.project.Set(scopeOf(f))
		}
		if !slices.Contains(p.cats.Peek(), f.Category) && len(p.cats.Peek()) > 0 {
			p.cats.Set(nil)
		}
		p.chip.Set(chipFor(p.view.Peek(), p.cats.Peek()))
		p.flags.Set(nil)
		if q := strings.TrimSpace(p.query.Peek()); q != "" && !strings.Contains(strings.ToLower(f.Content+f.Tags+f.ID), strings.ToLower(q)) {
			p.query.Set("")
		}
		p.pendingSelect = factKey(f.ID)
		p.subject.Set(item{Key: factKey(f.ID), Fact: f})
		p.choose(factKey(f.ID))
		p.m.SaveView(pageKey, p.view.Peek(), p.project.Peek())
		p.afterLoad()
	})
}

// move steps the detail to the next (delta 1) or previous row.
func (p *page) move(delta int) {
	items := p.items.Peek()
	if len(items) == 0 || !p.leaveEdit() {
		return
	}
	i := slices.IndexFunc(items, func(it item) bool { return it.Key == p.cursor.Peek() })
	i = min(max(i+delta, 0), len(items)-1)
	p.choose(items[i].Key)
	p.subject.Set(items[i])
	if p.list != nil {
		p.list.ScrollTo(i, 0)
	}
}

// nextAfter is the key of the row after key (or before it, at the end), for after it goes.
func (p *page) nextAfter(key string) string {
	items := p.items.Peek()
	i := slices.IndexFunc(items, func(it item) bool { return it.Key == key })
	switch {
	case i < 0:
		return ""
	case i+1 < len(items):
		return items[i+1].Key
	case i > 0:
		return items[i-1].Key
	}
	return ""
}

// chosenFacts are the facts of the rows chosen (the cursor's when none).
func (p *page) chosenFacts() []app.Fact {
	keys := p.chosen.PeekKeys()
	if len(keys) == 0 && p.cursor.Peek() != "" {
		keys = []string{p.cursor.Peek()}
	}
	var out []app.Fact
	for _, it := range p.items.Peek() {
		if it.Doc == "" && slices.Contains(keys, it.Key) {
			out = append(out, it.Fact)
		}
	}
	return out
}

func ids(facts []app.Fact) []string {
	out := make([]string, len(facts))
	for i, f := range facts {
		out[i] = f.ID
	}
	return out
}

// editError explains an edit's failure; tombstoned and duplicate carry the fact they point at.
func editError(err error) (text, tombstoned, duplicate string) {
	var tb app.ErrTombstoned
	var dup app.ErrDuplicate
	switch {
	case errors.As(err, &tb):
		return "同样的内容最近被遗忘过", tb.ID, ""
	case errors.As(err, &dup):
		return "已经有一条一样的记忆", "", dup.ID
	case errors.Is(err, app.ErrFactNotActive):
		return "这条记忆已被整理更新或遗忘，请先载入最新版本", "", ""
	}
	return model.HumanError(err), "", ""
}
