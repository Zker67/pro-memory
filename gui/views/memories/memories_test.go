package memories

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/uitest"
	"github.com/Zker67/pro-memory/pkg/app"
)

func mount(t *testing.T, f *uitest.Fixture) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(func() {
		kit.Install(ui.Current())
		View(f.Model)
	}, 1160, 720)
	tt.Advance(100 * time.Millisecond)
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

func typeInNotes(t *testing.T, tt *ui.Tester, text string) {
	t.Helper()
	if err := tt.Focus("笔记"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyEnd)
	tt.Type(text)
	settle(tt)
}

func TestNotesSaveSnapshotAndRestore(t *testing.T) {
	f := uitest.New(t)
	tt := mount(t, f)
	if !tt.HasText("全局档案") || !tt.HasText("行 2 / 25") {
		t.Fatalf("global profile loads with its budget: %q", tt.Texts())
	}
	typeInNotes(t, tt, "\n- 喜欢简洁的界面")
	if !tt.HasText("保存 ●") || !f.Model.NotesDirty.Peek() {
		t.Fatal("typing marks the notes unsaved")
	}
	tt.Key(ui.Cmd, ui.KeyS)
	settle(tt)
	doc, _ := f.Svc.Notes(app.GlobalKey)
	if !strings.Contains(doc.Content, "喜欢简洁的界面") || f.Model.NotesDirty.Peek() {
		t.Fatalf("Ctrl+S saves: %q", doc.Content)
	}
	if snaps, _ := f.Svc.Snapshots(app.GlobalKey); len(snaps) != 1 {
		t.Fatalf("saving keeps a snapshot of the version it replaced, got %d", len(snaps))
	}

	clickOK(t, tt, "快照历史")
	if !tt.HasText("还原此快照") {
		t.Fatalf("snapshot dialog: %q", tt.Texts())
	}
	clickOK(t, tt, "还原此快照")
	clickOK(t, tt, "还原快照")
	doc, _ = f.Svc.Notes(app.GlobalKey)
	if strings.Contains(doc.Content, "喜欢简洁的界面") {
		t.Fatalf("restore brings the snapshot back: %q", doc.Content)
	}
	if !tt.HasText("已还原快照") {
		t.Fatal("restore reports in a toast")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked reads: %v", u)
	}
}

