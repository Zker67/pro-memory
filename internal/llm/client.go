package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/syncer"
)

// Client sends chat-completion style prompts to the user's configured consolidation model.
type Client struct {
	cfg        config.LLMConfig
	apiKey     string
	keySource  string
	homeDir    string
	httpClient *http.Client
	// dropped records request parameters a gateway rejected as unsupported; lives for this process only.
	droppedMu sync.Mutex
	dropped   map[string]bool
}

func NewClient(homeDir string, cfg config.Config) *Client {
	timeout := time.Duration(cfg.LLM.TimeoutS) * time.Second
	if timeout <= 0 {
		timeout = config.DefaultLLMTimeoutS * time.Second
	}
	key, src := cfg.ResolveAPIKey(homeDir)
	return &Client{
		cfg:        cfg.LLM,
		apiKey:     key,
		keySource:  src,
		homeDir:    homeDir,
		httpClient: &http.Client{Timeout: timeout},
		dropped:    make(map[string]bool),
	}
}

func (c *Client) KeySource() string {
	return c.keySource
}

func (c *Client) Ready() error {
	if c.cfg.Provider == "" || c.cfg.Provider == "none" {
		return errors.New("llm.provider is disabled (none)")
	}
	if strings.TrimSpace(c.cfg.Model) == "" {
		return errors.New("llm.model is not configured")
	}
	if c.cfg.Provider != "ollama" && c.apiKey == "" {
		return fmt.Errorf("missing API key (set env %q or run `pro-memory setup --api-key <key>`)", c.cfg.APIKeyEnv)
	}
	return nil
}

func (c *Client) Complete(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	if err := c.Ready(); err != nil {
		return "", err
	}
	switch c.cfg.Provider {
	case "openai":
		return c.completeOpenAI(ctx, systemPrompt, userPrompt)
	case "anthropic":
		return c.completeAnthropic(ctx, systemPrompt, userPrompt)
	case "gemini":
		return c.completeGemini(ctx, systemPrompt, userPrompt)
	case "ollama":
		return c.completeOllama(ctx, systemPrompt, userPrompt)
	default:
		return "", fmt.Errorf("unsupported llm.provider %q", c.cfg.Provider)
	}
}

func (c *Client) completeOpenAI(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	base := strings.TrimRight(c.cfg.BaseURL, "/")
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	endpoint := base + "/chat/completions"
	body, err := c.postWithDowngrade(ctx, endpoint, map[string]string{
		"Authorization": "Bearer " + c.apiKey,
	}, func() map[string]any {
		payload := map[string]any{
			"model": c.cfg.Model,
			"messages": []map[string]string{
				{"role": "system", "content": systemPrompt},
				{"role": "user", "content": userPrompt},
			},
		}
		if c.cfg.Thinking != "enabled" {
			payload["temperature"] = 0.1
		}
		if c.cfg.Thinking == "enabled" || c.cfg.Thinking == "disabled" {
			payload["thinking"] = map[string]string{"type": c.cfg.Thinking}
		}
		if c.cfg.JSONMode {
			payload["response_format"] = map[string]string{"type": "json_object"}
		}
		return payload
	})
	if err != nil {
		return "", err
	}
	var resp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", fmt.Errorf("decode openai response: %w", err)
	}
	if len(resp.Choices) == 0 {
		return "", errors.New("openai response contained no choices")
	}
	content := resp.Choices[0].Message.Content
	if resp.Choices[0].FinishReason == "length" {
		if _, ok := ExtractLLMJSONObject(content); !ok {
			return "", &TruncatedError{Provider: "openai"}
		}
	}
	return content, nil
}

// maxParamDowngrades bounds retries: each optional parameter (response_format, temperature, thinking)
// can be dropped at most once, so a gateway rejecting several of them still converges.
const maxParamDowngrades = 3

