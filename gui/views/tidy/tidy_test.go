package tidy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

func TestHygieneFixesInPlaceWithoutAModel(t *testing.T) {
	f := uitest.New(t)
	addDuplicates(t, f)
	tt := mount(t, f)
	if !tt.HasText("近重复") || !tt.HasText("部署用 docker compose 跑在 VPS 上") {
		t.Fatalf("hygiene groups: %q", tt.Texts())
	}
	if !tt.HasText("整理模型未就绪：还没有配置模型密钥") {
		t.Fatalf("the sync panel says why it cannot run: %q", tt.Texts())
	}
	if err := tt.Click("生成瘦身提案"); err == nil {
		uitest.Settle(tt)
		if tt.HasText("正在请整理模型给出合并与退役建议…") {
			t.Fatal("planning is disabled without a model")
		}
	}
	clickOK(t, tt, "遗忘")
	if tt.HasExactText("近重复") {
		t.Fatalf("forgetting one of the pair clears the cluster: %q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked reads: %v", u)
	}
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
	clickOK(t, tt, "生成瘦身提案")
	for i := 0; i < 20 && !tt.HasText("合并 1 组"); i++ {
		uitest.Settle(tt)
	}
	if !tt.HasText("合并 1 组") || !tt.HasText("＋ 部署：docker compose 运行在 VPS 上") {
		t.Fatalf("the proposal is shown for review: %q", tt.Texts())
	}
	clickOK(t, tt, "应用提案")
	if !tt.HasText("已应用瘦身提案") {
		t.Fatalf("applying reports: %q", tt.Texts())
	}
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

func TestSyncPanelShowsTheLogAndReportsAMissingCLI(t *testing.T) {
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
	if !tt.HasText("内容审核拒绝") {
		t.Fatalf("sync.log entries are listed: %q", tt.Texts())
	}
	clickOK(t, tt, "立即整理")
	for i := 0; i < 20 && !tt.HasText("整理没有完成"); i++ {
		uitest.Settle(tt)
	}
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
	clickOK(t, tt, "生成瘦身提案")
	for i := 0; i < 20 && !tt.HasText("合并 1 组"); i++ {
		uitest.Settle(tt)
	}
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
