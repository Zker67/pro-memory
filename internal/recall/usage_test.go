package recall

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestJevUsageIsolation(t *testing.T) {
	home := t.TempDir()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"model":"private-model-identifier","answers":{"has_cross_project_write":{"noul":0.99},"write::P01":{"noul":0.97}},"usage":{"input_tokens":77,"output_tokens":500,"detail":"secret-detail"}}`)
	}))
	defer srv.Close()
	cfg := config.Default()
	cfg.Recall.Mode = "decision"
	cfg.Recall.BaseURL = srv.URL
	cfg.Recall.APIKeyEnv = "PRO_MEMORY_TEST_API_KEY"
	t.Setenv(cfg.Recall.APIKeyEnv, "secret-key")
	e := NewEngine(home, cfg, nil)
	ctx, flush := BufferJevUsage(context.Background(), home)
	result, err := e.ConfirmWriteTargetsWithJev(ctx, store.ProjectRecord{}, false, "secret-transcript", []store.ProjectRecord{{Name: "secret-project"}})
	if err != nil || len(result) != 1 {
		t.Fatalf("write target: %v %v", result, err)
	}
	path := filepath.Join(home, usageFile)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("log written before hook output")
	}
	flush()
	flush()
	<-ctx.Value(usageBufferKey{}).(*usageBuffer).start()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "secret") || strings.Contains(string(data), "private") || strings.Contains(string(data), "output_tokens") {
		t.Fatal("sensitive data or output usage logged")
	}
	var u JevUsage
	if json.Unmarshal(data, &u) != nil || u.Stage != stageWrite || u.InputTokens == nil || *u.InputTokens != 77 || u.Model != "other" || u.HTTPStatus != 200 || u.RequestBytes <= 0 {
		t.Fatalf("unexpected write usage %s", data)
	}
}

func TestJevUsageOptional(t *testing.T) {
	for _, raw := range []string{`{}`, `null`, `{"input_tokens":null}`, `{"input_tokens":-1}`, `{"input_tokens":"unknown"}`, `{"output_tokens":62}`} {
		if reportedInput(json.RawMessage(raw)) != nil {
			t.Errorf("unknown read as billed: %s", raw)
		}
	}
	if z := reportedInput(json.RawMessage(`{"input_tokens":0}`)); z == nil || *z != 0 {
		t.Fatal("lost explicit zero")
	}
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, usageFile), 0700); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"answers":{"needs_memory":{"noul":0.99}},"usage":{"input_tokens":"broken"}}`)
	}))
	defer srv.Close()
	cfg := config.Default()
	cfg.Recall.BaseURL = srv.URL
	out, err := NewEngine(home, cfg, nil).callSystemOne(context.Background(), "test", stageVerify, map[string]any{})
	if err != nil || out.Answers["needs_memory"].Noul != 0.99 {
		t.Fatalf("telemetry changed response: %v", err)
	}
}

func TestUsageCountsErrorReceiptsWithoutLeakingResponses(t *testing.T) {
	home := t.TempDir()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"error":"sensitive upstream failure","usage":{"input_tokens":39}}`)
	}))
	defer srv.Close()
	cfg := config.Default()
	cfg.Recall.BaseURL = srv.URL
	eng := NewEngine(home, cfg, nil)
	if _, err := eng.callSystemOne(context.Background(), "test", stageRoute, map[string]any{"state": "sensitive input"}); err == nil {
		t.Fatal("error response should still trigger fallback")
	}
	srv.Close()
	if _, err := eng.callSystemOne(context.Background(), "test", stageRank, map[string]any{}); err == nil {
		t.Fatal("expected connection error")
	}
	var rows []JevUsage
	skipped, err := ReadJevUsage(home, time.Time{}, func(u JevUsage) { rows = append(rows, u) })
	if err != nil || skipped != 0 || len(rows) != 2 || !rows[0].Failed || rows[0].HTTPStatus != 429 || rows[0].InputTokens == nil || *rows[0].InputTokens != 39 || !rows[1].Failed || rows[1].HTTPStatus != 0 || rows[1].InputTokens != nil {
		t.Fatalf("unexpected error accounting %+v skipped=%d err=%v", rows, skipped, err)
	}
	data, err := os.ReadFile(filepath.Join(home, usageFile))
	if err != nil || strings.Contains(string(data), "sensitive") || strings.Contains(string(data), srv.URL) {
		t.Fatal("usage should never log request or error body")
	}
}