// postWithDowngrade sends the payload and, on an HTTP 400 naming a sent parameter as unsupported,
// drops that parameter and retries, once per distinct parameter. Drops persist for this client's lifetime.
func (c *Client) postWithDowngrade(ctx context.Context, endpoint string, headers map[string]string, build func() map[string]any) ([]byte, error) {
	payloadFor := func() map[string]any {
		p := build()
		c.droppedMu.Lock()
		for key := range c.dropped {
			delete(p, key)
		}
		c.droppedMu.Unlock()
		return p
	}
	for attempt := 0; ; attempt++ {
		payload := payloadFor()
		body, err := c.postJSON(ctx, endpoint, headers, payload)
		if err == nil {
			return body, nil
		}
		if attempt >= maxParamDowngrades {
			return nil, err
		}
		param := paramDowngrade(err, payload)
		if param == "" {
			return nil, err
		}
		c.droppedMu.Lock()
		c.dropped[param] = true
		c.droppedMu.Unlock()
		syncer.AppendSyncLog(c.homeDir, syncer.SyncLogEntry{
			Level:  "warn",
			Kind:   "llm_param_downgrade",
			Detail: fmt.Sprintf("provider=%s model=%s rejected %q (HTTP 400); retrying without it", c.cfg.Provider, c.cfg.Model, param),
		})
	}
}

func (c *Client) completeAnthropic(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	base := strings.TrimRight(c.cfg.BaseURL, "/")
	if base == "" {
		base = "https://api.anthropic.com"
	}
	endpoint := base + "/v1/messages"
	body, err := c.postWithDowngrade(ctx, endpoint, map[string]string{
		"x-api-key":         c.apiKey,
		"anthropic-version": "2023-06-01",
	}, func() map[string]any {
		payload := map[string]any{
			"model":      c.cfg.Model,
			"max_tokens": 2048,
			"system":     systemPrompt,
			"messages": []map[string]string{
				{"role": "user", "content": userPrompt},
			},
		}
		if c.cfg.Thinking != "enabled" {
			payload["temperature"] = 0.1
		}
		if c.cfg.Thinking == "enabled" || c.cfg.Thinking == "disabled" {
			payload["thinking"] = map[string]string{"type": c.cfg.Thinking}
		}
		return payload
	})
	if err != nil {
		return "", err
	}
	var resp struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StopReason string `json:"stop_reason"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", fmt.Errorf("decode anthropic response: %w", err)
	}
	var out strings.Builder
	for _, item := range resp.Content {
		if item.Type == "text" {
			out.WriteString(item.Text)
		}
	}
	if out.Len() == 0 {
		if resp.StopReason == "max_tokens" {
			return "", &TruncatedError{Provider: "anthropic"}
		}
		return "", errors.New("anthropic response contained no text")
	}
	if resp.StopReason == "max_tokens" {
		if _, ok := ExtractLLMJSONObject(out.String()); !ok {
			return "", &TruncatedError{Provider: "anthropic"}
		}
	}
	return out.String(), nil
}

func (c *Client) completeGemini(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	base := strings.TrimRight(c.cfg.BaseURL, "/")
	if base == "" {
		base = "https://generativelanguage.googleapis.com"
	}
	endpoint := fmt.Sprintf("%s/v1beta/models/%s:generateContent", base, c.cfg.Model)
	payload := map[string]any{
		"system_instruction": map[string]any{
			"parts": []map[string]string{{"text": systemPrompt}},
		},
		"contents": []map[string]any{
			{
				"role":  "user",
				"parts": []map[string]string{{"text": userPrompt}},
			},
		},
		"generationConfig": map[string]any{
			"temperature":      0.1,
			"responseMimeType": "application/json",
		},
	}
	body, err := c.postJSON(ctx, endpoint, map[string]string{
		"x-goog-api-key": c.apiKey,
	}, payload)
	if err != nil {
		return "", err
	}
	var resp struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", fmt.Errorf("decode gemini response: %w", err)
	}
	if len(resp.Candidates) == 0 || len(resp.Candidates[0].Content.Parts) == 0 {
		return "", errors.New("gemini response contained no text")
	}
	return resp.Candidates[0].Content.Parts[0].Text, nil
}

func (c *Client) completeOllama(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	base := strings.TrimRight(c.cfg.BaseURL, "/")
	if base == "" {
		base = "http://127.0.0.1:11434"
	}
	endpoint := base + "/api/chat"
	payload := map[string]any{
		"model":  c.cfg.Model,
		"stream": false,
		"format": "json",
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userPrompt},
		},
	}
	body, err := c.postJSON(ctx, endpoint, nil, payload)
	if err != nil {
		return "", err
	}
	var resp struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", fmt.Errorf("decode ollama response: %w", err)
	}
	return resp.Message.Content, nil
}

type requestAuthorizationKey struct{}

var ErrAuthorizationRevoked = errors.New("source authorization unavailable; sync job paused")

// WithRequestAuthorization checks the current grant just before every POST,
// including parameter downgrades and strict JSON retries.
func WithRequestAuthorization(ctx context.Context, allowed func() bool) context.Context {
	return context.WithValue(ctx, requestAuthorizationKey{}, allowed)
}

// IsProviderFailure requires a definite negative HTTP response. A transport
// error or an unreadable success response cannot prove the POST failed.
func IsProviderFailure(err error) bool {
	var resp *responseError
	return errors.As(err, &resp) && resp.status >= 400
}

type responseError struct {
	status  int
	message string
	policy  bool
}

func (e *responseError) Error() string {
	return fmt.Sprintf("llm HTTP %d: %s", e.status, e.message)
}

// IsContentRejection checks the provider's error code. Free-form messages can
// mention a filter even for configuration or authorization failures.
func IsContentRejection(err error) bool {
	var resp *responseError
	return errors.As(err, &resp) && resp.policy
}

func rejectedByPolicy(status int, body []byte) bool {
	if status != 400 && status != 403 && status != 422 {
		return false
	}
	var payload struct {
		Error struct {
			Code   string `json:"code"`
			Type   string `json:"type"`
			Reason string `json:"reason"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return false
	}
	for _, code := range []string{payload.Error.Code, payload.Error.Type, payload.Error.Reason} {
		switch strings.ToLower(code) {
		case "content_policy_violation", "content_filter":
			return true
		}
	}
	return false
}

