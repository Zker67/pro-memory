package history_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/uitest"
	"github.com/Zker67/pro-memory/internal/native/testdata/clients"
	"github.com/Zker67/pro-memory/pkg/app"
)

func TestRefreshFromClientAndKeyboard(t *testing.T) {
	f := sample(t)
	tt := mount(t, f, 1440, 860)
	check(t, tt, "3 个会话")
	click(t, tt, "Claude Code")
	check(t, tt, "1 个会话")

	cfg := f.Svc.Config()
	for _, host := range []string{"claude", "codex"} {
		root := cfg.Collector.Roots[host]
		if host == "codex" {
			root = filepath.Join(root, "sessions")
		}
		err := clients.Write(filepath.Join(root, "additional"), host, f.Alpha.Root, host+" 新写入的问题", "补扫读到的回答", time.Now().Unix()-30)
		if err != nil {
			t.Fatal(err)
		}
	}
	// The mount has no watcher. Only an actual scan can reveal these threads.
	click(t, tt, "刷新会话列表")
	check(t, tt, "2 个会话", "claude 新写入的问题")
	if got, err := f.Svc.History(t.Context(), app.HistoryFilter{}); err != nil || got.Total != 4 {
		t.Fatalf("scoped refresh changed another client: %d %v", got.Total, err)
	}
	click(t, tt, "全部")
	check(t, tt, "4 个会话")
	tt.Key(ui.Cmd, ui.KeyR)
	tt.Key(ui.Cmd, ui.KeyR)
	check(t, tt, "5 个会话", "codex 新写入的问题")
	if n, err := f.Svc.History(t.Context(), app.HistoryFilter{Query: "补扫读到的回答"}); err != nil || n.Total != 2 {
		t.Fatalf("unexpected search results %d %v", n.Total, err)
	}
}

func TestRefreshStatusReflectsInitialScan(t *testing.T) {
	f := sample(t)
	tt := mount(t, f, 1440, 860)
	check(t, tt, "3 个会话")
	status := f.Model.SyncStatus.Peek()
	status.Sources = append([]app.SourceStatus(nil), status.Sources...)
	for i := range status.Sources {
		if status.Sources[i].Host == "codex" {
			status.Sources[i].State = "scanning"
		}
	}
	f.Model.SyncStatus.Set(status)
	uitest.Settle(tt)
	check(t, tt, "正在核对 Codex")
	if err := tt.Focus("搜索会话原文…"); err != nil {
		t.Fatal(err)
	}
	tt.Type("尚未被收录的独立会话标题")
	uitest.Settle(tt)
	check(t, tt, "0 个会话")
	if tt.HasText("没有匹配的会话") {
		t.Fatal("unfinished index was treated as final")
	}
	f.Model.Reload()
	check(t, tt, "没有匹配的会话")
	if tt.HasText("正在核对 Codex") {
		t.Fatal("scan status stuck after reload")
	}
}

func TestRefreshPartialSourceShowsWarning(t *testing.T) {
	f := sample(t)
	if _, err := f.Svc.SetConfig("collector.root.gemini", filepath.Join(f.Root, "missing")); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	tt := mount(t, f, 1440, 860)
	check(t, tt, "3 个会话")
	click(t, tt, "刷新会话列表")
	check(t, tt, "Gemini CLI 的记录可能不完整", "3 个会话")
	click(t, tt, "Claude Code")
	check(t, tt, "1 个会话")
	if tt.HasText("Gemini CLI 的记录可能不完整") {
		t.Fatal("unrelated warning persisted in a healthy client")
	}
}
