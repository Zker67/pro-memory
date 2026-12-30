package tidy

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/uitest"
	"github.com/Zker67/pro-memory/pkg/app"
)

func mount(t *testing.T, f *uitest.Fixture) *ui.Tester {
	t.Helper()
	f.Model.Page.Set(model.PageOrganize)
	tt := ui.NewTester(func() {
		kit.Install(ui.Current())
		f.Model.WatchPending(ui.Current())
		View(f.Model)
	}, 1440, 860)
	uitest.Settle(tt)
	return tt
}

func clickOK(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("click %q: %v\ntexts: %q", label, err, tt.Texts())
	}
	uitest.Settle(tt)
}

func addDuplicates(t *testing.T, f *uitest.Fixture) {
	t.Helper()
	for _, c := range []string{"部署用 docker compose 跑在 VPS 上", "部署用 docker compose 跑在 VPS 主机上"} {
		if _, err := f.Svc.AddFact(f.Beta.Key, "workflow", "", c); err != nil {
			t.Fatal(err)
		}
	}
}

func waitFor(t *testing.T, tt *ui.Tester, text string) {
	t.Helper()
	for i := 0; i < 60 && !tt.HasText(text); i++ {
		uitest.Settle(tt)
	}
	if !tt.HasText(text) {
		t.Fatalf("missing %q in %q", text, tt.Texts())
	}
}

func checkReads(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("signals read outside bindings: %v", u)
	}
	if st := tt.StaticEffects(); len(st) > 0 {
		t.Fatalf("static effects: %v", st)
	}
}

// A near-duplicate pair waits in the 待处理 tab; A merges it into the longer text and supersedes the other.
func TestReviewDeskMergesNearDuplicates(t *testing.T) {
	f := uitest.New(t)
	addDuplicates(t, f)
	tt := mount(t, f)
	waitFor(t, tt, "部署用 docker compose 跑在 VPS 主机上")
	for _, s := range []string{"待处理", "后台整理", "瘦身提案", "逐条核对 1 · 可批量 0", "近似重复", "保留这条", "合并后", "1 / 1"} {
		if !tt.HasText(s) {
			t.Fatalf("missing %q in %q", s, tt.Texts())
		}
	}
	tt.Key(0, ui.KeyA)
	waitFor(t, tt, "已合并 2 条")
	active, _ := f.Svc.Facts(app.FactFilter{Key: f.Beta.Key})
	superseded, _ := f.Svc.Facts(app.FactFilter{Key: f.Beta.Key, Status: app.StatusSuperseded})
	var kept bool
	for _, fa := range active {
		kept = kept || fa.Content == "部署用 docker compose 跑在 VPS 主机上"
	}
	if !kept || len(superseded) != 1 {
		t.Fatalf("the longer one is kept, the other superseded: active=%+v superseded=%d", active, len(superseded))
	}
	waitFor(t, tt, "记忆很整洁")
	checkReads(t, tt)
}

// D keeps both and ignores the finding; the toast's 撤销 brings it back.
func TestDismissAndUndo(t *testing.T) {
	f := uitest.New(t)
	addDuplicates(t, f)
	tt := mount(t, f)
	waitFor(t, tt, "都保留")
	clickOK(t, tt, "都保留")
	waitFor(t, tt, "已忽略")
	if r, _ := f.Svc.Inspect(app.TidyScope{IncludeGlobal: true}); len(r.NearDuplicates) != 0 {
		t.Fatalf("the dismissed pair leaves the sweep: %+v", r.NearDuplicates)
	}
	clickOK(t, tt, "撤销")
	waitFor(t, tt, "部署用 docker compose 跑在 VPS 主机上")
	if r, _ := f.Svc.Inspect(app.TidyScope{IncludeGlobal: true}); len(r.NearDuplicates) != 1 {
		t.Fatalf("undo brings it back: %+v", r.NearDuplicates)
	}
	checkReads(t, tt)
}

// An oversized fact is split at sentence ends; 拆分 writes the parts and supersedes the original.
func TestSplitTooLong(t *testing.T) {
	f := uitest.New(t)
	long := strings.Repeat("发布流程先在预发环境验证全部接口再切流量。", 8) + strings.Repeat("回滚时保留最近三个镜像版本并记录原因。", 6)
	orig, err := f.Svc.AddFact(f.Alpha.Key, "workflow", "", long)
	if err != nil {
		t.Fatal(err)
	}
	tt := mount(t, f)
	f.Model.Navigate(model.Target{Page: model.PageOrganize, View: "kind:" + app.FindingTooLong})
	waitFor(t, tt, "拆分后")
	clickOK(t, tt, "拆分")
	waitFor(t, tt, "已拆成")
	if got, _ := f.Svc.Fact(orig.ID); got.Status != app.StatusSuperseded && got.Status != app.StatusActive {
		t.Fatalf("the original: %s", got.Status)
	}
	active, _ := f.Svc.Facts(app.FactFilter{Key: f.Alpha.Key})
	n := 0
	for _, fa := range active {
		if len([]rune(fa.Content)) > app.MaxFactRunes {
			t.Fatalf("a part is still too long: %d", len([]rune(fa.Content)))
		}
		if strings.Contains(fa.Content, "预发环境") || strings.Contains(fa.Content, "回滚") {
			n++
		}
	}
	if n < 2 {
		t.Fatalf("split into parts: %+v", active)
	}
	checkReads(t, tt)
}

