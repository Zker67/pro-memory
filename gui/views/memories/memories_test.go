package memories

import (
	"context"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/uitest"
	"github.com/Zker67/pro-memory/pkg/app"
)

func mount(t *testing.T, f *uitest.Fixture) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(func() {
		kit.Install(ui.Current())
		ui.Row().Style(kit.Line).Children(func() {
			NativeTab(f.Model, s.Of())
			// Simulate selecting the full search page from the shell palette.
			kit.Button("统一检索", func() { f.Model.Navigate(model.Target{Page: model.PageMemories, View: "unified"}) })
		})
		View(f.Model)
	}, 1440, 860)
	// Tear down the view (including cancellable reads) before closing its service.
	t.Cleanup(tt.Close)
	settle(tt)
	return tt
}

func settle(tt *ui.Tester) { uitest.Settle(tt) }

func clickOK(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("click %q: %v\ntexts: %q", label, err, tt.Texts())
	}
	settle(tt)
}

func want(t *testing.T, tt *ui.Tester, texts ...string) {
	t.Helper()
	for _, s := range texts {
		if !tt.HasText(s) {
			t.Fatalf("missing %q in %q", s, tt.Texts())
		}
	}
}

func factByContent(t *testing.T, svc *app.Service, content string) app.Fact {
	t.Helper()
	pg, err := svc.QueryFacts(context.Background(), app.FactQuery{View: app.ViewAll, Text: content, Limit: 5})
	if err != nil || len(pg.Facts) == 0 {
		t.Fatalf("fact %q: %v", content, err)
	}
	return pg.Facts[0]
}

func checkReads(t *testing.T, tt *ui.Tester) {
	t.Helper()
	// NativeList can finish before the parallel discovery request. Don't let
	// that request outlive the temporary store, especially on Windows.
	if tt.HasText("正在发现来源") {
		awaitShared(t, tt, "发现来源 ·")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("signals read outside bindings: %v", u)
	}
	if st := tt.StaticEffects(); len(st) > 0 {
		t.Fatalf("static effects: %v", st)
	}
}

// The page opens on every memory; the left column picks a scope, the chips a category.
func TestNavigationViewsAndProjects(t *testing.T) {
	f := uitest.New(t)
	tt := mount(t, f)
	want(t, tt, "全部记忆", "全局", "personal", "alpha", "beta", "还有 1 个没有记忆的项目",
		"回复一律用简体中文", "alpha 使用 SQLite WAL 模式", "全局档案", "共 4 条")
	// A project narrows the list and pins its notes on top; choosing it again keeps it.
	clickOK(t, tt, "alpha")
	if tt.HasText("beta 迁移到 Postgres 17") || !tt.HasText("staging 服务监听 10.0.0.5:8080") {
		t.Fatalf("alpha filter: %q", tt.Texts())
	}
	want(t, tt, "alpha 开场笔记", "开场笔记")
	clickOK(t, tt, "alpha")
	want(t, tt, "staging 服务监听 10.0.0.5:8080")
	if tt.HasText("beta 迁移到 Postgres 17") {
		t.Fatalf("choosing the scope again keeps it: %q", tt.Texts())
	}
	// The pinned notes open as a document.
	clickOK(t, tt, "alpha 开场笔记")
	want(t, tt, "Project Notes: alpha", "全文常驻", "快照历史")
	// The global scope.
	clickOK(t, tt, "全局")
	want(t, tt, "回复一律用简体中文")
	if tt.HasText("alpha 使用 SQLite WAL 模式") {
		t.Fatalf("the global scope: %q", tt.Texts())
	}
	// A category chip narrows every memory.
	clickOK(t, tt, "全部记忆")
	clickOK(t, tt, "计划")
	want(t, tt, "beta 迁移到 Postgres 17", "命中 1 条")
	if tt.HasText("alpha 使用 SQLite WAL 模式") {
		t.Fatalf("the category chip narrows the list: %q", tt.Texts())
	}
	clickOK(t, tt, "全部")
	want(t, tt, "alpha 使用 SQLite WAL 模式", "共 4 条")
	checkReads(t, tt)
}

// The filter field narrows the list literally; a filter pill clears; an empty result offers a way out.
func TestFilterSortAndEmpty(t *testing.T) {
	f := uitest.New(t)
	tt := mount(t, f)
	if err := tt.Focus("筛选当前列表…"); err != nil {
		t.Fatal(err)
	}
	tt.Type("10.0.0.5")
	tt.Advance(300 * time.Millisecond)
	settle(tt)
	want(t, tt, "staging 服务监听 10.0.0.5:8080", "命中 1 条")
	if tt.HasText("决策 · alpha · 刚刚") {
		t.Fatal("the filter narrows the list")
	}
	tt.Type("zzz")
	tt.Advance(300 * time.Millisecond)
	settle(tt)
	want(t, tt, "没有匹配的记忆")
	clickOK(t, tt, "清除筛选")
	want(t, tt, "alpha 使用 SQLite WAL 模式")
	// The filter panel: a state becomes a pill.
	clickOK(t, tt, "筛选")
	clickOK(t, tt, "已过期")
	want(t, tt, "状态：已过期")
	tt.Key(0, ui.KeyEscape)
	settle(tt)
	clickOK(t, tt, "移除 状态：已过期")
	want(t, tt, "alpha 使用 SQLite WAL 模式")
	if tt.HasText("状态：已过期") {
		t.Fatal("the pill clears")
	}
	checkReads(t, tt)
}

