package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
)

func newCompatTestClient(t *testing.T, provider, baseURL string) (*Client, string) {
	t.Helper()
	home := t.TempDir()
	cfg := config.Default()
	_ = cfg.SetKey("llm.provider", provider)
	_ = cfg.SetKey("llm.base_url", baseURL)
	_ = cfg.SetKey("llm.model", "compat-model")
	_ = cfg.SetKey("llm.thinking", "disabled")
	_ = cfg.SetKey("llm.json_mode", "true")
	if err := config.SaveAPIKey(home, "compat-key"); err != nil {
		t.Fatalf("save key: %v", err)
	}
	return NewClient(home, cfg), home
}

func TestOpenAIParamDowngradeRetriesOnceWithoutRejectedField(t *testing.T) {
	for _, tc := range []struct {
		field string
		msg   string
	}{
		{"thinking", `{"error":{"message":"Unrecognized request argument supplied: thinking","type":"invalid_request_error"}}`},
		{"temperature", `{"error":{"message":"Unsupported value: 'temperature' does not support 0.1 with this model."}}`},
		{"response_format", `{"error":{"message":"response_format json_object is not supported by this model"}}`},
	} {
		t.Run(tc.field, func(t *testing.T) {
			var bodies []map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				bodies = append(bodies, body)
				if _, has := body[tc.field]; has {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(tc.msg))
					return
				}
				_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"add_facts\":[]}"},"finish_reason":"stop"}]}`))
			}))
			defer srv.Close()

			c, home := newCompatTestClient(t, "openai", srv.URL)
			out, err := c.Complete(context.Background(), "sys", "user")
			if err != nil || !strings.Contains(out, "add_facts") {
				t.Fatalf("expected downgrade retry to succeed, got out=%q err=%v", out, err)
			}
			if len(bodies) != 2 {
				t.Fatalf("expected exactly 2 requests, got %d", len(bodies))
			}
			if _, has := bodies[1][tc.field]; has {
				t.Fatalf("retry must drop %s", tc.field)
			}
			// Subsequent calls on the same client skip the rejected field without another 400.
			_, _ = c.Complete(context.Background(), "sys", "user")
			if len(bodies) != 3 {
				t.Fatalf("expected the drop to persist for the client, got %d requests", len(bodies))
			}
			logRaw, _ := os.ReadFile(filepath.Join(home, "sync.log"))
			if !strings.Contains(string(logRaw), "llm_param_downgrade") {
				t.Fatalf("expected downgrade to be logged, got %q", logRaw)
			}
		})
	}
}

func TestOpenAIParamDowngradeHandlesSeveralRejectedFields(t *testing.T) {
	// A gateway that rejects both thinking and response_format must converge within one Complete call,
	// instead of failing every call for the rest of the process.
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		if _, has := body["thinking"]; has {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Unrecognized request argument supplied: thinking"}}`))
			return
		}
		if _, has := body["response_format"]; has {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"response_format json_object is not supported by this model"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"add_facts\":[]}"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()

	c, _ := newCompatTestClient(t, "openai", srv.URL)
	out, err := c.Complete(context.Background(), "sys", "user")
	if err != nil || !strings.Contains(out, "add_facts") {
		t.Fatalf("expected two downgrades then success, got out=%q err=%v (requests=%d)", out, err, len(bodies))
	}
	if len(bodies) != 3 {
		t.Fatalf("expected 3 requests (two drops), got %d", len(bodies))
	}
	_, _ = c.Complete(context.Background(), "sys", "user")
	if len(bodies) != 4 {
		t.Fatalf("both drops must persist for the client, got %d requests", len(bodies))
	}
}

func TestOpenAIParamDowngradeIsBounded(t *testing.T) {
	// A gateway that keeps naming the same (already dropped) field never loops.
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"Unrecognized request argument supplied: thinking"}}`))
	}))
	defer srv.Close()
	c, _ := newCompatTestClient(t, "openai", srv.URL)
	if _, err := c.Complete(context.Background(), "sys", "user"); err == nil {
		t.Fatalf("expected failure")
	}
	if calls != 2 {
		t.Fatalf("expected one drop + one retry, got %d calls", calls)
	}
}

func TestClientDroppedParamsAreConcurrencySafe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if _, has := body["thinking"]; has {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Unrecognized request argument supplied: thinking"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"add_facts\":[]}"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()
	c, _ := newCompatTestClient(t, "openai", srv.URL)
	done := make(chan error, 8)
	for i := 0; i < 8; i++ {
		go func() {
			_, err := c.Complete(context.Background(), "sys", "user")
			done <- err
		}()
	}
	for i := 0; i < 8; i++ {
		if err := <-done; err != nil {
			t.Fatalf("concurrent complete: %v", err)
		}
	}
}

func TestOpenAIContentPolicyAndQuotaNeverDowngrade(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		check  func(error) bool
	}{
		{"content policy keeps bisect path", 400, `{"error":{"code":"content_policy_violation","message":"unsupported value in thinking request"}}`, IsContentRejection},
		{"quota", 400, `{"error":{"message":"insufficient_quota: temperature cannot be used"}}`, IsQuotaError},
		{"context length", 400, `{"error":{"message":"This model's maximum context length is 65536 tokens"}}`, IsInputError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c, _ := newCompatTestClient(t, "openai", srv.URL)
			_, err := c.Complete(context.Background(), "sys", "user")
			if err == nil || calls != 1 || !tc.check(err) {
				t.Fatalf("expected single failed call classified correctly, calls=%d err=%v", calls, err)
			}
		})
	}
}

func TestTruncatedOutputIsReportedAsInputError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"add_facts\":[{\"content\":\"half"},"finish_reason":"length"}]}`))
	}))
	defer srv.Close()
	c, _ := newCompatTestClient(t, "openai", srv.URL)
	_, err := c.Complete(context.Background(), "sys", "user")
	if !IsTruncated(err) || !IsInputError(err) {
		t.Fatalf("expected TruncatedError classified as input error, got %v", err)
	}

	// A complete JSON object that happens to end at the limit is still accepted.
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"add_facts\":[]}"},"finish_reason":"length"}]}`))
	}))
	defer okSrv.Close()
	c2, _ := newCompatTestClient(t, "openai", okSrv.URL)
	if _, err := c2.Complete(context.Background(), "sys", "user"); err != nil {
		t.Fatalf("complete JSON at length limit must pass, got %v", err)
	}

	antSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"{\"add_facts\":["}],"stop_reason":"max_tokens"}`))
	}))
	defer antSrv.Close()
	c3, _ := newCompatTestClient(t, "anthropic", antSrv.URL)
	if _, err := c3.Complete(context.Background(), "sys", "user"); !IsTruncated(err) {
		t.Fatalf("expected anthropic max_tokens truncation, got %v", err)
	}
}