// A project whose directory is gone can be handled in a batch: 清理 opens the prune dialog.
func TestRegistryFindingOpensPrune(t *testing.T) {
	f := uitest.New(t)
	if err := os.RemoveAll(f.Beta.Root); err != nil {
		t.Fatal(err)
	}
	tt := mount(t, f)
	f.Model.Navigate(model.Target{Page: model.PageOrganize, View: model.GroupBatch})
	waitFor(t, tt, "目录已不存在")
	clickOK(t, tt, "清理")
	waitFor(t, tt, "清理失效项目")
	checkReads(t, tt)
}

// With nothing found the desk says so, and why a run cannot happen without a model.
func TestCleanOverview(t *testing.T) {
	f := uitest.New(t)
	tt := mount(t, f)
	waitFor(t, tt, "记忆很整洁")
	if !tt.HasText("没有待处理的问题") || !tt.HasText("未就绪") {
		t.Fatalf("overview: %q", tt.Texts())
	}
	clickOK(t, tt, "瘦身提案")
	waitFor(t, tt, "全部项目")
	waitFor(t, tt, "整理模型还没准备好")
	checkReads(t, tt)
}

// fakeModel answers chat completions as an OpenAI-compatible server, merging the two duplicates.
func fakeModel(t *testing.T, ids func() []string) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		proposal := map[string]any{
			"merges": []map[string]any{{"ids": ids(), "replacement": "部署：docker compose 运行在 VPS 上", "category": "workflow"}},
			"retire": []any{}, "project_notes_md": "",
		}
		raw, _ := json.Marshal(proposal)
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": map[string]any{"content": string(raw)}}}})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestProposalIsReviewedThenApplied(t *testing.T) {
	f := uitest.New(t)
	addDuplicates(t, f)
	srv := fakeModel(t, func() []string {
		r, _ := f.Svc.Inspect(app.TidyScope{Key: f.Beta.Key})
		var ids []string
		for _, fa := range r.NearDuplicates[0].Facts {
			ids = append(ids, fa.ID)
		}
		return ids
	})
	for k, v := range map[string]string{"llm.provider": "openai", "llm.base_url": srv.URL, "llm.model": "fake", "llm.timeout_s": "10"} {
		if _, err := f.Svc.SetConfig(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Svc.SetLLMKey("sk-test-0123456789"); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	tt := mount(t, f)
	f.Model.Navigate(model.Target{Page: model.PageOrganize, View: "slim", Project: f.Beta.Key})
	uitest.Settle(tt)
	clickOK(t, tt, "生成提案")
	waitFor(t, tt, "合并 1 · 退役 0")
	if !tt.HasText("＋ 部署：docker compose 运行在 VPS 上") {
		t.Fatalf("the proposal is shown for review: %q", tt.Texts())
	}
	clickOK(t, tt, "应用提案")
	waitFor(t, tt, "已应用瘦身提案")
	active, _ := f.Svc.Facts(app.FactFilter{Key: f.Beta.Key})
	superseded, _ := f.Svc.Facts(app.FactFilter{Key: f.Beta.Key, Status: app.StatusSuperseded})
	var merged bool
	for _, fa := range active {
		merged = merged || fa.Content == "部署：docker compose 运行在 VPS 上"
	}
	if !merged || len(superseded) != 2 {
		t.Fatalf("merge writes the replacement and supersedes both: active=%d superseded=%d", len(active), len(superseded))
	}
}

func TestLogAndAMissingCLI(t *testing.T) {
	f := uitest.New(t)
	for k, v := range map[string]string{"llm.provider": "openai", "llm.model": "fake"} {
		if _, err := f.Svc.SetConfig(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Svc.SetLLMKey("sk-test-0123456789"); err != nil {
		t.Fatal(err)
	}
	appendLog(t, f, `{"ts":"2026-12-16T10:00:00+08:00","level":"error","mode":"background","project":"beta","kind":"content_rejection","detail":"policy"}`)
	f.Model.Reload()
	tt := mount(t, f)
	f.Model.Navigate(model.Target{Page: model.PageOrganize, View: "log"})
	waitFor(t, tt, "内容审核拒绝")
	uitest.Settle(tt)
	clickOK(t, tt, "立即整理")
	waitFor(t, tt, "整理没有完成")
	if !tt.HasText("整理没有完成") || f.Model.SyncBusy.Peek() != "" {
		t.Fatalf("a failed run is reported and the button frees up: %q", tt.Texts())
	}
}

func appendLog(t *testing.T, f *uitest.Fixture, line string) {
	t.Helper()
	path := filepath.Join(f.Svc.Home(), "sync.log")
	if err := os.WriteFile(path, []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestApplyingUsesTheReportTheProposalWasMadeFor(t *testing.T) {
	f := uitest.New(t)
	addDuplicates(t, f)
	var planned []string
	srv := fakeModel(t, func() []string {
		r, _ := f.Svc.Inspect(app.TidyScope{Key: f.Beta.Key})
		planned = nil
		for _, fa := range r.NearDuplicates[0].Facts {
			planned = append(planned, fa.ID)
		}
		return planned
	})
	for k, v := range map[string]string{"llm.provider": "openai", "llm.base_url": srv.URL, "llm.model": "fake", "llm.timeout_s": "10"} {
		if _, err := f.Svc.SetConfig(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Svc.SetLLMKey("sk-test-0123456789"); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	tt := mount(t, f)
	f.Model.Navigate(model.Target{Page: model.PageOrganize, View: "slim", Project: f.Beta.Key})
	uitest.Settle(tt)
	clickOK(t, tt, "生成提案")
	waitFor(t, tt, "合并 1 · 退役 0")
	// While the proposal is under review, a background write drops the pair from the live report.
	if _, err := f.Svc.ForgetFact(planned[1]); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	uitest.Settle(tt)
	if !tt.HasText("− 部署用 docker compose 跑在 VPS 上") {
		t.Fatalf("the proposal still shows what it merges: %q", tt.Texts())
	}
	clickOK(t, tt, "应用提案")
	active, _ := f.Svc.Facts(app.FactFilter{Key: f.Beta.Key})
	var merged bool
	for _, fa := range active {
		merged = merged || (fa.Content == "部署：docker compose 运行在 VPS 上" && fa.ProjectKey == f.Beta.Key)
	}
	if !merged {
		t.Fatalf("the replacement lands in beta, where its originals were: %+v", active)
	}
}

func TestDropPausedBatch(t *testing.T) {
	f := uitest.New(t)
	db, err := sql.Open("sqlite", filepath.Join(f.Svc.Home(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	msgs := `[{"source":"wake","agent_id":"codex","cursor_id":77,"project":{"key":"beta","name":"beta"},"role":"user","text":"用 sk-abcdefghijklmnopqrstuvwx 部署   预发环境"}]`
	if _, err := db.Exec(`INSERT INTO sync_jobs(source, messages, failures, retry_at) VALUES ('wake', ?, 1, -1)`, msgs); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	tt := mount(t, f)
	f.Model.Navigate(model.Target{Page: model.PageOrganize, View: "jobs"})
	waitFor(t, tt, "批次 #1 · 1 条消息")
	clickOK(t, tt, "批次 #1 · 1 条消息")
	waitFor(t, tt, "来源已停用、撤权或归属不明，内容已隐藏")
	for _, text := range tt.Texts() {
		if strings.Contains(text, "预发环境") || strings.Contains(text, "游标 77") {
			t.Fatalf("unverified batch exposed details: %q", text)
		}
	}
	if _, err := f.Svc.SetConfig("collector.root.codex", filepath.Join(f.Root, "codex")); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	waitFor(t, tt, "来源 wake · 游标 77")
	for _, text := range tt.Texts() {
		if strings.Contains(text, "sk-abcdefghijklmnop") {
			t.Fatalf("preview leaks a key: %q", text)
		}
	}
	if !tt.HasText("用 [REDACTED] 部署 预发环境") {
		t.Fatalf("missing redacted preview: %q", tt.Texts())
	}
	clickOK(t, tt, "丢弃此批…")
	waitFor(t, tt, "丢弃这批消息？")
	clickOK(t, tt, "丢弃此批")
	waitFor(t, tt, "已丢弃")
	jobs, err := f.Svc.SyncJobs(0)
	if err != nil || len(jobs) != 0 {
		t.Fatalf("batch should be gone: %+v %v", jobs, err)
	}
	if st, _ := f.Svc.SyncStatus(); st.PausedJobs != 0 {
		t.Fatalf("paused count not refreshed: %+v", st)
	}
	log, _ := os.ReadFile(filepath.Join(f.Svc.Home(), "sync.log"))
	if !strings.Contains(string(log), `"kind":"job_dropped"`) || !strings.Contains(string(log), `"mode":"gui"`) {
		t.Fatalf("missing audit line: %s", log)
	}
}
