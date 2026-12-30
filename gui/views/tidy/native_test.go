package tidy

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/uitest"
	"github.com/Zker67/pro-memory/pkg/app"
)

func TestUncertainBatchRequiresReview(t *testing.T) {
	f := uitest.New(t)
	db, err := sql.Open("sqlite", filepath.Join(f.Svc.Home(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	msgs := `[{"source":"native","cursor_id":77,"project":{"key":"beta","name":"beta"},"role":"user","text":"检查合并后的记录"}]`
	if _, err := db.Exec(`INSERT INTO sync_jobs(source, messages, failures, retry_at) VALUES ('native', ?, 0, ?)`, msgs, app.SyncJobNeedsReview); err != nil {
		t.Fatal(err)
	}
	log := `{"ts":"2026-01-01T00:00:00Z","level":"error","kind":"apply_failed","source":"native","cursor_id":77,"project_key":"beta","messages":1}`
	if err := os.WriteFile(filepath.Join(f.Svc.Home(), "sync.log"), []byte(log), 0600); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	status := f.Model.SyncStatus.Peek()
	if status.ReviewJobs != 1 || status.PausedJobs != 1 || status.RetryableJobs() != 0 {
		t.Fatalf("uncertain job was counted as retryable: %+v", status)
	}
	tt := mount(t, f)
	f.Model.Navigate(model.Target{Page: model.PageOrganize, View: "jobs"})
	waitFor(t, tt, "批次 #1 · 1 条消息")
	clickOK(t, tt, "批次 #1 · 1 条消息")
	waitFor(t, tt, "待核对")
	if tt.HasText("恢复挂起") || !tt.HasText("丢弃此批…") {
		t.Fatal("uncertain job must not offer a retry action")
	}
	if !strings.Contains(strings.Join(tt.Texts(), " "), "模型已返回结果，本地写入未确认") {
		t.Fatal("missing local write failure explanation")
	}
	if tt.HasText("检查合并后的记录") || tt.HasText("游标 77") {
		t.Fatal("review diagnostics revealed a missing source")
	}
	if _, err := db.Exec(`UPDATE sync_jobs SET retry_at=-1 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	waitFor(t, tt, "已挂起")
	waitFor(t, tt, "恢复挂起")
}
