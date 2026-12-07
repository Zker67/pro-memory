package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
)

func TestOpenAIClientCredentialsThinkingAndJSONMode(t *testing.T) {
	home := t.TempDir()
	var capturedAuth string
	var capturedBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedAuth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&capturedBody); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"add_facts\":[],\"supersede\":[]}"}}]}`))
	}))
	defer srv.Close()

	cfg := config.Default()
	_ = cfg.SetKey("llm.provider", "openai")
	_ = cfg.SetKey("llm.base_url", srv.URL)
	_ = cfg.SetKey("llm.model", "deepseek-v4.1-flash")
	_ = cfg.SetKey("llm.api_key_env", "NON_EXISTENT_PRO_MEMORY_TEST_KEY")
	_ = cfg.SetKey("llm.thinking", "disabled")
	_ = cfg.SetKey("llm.json_mode", "true")

	if err := config.Save(home, cfg); err != nil {
		t.Fatalf("save config: %v", err)
	}
	if err := config.SaveAPIKey(home, "test-secret-value-999"); err != nil {
		t.Fatalf("save api key: %v", err)
	}

	// Ensure config.json never contains the plaintext API key.
	cfgBytes, err := os.ReadFile(config.ConfigPath(home))
	if err != nil {
		t.Fatalf("read config.json: %v", err)
	}
	if strings.Contains(string(cfgBytes), "test-secret-value-999") {
		t.Fatalf("config.json leaked plaintext API key")
	}

	// Ensure SanitizedMap never exposes the plaintext API key.
	sanitizedJSON, _ := json.Marshal(cfg.SanitizedMap(home))
	if strings.Contains(string(sanitizedJSON), "test-secret-value-999") {
		t.Fatalf("SanitizedMap leaked plaintext API key")
	}

	client := NewClient(home, cfg)
	if client.KeySource() != "credentials.json" {
		t.Fatalf("expected key source credentials.json, got %q", client.KeySource())
	}
	out, err := client.Complete(context.Background(), "sys", "user")
	if err != nil {
		t.Fatalf("complete failed: %v", err)
	}
	if !strings.Contains(out, "add_facts") {
		t.Fatalf("unexpected response: %s", out)
	}
	if capturedAuth != "Bearer test-secret-value-999" {
		t.Fatalf("unexpected auth header: %q", capturedAuth)
	}
	thinking, ok := capturedBody["thinking"].(map[string]any)
	if !ok || thinking["type"] != "disabled" {
		t.Fatalf("expected thinking.type=disabled in request body, got %#v", capturedBody["thinking"])
	}
	respFmt, ok := capturedBody["response_format"].(map[string]any)
	if !ok || respFmt["type"] != "json_object" {
		t.Fatalf("expected response_format.type=json_object in request body, got %#v", capturedBody["response_format"])
	}
}