func TestNotesConflictIsResolvedInADiff(t *testing.T) {
	f := uitest.New(t)
	tt := mount(t, f)
	typeInNotes(t, tt, "\n- 我的草稿")
	// A background sync rewrites the profile while the draft is open.
	path := f.Svc.NotesPath(app.GlobalKey)
	if err := os.WriteFile(path, []byte("# Global Profile\n- 后台整理写入的新结论\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	settle(tt)
	if !tt.HasText("这份笔记在你编辑时被后台整理更新了，保存前请先对比。") {
		t.Fatalf("a stale draft is flagged: %q", tt.Texts())
	}
	tt.Key(ui.Cmd, ui.KeyS)
	settle(tt)
	if !tt.HasText("笔记在你编辑时被更新了") {
		t.Fatalf("saving a stale draft opens the conflict diff: %q", tt.Texts())
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "我的草稿") {
		t.Fatal("a conflicting save writes nothing")
	}
	clickOK(t, tt, "用右侧内容保存")
	raw, _ = os.ReadFile(path)
	if !strings.Contains(string(raw), "我的草稿") {
		t.Fatalf("resolving keeps the draft: %q", raw)
	}
}

func TestDraftsSurviveSwitchingScopes(t *testing.T) {
	f := uitest.New(t)
	tt := mount(t, f)
	clickOK(t, tt, "alpha")
	typeInNotes(t, tt, "\n- alpha 的未保存修改")
	clickOK(t, tt, "beta")
	if f.Model.Scope.Peek() != f.Beta.Key || f.Model.NotesDirty.Peek() {
		t.Fatal("beta shows its own notes")
	}
	if !tt.HasText("有未保存的笔记") {
		t.Fatal("the tree marks the scope holding a draft")
	}
	clickOK(t, tt, "alpha")
	if !f.Model.NotesDirty.Peek() {
		t.Fatal("alpha's draft comes back")
	}
	doc, _ := f.Svc.Notes(f.Alpha.Key)
	if doc.Mode != "repo" || strings.Contains(doc.Content, "未保存") {
		t.Fatalf("nothing was written: %+v", doc)
	}
}

func TestFactsExactSearchAndForget(t *testing.T) {
	f := uitest.New(t)
	tt := mount(t, f)
	clickOK(t, tt, "alpha")
	clickOK(t, tt, "原子事实")
	if !tt.HasText("alpha 使用 SQLite WAL 模式") || !tt.HasText("2 条") {
		t.Fatalf("alpha's facts list: %q", tt.Texts())
	}
	clickOK(t, tt, "精确匹配")
	if err := tt.Focus("搜索记忆"); err != nil {
		t.Fatal(err)
	}
	tt.Type("10.0.0.5:8080")
	tt.Key(0, ui.KeyEnter)
	settle(tt)
	if !tt.HasText("精确匹配 1 条") || tt.HasText("alpha 使用 SQLite WAL 模式") {
		t.Fatalf("literal search: %q", tt.Texts())
	}
	clickOK(t, tt, "遗忘")
	clickOK(t, tt, "遗忘这条记忆")
	settle(tt)
	if !tt.HasText("精确匹配 0 条") {
		t.Fatalf("forgetting updates the results in place: %q", tt.Texts())
	}
	deleted, _ := f.Svc.Facts(app.FactFilter{Key: f.Alpha.Key, Status: app.StatusDeleted})
	if len(deleted) != 1 {
		t.Fatal("the fact is tombstoned")
	}
	clickOK(t, tt, "清除搜索")
	clickOK(t, tt, "已删除")
	if !tt.HasText("staging 服务监听 10.0.0.5:8080") {
		t.Fatalf("tombstones are listed: %q", tt.Texts())
	}
}

func TestAddFactFromTheDialog(t *testing.T) {
	f := uitest.New(t)
	tt := mount(t, f)
	clickOK(t, tt, "beta")
	clickOK(t, tt, "原子事实")
	clickOK(t, tt, "新建记忆")
	if err := tt.Focus("记忆内容"); err != nil {
		t.Fatal(err)
	}
	tt.Type("beta 的发布走 GitHub Actions")
	settle(tt)
	clickOK(t, tt, "保存记忆")
	facts, _ := f.Svc.Facts(app.FactFilter{Key: f.Beta.Key})
	found := false
	for _, fa := range facts {
		found = found || fa.Content == "beta 的发布走 GitHub Actions"
	}
	if !found || !tt.HasText("beta 的发布走 GitHub Actions") {
		t.Fatalf("the new fact is saved and listed: %q", tt.Texts())
	}
}

// TabPanels drops the notes panel, and with it its Ctrl+S, while the facts tab shows: a draft left behind
// it is never saved unseen. This guards that if the tabs ever keep hidden panels mounted.
func TestCtrlSSavesOnlyTheNotesOnScreen(t *testing.T) {
	f := uitest.New(t)
	tt := mount(t, f)
	typeInNotes(t, tt, "\n- 藏在另一个标签后面的草稿")
	clickOK(t, tt, "原子事实")
	tt.Key(ui.Cmd, ui.KeyS)
	settle(tt)
	doc, _ := f.Svc.Notes(app.GlobalKey)
	if strings.Contains(doc.Content, "藏在另一个标签后面") || !f.Model.NotesDirty.Peek() {
		t.Fatal("Ctrl+S on the facts tab leaves the hidden draft unsaved")
	}
	clickOK(t, tt, "开场笔记")
	tt.Key(ui.Cmd, ui.KeyS)
	settle(tt)
	if doc, _ = f.Svc.Notes(app.GlobalKey); !strings.Contains(doc.Content, "藏在另一个标签后面") {
		t.Fatal("back on the notes tab, Ctrl+S saves")
	}
}