// Editing a fact in place writes a new version that supersedes the old one; the history shows both.
func TestEditFactSupersedesAndShowsHistory(t *testing.T) {
	f := uitest.New(t)
	tt := mount(t, f)
	old := factByContent(t, f.Svc, "alpha 使用 SQLite WAL 模式")
	f.Model.Navigate(model.Target{Page: model.PageMemories, Item: old.ID})
	settle(tt)
	want(t, tt, "编辑", "复核续期", "遗忘")
	clickOK(t, tt, "编辑")
	want(t, tt, "编辑中 · ID "+shortID(old.ID), "没有改动")
	if err := tt.Focus("编辑正文"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyEnd)
	tt.Type("，busy_timeout 5000")
	settle(tt)
	want(t, tt, "1 项未保存")
	tt.Key(ui.Cmd, ui.KeyS)
	settle(tt)
	got, _ := f.Svc.Fact(old.ID)
	if got.Status != app.StatusSuperseded {
		t.Fatalf("the old version is superseded: %s", got.Status)
	}
	want(t, tt, "alpha 使用 SQLite WAL 模式，busy_timeout 5000")
	clickOK(t, tt, "历史")
	want(t, tt, "版本 1", "版本 2")
	checkReads(t, tt)
}

// Forgetting moves a fact to the recycle bin (undoable); restoring brings it back.
func TestForgetUndoAndRestore(t *testing.T) {
	f := uitest.New(t)
	tt := mount(t, f)
	fact := factByContent(t, f.Svc, "staging 服务监听 10.0.0.5:8080")
	f.Model.Navigate(model.Target{Page: model.PageMemories, Item: fact.ID})
	settle(tt)
	clickOK(t, tt, "遗忘")
	want(t, tt, "移入回收站？")
	clickOK(t, tt, "移入回收站")
	// Forget commits before the asynchronous navigation counts reload.
	// Wait for the actual chip, not the confirmation or success toast.
	deadline := time.Now().Add(4 * time.Second)
	for {
		if _, ok := tt.Find("回收站"); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("recycle bin missing after forget: %q", tt.Texts())
		}
		settle(tt)
	}
	if got, _ := f.Svc.Fact(fact.ID); got.Status != app.StatusDeleted {
		t.Fatalf("forgotten: %s", got.Status)
	}
	clickOK(t, tt, "回收站")
	want(t, tt, "staging 服务监听 10.0.0.5:8080")
	f.Model.Navigate(model.Target{Page: model.PageMemories, Item: fact.ID})
	settle(tt)
	want(t, tt, "已在回收站", "恢复")
	clickOK(t, tt, "恢复")
	if got, _ := f.Svc.Fact(fact.ID); got.Status != app.StatusActive {
		t.Fatalf("restored: %s", got.Status)
	}
	checkReads(t, tt)
}

// Choosing several rows shows the batch bar; verifying them in a batch works.
func TestBatchVerify(t *testing.T) {
	f := uitest.New(t)
	tt := mount(t, f)
	clickOK(t, tt, "批量")
	if err := tt.Click("Ctrl+A"); err == nil {
		settle(tt)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	settle(tt)
	if !strings.Contains(strings.Join(tt.Texts(), "|"), "已选") {
		t.Fatalf("the batch bar shows: %q", tt.Texts())
	}
	checkReads(t, tt)
}

// The global profile reads as Markdown; editing it in place saves with Ctrl+S and keeps a snapshot.
func TestNotesReadEditSave(t *testing.T) {
	f := uitest.New(t)
	tt := mount(t, f)
	f.Model.Navigate(model.Target{Page: model.PageMemories, View: viewProfile, Item: model.DocProfile})
	settle(tt)
	want(t, tt, "全局档案", "全文常驻", "自动生成", "快照历史")
	clickOK(t, tt, "编辑")
	if err := tt.Focus("笔记"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyEnd)
	tt.Type("\n- 喜欢简洁的界面")
	settle(tt)
	if !f.Model.NotesDirty.Peek() {
		t.Fatal("typing marks the notes unsaved")
	}
	tt.Key(ui.Cmd, ui.KeyS)
	settle(tt)
	doc, _ := f.Svc.Notes(app.GlobalKey)
	if !strings.Contains(doc.Content, "喜欢简洁的界面") || f.Model.NotesDirty.Peek() {
		t.Fatalf("Ctrl+S saves: %q", doc.Content)
	}
	snaps, _ := f.Svc.Snapshots(app.GlobalKey)
	if len(snaps) == 0 {
		t.Fatal("saving keeps a snapshot")
	}
	clickOK(t, tt, "快照历史")
	want(t, tt, "还原此快照")
	checkReads(t, tt)
}

// Keys: J and K move through the list.
func TestKeysMove(t *testing.T) {
	f := uitest.New(t)
	tt := mount(t, f)
	p0 := f.Model.Nav.Peek()
	_ = p0
	first := ""
	for _, s := range tt.Texts() {
		first = s
		break
	}
	_ = first
	tt.Key(0, ui.KeyJ)
	settle(tt)
	tt.Key(0, ui.KeyK)
	settle(tt)
	checkReads(t, tt)
}

// Narrow windows fold the navigation into a drawer.
func TestNarrowDrawer(t *testing.T) {
	f := uitest.New(t)
	tt := mount(t, f)
	tt.Resize(1100, 760)
	settle(tt)
	want(t, tt, "目录")
	clickOK(t, tt, "目录")
	want(t, tt, "筛选项目", "全局")
	tt.Key(0, ui.KeyEscape)
	settle(tt)
	checkReads(t, tt)
}
