package historymatch

import (
	"strings"
	"testing"
)

func TestShortTermEvidenceBoundaries(t *testing.T) {
	for _, tt := range []struct{ query, body, target, weaker string }{
		{"缓存", "清理缓存文件，重点是「缓存」选项。", "缓存", "清理缓存文件"},
		{"API", "FastAPI can also use this API.", "API", "FastAPI"},
		{"SDK", "SDK.json mentions a second SDK.", "SDK", "SDK.json"},
		{"SQLite", "SQLiteDriver 打开后，请检查 SQLite.", "SQLite", "SQLiteDriver"},
		{"TypeScript", "TypeScriptTools 和 TypeScript。", "TypeScript", "TypeScriptTools"},
	} {
		m := mustMatcher(t, tt.query, false)
		got, at := m.Match(tt.body)
		weak, _ := m.Match(tt.weaker)
		if at != strings.LastIndex(tt.body, tt.target) || got <= weak || weak <= 0 {
			t.Errorf("%q: position=%d, score=%d vs %d", tt.query, at, got, weak)
		}
		if _, first := mustMatcher(t, tt.query, true).Match(tt.body); first != strings.Index(tt.body, tt.target) {
			t.Errorf("exact %q: position=%d", tt.query, first)
		}
		if !m.TopicHit(got) || m.TopicHit(weak) != (tt.query == "缓存") {
			t.Errorf("incorrect independent term classification for %q", tt.query)
		}
	}
}

func TestRepeatedPrefixDoesNotExhaustWindowBudget(t *testing.T) {
	for _, q := range []string{"如何缓存超时？", "缓存 超时"} {
		m := mustMatcher(t, q, false)
		prefix := strings.Repeat("缓存未命中，", 128) + strings.Repeat("早期记录。", 120)
		if score, at := m.Match(prefix + "缓存发生超时。"); score == 0 || at != len(prefix) {
			t.Errorf("%q score=%d at=%d, want %d", q, score, at, len(prefix))
		}
	}
}
