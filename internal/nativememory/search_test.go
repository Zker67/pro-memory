package nativememory

import (
	"os"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Zker67/pro-memory/internal/redact"
)

func BenchmarkNativeSearchDocument(b *testing.B) {
	body := strings.Repeat("Trace preferences and project decisions.\r\n使用中文解释，关键数据按需返回。\n", 12000) +
		"\nReference: https://example.test/PRIVATE\nfinal keyword"
	for _, term := range []string{"not-present-123", "keyword", "project"} {
		b.Run(term, func(b *testing.B) {
			b.SetBytes(int64(len(body)))
			b.ReportAllocs()
			for b.Loop() {
				_, _, _ = matchText(body, term)
			}
		})
	}
}

// Independent reference from the original whole-document redactor. Search
// snippets must always be the same slice as a segmented native read.
func wholeBody(raw string) string {
	s := strings.Map(func(r rune) rune {
		if (unicode.IsControl(r) && r != '\t' && r != '\n') || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, raw)
	s = redact.Sanitize(s)
	if i := strings.Index(s, redact.InjectOpenTag); i >= 0 {
		s = s[:i]
	}
	s = privateKey.ReplaceAllString(s, "[REDACTED]")
	s = extraSecret.ReplaceAllString(s, "[REDACTED]")
	return strings.TrimSpace(privatePath.ReplaceAllString(s, "[私有位置]"))
}

func TestSearchMatchesWholeDocumentRedaction(t *testing.T) {
	padding := strings.Repeat("👋K中文。\r\n", 5400)
	tests := []struct {
		name, raw string
		terms     []string
	}{
		{"offsets", strings.Repeat("Kİ中", 55) + "测\u200c试项目123", []string{"测试", "项目123", "123", "中测", "ki中", "中ki", "中k", "词"}},
		{"masked", "foo\u200bbar\nprivate=https://example.test/INVISIBLE\npassword=HIDDEN-12345\nout", []string{"foobar", "hidden", "invisible", "acted", "私有位置", "=[reda", "位置]\n", "out", "[redacted]"}},
		{"deleted", "yes<pro-memory-context>HIDDEN</pro-memory-context>no\nA\x01B\u202eC\n..\u200c.\n<pro-memory-context>PRIVATE", []string{"yesno", "abc", "...", "hidden", "private"}},
		{"long", "abc: \n" + strings.Repeat("K乙", 60) + "Token=KEYVALUE01\nleftmarker\n" + padding + "endmarker", []string{"leftmarker", "token", "keyvalue01", "endmarker", "乙k乙", "d]\nleft", "not-present"}},
		{"multiline bearer", "Bearer\n" + strings.Repeat("\n", 8400) + "HIDDEN-TOKEN\nuser reminder.\n" + padding, []string{"hidden", "token", "user", "redacted", "bearer"}},
		{"private key", "-----BEGIN PRIVATE KEY-----\nprivate-start.\n" + padding + "private-end\n-----END PRIVATE KEY-----\nand visible", []string{"private-start", "private-end", "and visible", "redacted"}},
		{"nested", "first<pro-memory-context>\r\n" + padding + "</pro-memory-context>next\npublic", []string{"firstnext", "中文", "public"}},
		{"masked output", "Bearer\nABC-0123456789\n " + strings.Repeat("https://example.test/PRIVATE.\n", 3100) + "tail", []string{"abc", "private", "tail", "redacted", "位置", "[私有位置]"}},
		{"path boundary", "left\n/home/user/private/location\nC:\\private\\place\nand left", []string{"left", "private", "位置]", "left[私有"}},
		{"short mask", "note ghp_abcdefghijklmnopqrstuvwxyz\na xoxb-abcdefghijk\nssh AKIA1234567890123456", []string{"ghp_", "xoxb", "akia", "redacted"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body := wholeBody(tc.raw)
			if v := safeText(tc.raw); v != body {
				t.Fatal("native read redaction changed")
			}
			lower := strings.ToLower(body)
			for _, term := range tc.terms {
				hit := strings.Index(lower, term)
				snip, offset, ok := matchText(tc.raw, term)
				if ok != (hit >= 0) {
					t.Fatalf("wrong match for %q", term)
				}
				if !ok {
					if snip != "" || offset != 0 {
						t.Fatal("text leaked on miss")
					}
					continue
				}
				want := max(0, utf8.RuneCountInString(lower[:hit])-40)
				chars := []rune(body)
				if offset != want || snip != string(chars[want:min(len(chars), want+180)]) {
					t.Fatalf("not a slice of the sanitized document for %q", term)
				}
			}
		})
	}
}

func TestMatchWindowKeepsRecentHitsAndRejectsStaleContent(t *testing.T) {
	var cache matchWindow
	var key [32]byte
	for n := 0; n < matchCacheLimit+1; n++ {
		key[0], key[1] = byte(n), byte(n>>8)
		cache.remember(key, matchResult{offset: n})
		cache.remember(key, matchResult{offset: n})
	}
	if _, ok := cache.lookup([32]byte{}); ok || len(cache.hits) != matchCacheLimit || len(cache.order) != matchCacheLimit {
		t.Fatal("entry limit or duplicate suppression broken")
	}
	if v, ok := cache.lookup([32]byte{1}); !ok || v.offset != 1 {
		t.Fatal("eviction dropped other active queries")
	}
	expired := cache.hits[[32]byte{1}]
	expired.expires = expired.expires.Add(-10 * time.Minute)
	cache.hits[[32]byte{1}] = expired
	if _, ok := cache.lookup([32]byte{1}); ok {
		t.Fatal("expired entry reused")
	}
	cache.remember([32]byte{1}, matchResult{offset: 15})
	if v, ok := cache.lookup([32]byte{1}); !ok || v.offset != 15 || len(cache.order) != matchCacheLimit {
		t.Fatal("refresh failed")
	}
	item := Item{Ref: "sample-window"}
	pad := strings.Repeat("a", 330)
	if _, _, ok := cachedMatch(item, pad+"原文", "原文"); !ok {
		t.Fatal("original missing")
	}
	if _, _, ok := cachedMatch(item, pad+"更改", "原文"); ok {
		t.Fatal("old hit after same-size edit")
	}
}

func TestFileReplacedByDirectoryCannotExpandGrant(t *testing.T) {
	for _, tc := range []struct{ agent, rel string }{
		{"hermes", "memo.md"},
		{"cursor", ".cursor/rules/style.mdc"},
		{"cursor", ".cursorrules"},
		{"codex", "rules/allow.rules"},
	} {
		t.Run(tc.rel, func(t *testing.T) {
			root := t.TempDir()
			path := writeFixture(t, root, tc.rel, "note")
			g := Grant{ID: "file", Agent: tc.agent, Path: path, ProjectKey: "demo"}
			if _, err := Validate(g); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			writeFixture(t, path, "new.md", "not authorized")
			if _, err := List(t.Context(), g, Query{}); err == nil {
				t.Fatal("file authorization became a directory authorization")
			}
		})
	}
}
