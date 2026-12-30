package memories

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/uitest"
)

func TestLibraryKeepsHomeEditorAndUpdatesActiveSearch(t *testing.T) {
	f := uitest.New(t)
	tt := mount(t, f)
	m := f.Model
	fact := factByContent(t, f.Svc, "alpha 使用 SQLite WAL 模式")
	m.Navigate(model.Target{Page: model.PageMemories, Item: fact.ID})
	settle(tt)
	clickOK(t, tt, "编辑")
	if err := tt.Focus("编辑正文"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyEnd)
	tt.Type("，暂存的草稿")
	settle(tt)
	want(t, tt, "1 项未保存")
	m.Navigate(model.Target{Page: model.PageMemories, View: "unified", Project: f.Alpha.Key, Query: "SQLite"})
	awaitShared(t, tt, "选择一项查看原文")
	want(t, tt, "alpha 使用 SQLite WAL 模式")
	m.Navigate(model.Target{Page: model.PageMemories, View: "unified", Query: "简体中文"})
	awaitShared(t, tt, "回复一律用简体中文")
	if tt.HasText("alpha 使用 SQLite WAL 模式") {
		t.Fatal("stale previous query")
	}
	settle(tt)
	clickOK(t, tt, "统一检索")
	if !tt.Focused("统一检索关键词") {
		t.Fatal("second click should focus existing search")
	}
	m.Navigate(model.Target{Page: model.PageMemories, View: "memory-home"})
	settle(tt)
	want(t, tt, "1 项未保存", "编辑中 · ID "+shortID(fact.ID))
	if err := tt.Focus("编辑正文"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyS)
	awaitShared(t, tt, "alpha 使用 SQLite WAL 模式，暂存的草稿")
	checkReads(t, tt)
}

func TestSearchReturnRejectsChangedWorkspace(t *testing.T) {
	f, _, tt := sharedFixture(t)
	sampleConversation(t, f, "核对会话的时区")
	m := f.Model
	m.Navigate(model.Target{Page: model.PageMemories, View: "unified", Project: f.Alpha.Key, Query: "时区"})
	awaitShared(t, tt, "核对会话的时区")
	clickOK(t, tt, "核对会话的时区")
	awaitShared(t, tt, "打开原会话")
	clickOK(t, tt, "打开原会话")
	if nav := m.Nav.Peek(); nav.Page != model.PageHistory || nav.View != "from-unified" {
		t.Fatalf("missing return route %+v", nav)
	}
	projects := m.Projects.Peek()
	for i := range projects {
		if projects[i].Key == f.Alpha.Key {
			m.Projects.Set(append(projects[:i:i], projects[i+1:]...))
			break
		}
	}
	m.Navigate(model.Target{Page: model.PageMemories, View: "resume-unified"})
	awaitShared(t, tt, "原项目已不可用")
	if tt.HasText("核对会话的时区") || tt.HasText("当前项目会话与原生记忆") {
		t.Fatal("resumed search in another scope")
	}
	settle(tt)
	clickOK(t, tt, "项目不可用")
	clickOK(t, tt, "仅全局")
	awaitShared(t, tt, "不含历史会话")
	checkReads(t, tt)
}
