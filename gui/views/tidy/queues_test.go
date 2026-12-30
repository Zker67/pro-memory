package tidy

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/uitest"
)

func TestVisibleCaptureRefreshAndRevocation(t *testing.T) {
	f := uitest.New(t)
	root := filepath.Join(f.Root, "codex")
	if _, err := f.Svc.SetConfig("collector.root.codex", root); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(f.Svc.Home(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO native_messages(uid,host,root,session,ts,cwd,role,body,status)
	 VALUES ('demo','codex',?,'session',1700000000,?,'assistant','第一段流式回答','pending')`, root, f.Alpha.Root); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	tt := mount(t, f)
	f.Model.Navigate(model.Target{Page: model.PageOrganize, View: viewCaptures})
	waitFor(t, tt, "第一段流式回答")
	waitFor(t, tt, "codex · 助手")
	if _, err := db.Exec("UPDATE native_messages SET body='更新后的完整回答' WHERE uid='demo'"); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	waitFor(t, tt, "更新后的完整回答")
	if tt.HasText("第一段流式回答") {
		t.Fatal("previous revision remains visible")
	}
	if _, err := f.Svc.SetConfig("collector.root.codex", ""); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	tt.Frame()
	if tt.HasText("更新后的完整回答") {
		t.Fatal("revoked content remained while the new query was pending")
	}
	waitFor(t, tt, "没有待整理的捕获")
	if tt.HasText("更新后的完整回答") || f.Model.SyncStatus.Peek().PendingCaptures != 0 {
		t.Fatal("revoked capture returned")
	}
	checkReads(t, tt)
}

func TestQueueFailureCanRetryAndReportsWindow(t *testing.T) {
	f := uitest.New(t)
	log := filepath.Join(f.Svc.Home(), "sync.log")
	if err := os.Mkdir(log, 0700); err != nil {
		t.Fatal(err)
	}
	tt := mount(t, f)
	f.Model.Navigate(model.Target{Page: model.PageOrganize, View: viewLog})
	waitFor(t, tt, "整理日志读取失败")
	if tt.HasText("还没有整理记录") || tt.HasText("没有待处理的问题") {
		t.Fatal("read failure was presented as an empty list")
	}
	if err := os.Rename(log, log+".fixture"); err != nil {
		t.Fatal(err)
	}
	const row = `{"ts":"2026-12-16T10:00:00+08:00","level":"error","project":"beta","kind":"content_rejection","detail":"policy"}` + "\n"
	if err := os.WriteFile(log, []byte(strings.Repeat(row, 201)), 0600); err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "重新读取")
	waitFor(t, tt, "最近 200 条中显示 200 条")
	waitFor(t, tt, "内容审核拒绝")
	if tt.HasText("整理日志读取失败") {
		t.Fatal("error state survived successful retry")
	}
	checkReads(t, tt)
}

func TestRevokingSourceClosesBatchConfirmationAndMasksContent(t *testing.T) {
	f := uitest.New(t)
	root := filepath.Join(f.Root, "codex")
	if _, err := f.Svc.SetConfig("collector.root.codex", root); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(f.Svc.Home(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	body := fmt.Sprintf(`[{"source":"native","agent_id":"codex","origin_root":%q,"cursor_id":321,
		"project":{"name":"隐藏项目","key":"hidden"},"role":"user","text":"仅供已授权目录显示"}]`, root)
	if _, err := db.Exec("INSERT INTO sync_jobs(source,messages,failures,retry_at) VALUES ('native',?,1,-1)", body); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	tt := mount(t, f)
	f.Model.Navigate(model.Target{Page: model.PageOrganize, View: viewJobs})
	waitFor(t, tt, "仅供已授权目录显示")
	clickOK(t, tt, "丢弃此批…")
	waitFor(t, tt, "丢弃这批消息？")
	if _, err := f.Svc.SetConfig("collector.root.codex", ""); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	waitFor(t, tt, "内容已隐藏")
	for _, text := range []string{"仅供已授权目录显示", "隐藏项目", "游标 321", "丢弃这批消息？"} {
		if tt.HasText(text) {
			t.Fatalf("revoked information still visible: %s", text)
		}
	}
	checkReads(t, tt)
}
