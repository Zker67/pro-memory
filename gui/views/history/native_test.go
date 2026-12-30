package history_test

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/uitest"
)

func TestThreadNativeNavigation(t *testing.T) {
	f := sample(t)
	path := filepath.Join(f.Root, ".codex", "memories_1.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE stage1_outputs(thread_id TEXT PRIMARY KEY,rollout_slug TEXT,rollout_summary TEXT,raw_memory TEXT,generated_at);
		INSERT INTO stage1_outputs VALUES ('studio','日期字段','会话摘要','格式约定',120)`); err != nil {
		t.Fatal(err)
	}
	api, err := f.Svc.Shared(f.Alpha.Root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := api.Grant(t.Context(), "codex", path, "global"); err != nil {
		t.Fatal(err)
	}
	tt := mount(t, f, 920, 600)
	check(t, tt, "25–40 / 40")
	deadline := time.Now().Add(5 * time.Second)
	for !tt.HasExactText("查看关联原生记忆") && time.Now().Before(deadline) {
		_ = tt.Click("会话操作")
		uitest.Settle(tt)
	}
	check(t, tt, "查看关联原生记忆")
	click(t, tt, "查看关联原生记忆")
	deadline = time.Now().Add(5 * time.Second)
	for f.Model.Nav.Peek().Native == nil && time.Now().Before(deadline) {
		uitest.Settle(tt)
	}
	got := f.Model.Nav.Peek()
	if got.Page != model.PageMemories || got.View != "native" || got.Project != f.Alpha.Key || got.Native == nil || got.Native.Title != "日期字段" {
		t.Fatal("expected exact native destination", got, tt.Texts())
	}
	if back, err := api.NativeHistoryRef(t.Context(), *got.Native); err != nil || back == "" || back != got.Item {
		t.Fatal("wrong history return reference", back, err)
	}
	f.Model.Navigate(model.Target{Page: model.PageHistory, View: "resume-history", Item: got.Item})
	check(t, tt, "25–40 / 40")
	f.Model.Navigate(model.Target{Page: model.PageHistory, View: "from-native", Item: got.Item, Project: got.Project})
	check(t, tt, "返回原生记忆", "25–40 / 40")
	click(t, tt, "返回原生记忆")
	nav := f.Model.Nav.Peek()
	if nav.Page != model.PageMemories || nav.Project != f.Alpha.Key || nav.View != "native" {
		t.Fatal("lost original workbench", nav)
	}
}