// IsInputError only isolates failures attributable to the submitted content.
// Client restrictions and authentication errors can share the same HTTP status.
func IsInputError(err error) bool {
	if IsParseError(err) || IsContentRejection(err) || IsTruncated(err) {
		return true
	}
	var resp *responseError
	if !errors.As(err, &resp) {
		return false
	}
	switch resp.status {
	case 413, 422:
		return true
	case 400, 403:
		msg := strings.ToLower(resp.message)
		for _, code := range []string{"content_policy_violation", "content_filter", "context_length_exceeded", "prompt_too_long", "request_too_large"} {
			if strings.Contains(msg, code) {
				return true
			}
		}
		if contextLengthRE.MatchString(resp.message) && !quotaErrorRE.MatchString(resp.message) {
			return true
		}
	}
	return false
}

func (c *Client) postJSON(ctx context.Context, endpoint string, headers map[string]string, payload any) ([]byte, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := c.httpClient
	if allowed, ok := ctx.Value(requestAuthorizationKey{}).(func() bool); ok {
		if !allowed() {
			return nil, ErrAuthorizationRevoked
		}
		// A 307/308 would otherwise silently replay the POST outside our guard.
		guarded := *client
		guarded.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		client = &guarded
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		if resp.StatusCode >= 400 {
			return nil, &responseError{status: resp.StatusCode, message: "could not read provider error body"}
		}
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(body))
		if len(msg) > 400 {
			msg = msg[:400] + "…"
		}
		return nil, &responseError{status: resp.StatusCode, message: msg, policy: rejectedByPolicy(resp.StatusCode, body)}
	}
	return body, nil
}
