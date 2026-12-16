package redact

import (
	"strings"
	"testing"
)

func TestStripSecretsForQuery(t *testing.T) {
	plain := "  帮我看看 caddy 反代 8443 端口为什么 502  "
	if got, red := StripSecretsForQuery(plain, 0); red || got != strings.TrimSpace(plain) {
		t.Fatalf("plain text must pass through unchanged, got %q redacted=%v", got, red)
	}

	cases := []struct {
		name    string
		in      string
		leak    []string
		keep    []string
		wantRed bool
	}{
		{"openai key", "用 sk-abcdefghijklmnopqrstuvwx 调 deepseek 报 401", []string{"sk-abcdefghijklmnop"}, []string{"deepseek", "401"}, true},
		{"anthropic key", "key sk-ant-api03-AbCdEfGhIjKlMnOpQrSt fails", []string{"sk-ant-api03"}, []string{"fails"}, true},
		{"slack token", "post with xoxb-123456789012-abcdefABCDEF to channel", []string{"xoxb-"}, []string{"channel"}, true},
		{"key value keeps label", "export API_KEY=supersecretvalue123 then run", []string{"supersecretvalue123"}, []string{"API_KEY=", "run"}, true},
		{"bearer", "curl -H 'Authorization: Bearer abc.def.ghi123' https://x", []string{"abc.def.ghi123"}, []string{"curl"}, true},
		{"closed pem", "key:\n-----BEGIN RSA PRIVATE KEY-----\nMIIEow\n-----END RSA PRIVATE KEY-----\nwhy invalid", []string{"MIIEow", "PRIVATE KEY"}, []string{"why invalid"}, true},
		{"unclosed pem until blank line", "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAA\nAAAABG5vbmU\n\n这个私钥为什么登录失败", []string{"b3BlbnNzaC1rZXk", "AAAABG5vbmU", "PRIVATE KEY"}, []string{"登录失败"}, true},
		{"overlapping spans merge", "Bearer sk-abcdefghijklmnopqrstuvwx ok", []string{"sk-abcdef"}, []string{"ok"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, red := StripSecretsForQuery(tc.in, 0)
			if red != tc.wantRed {
				t.Fatalf("redacted=%v want %v (got %q)", red, tc.wantRed, got)
			}
			if strings.Contains(got, "[REDACTED]") {
				t.Fatalf("outbound query must not contain placeholders: %q", got)
			}
			for _, l := range tc.leak {
				if strings.Contains(got, l) {
					t.Fatalf("leaked %q in %q", l, got)
				}
			}
			for _, k := range tc.keep {
				if !strings.Contains(got, k) {
					t.Fatalf("lost %q in %q", k, got)
				}
			}
			if strings.Contains(got, "  ") {
				t.Fatalf("expected collapsed whitespace, got %q", got)
			}
		})
	}

	if got, red := StripSecretsForQuery("ghp_abcdefghijklmnopqrstuvwxyz0123", 0); !red || got != "" {
		t.Fatalf("pure secret must collapse to empty, got %q red=%v", got, red)
	}
	if got, _ := StripSecretsForQuery("一二三四五六", 3); got != "一二三" {
		t.Fatalf("expected rune truncation, got %q", got)
	}
	// Sanitize output is unchanged (still uses visible placeholders for stored memory).
	if s := Sanitize("token=abcdefgh12345"); s != "token=[REDACTED]" {
		t.Fatalf("Sanitize behavior changed: %q", s)
	}
}
