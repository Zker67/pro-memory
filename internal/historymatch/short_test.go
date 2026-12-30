package historymatch

import "testing"

func TestShortTerm(t *testing.T) {
	for _, q := range []string{"缓存", "数据库", "MCP", "json", "v2"} {
		if !mustMatcher(t, q, false).ShortTerm() || mustMatcher(t, q, true).ShortTerm() {
			t.Fatal(q)
		}
	}
	for _, q := range []string{"字", "之前怎么查缓存", "数据库表", "C++", "a b", "a.b", "name.go", "？"} {
		if mustMatcher(t, q, false).ShortTerm() {
			t.Fatal(q)
		}
	}
}

func TestShortIdentifierPrefersStandaloneOccurrence(t *testing.T) {
	const body = "FastAPI 支持 api 吗？"
	short := mustMatcher(t, "API", false)
	got, at := short.Match(body)
	weak, _ := short.Match("FastAPI 支持接口吗？")
	if at != len("FastAPI 支持 ") || got <= weak {
		t.Fatal(at, got, weak)
	}
	if _, first := mustMatcher(t, "API", true).Match(body); first != 4 {
		t.Fatal(first)
	}
}
