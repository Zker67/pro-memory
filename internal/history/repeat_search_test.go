package history

import (
	"strings"
	"testing"
)

func TestRepeatedPrefixStillFindsLaterEvidence(t *testing.T) {
	l := newLibrary(t, "codex", "claude")
	ctx := t.Context()
	prefix := strings.Repeat("缓存未命中，", 128) + strings.Repeat("早期记录。", 120)
	for _, source := range []string{"codex", "claude"} {
		l.add(source, "same native id", l.here, source, 100, prefix+"缓存发生超时。")
	}
	r := l.reader("project")
	for _, indexed := range []bool{false, true} {
		if indexed {
			if err := l.s.RefreshHistoryIndex(ctx); err != nil {
				t.Fatal(err)
			}
		}
		for _, query := range []string{"如何缓存超时？", "缓存 超时"} {
			in := SearchInput{Query: query, ListInput: ListInput{Limit: 1}}
			seen := map[string]bool{}
			for page := 0; page < 2; page++ {
				results, err := r.Search(ctx, in)
				if err != nil || len(results.Sessions) != 1 || results.Total != 2 || results.NextOffset != 1-page {
					t.Fatalf("indexed=%t query=%q page=%d results=%+v err=%v", indexed, query, page, results, err)
				}
				hit := results.Sessions[0]
				if seen[hit.Agent] || hit.CharOffset == 0 || !strings.Contains(hit.Snippet, "缓存发生超时") {
					t.Fatal(hit)
				}
				seen[hit.Agent] = true
				msg, err := r.Context(ctx, ContextInput{Session: hit.Ref, MessageID: hit.MessageID, CharOffset: hit.CharOffset, ReadBudget: ReadBudget{MessageChars: 100}})
				if err != nil || len(msg.Messages) != 1 || !strings.Contains(msg.Messages[0].Body, "缓存发生超时") {
					t.Fatalf("context=%v, err=%v", msg, err)
				}
				in.Offset = results.NextOffset
			}
		}
	}
}
