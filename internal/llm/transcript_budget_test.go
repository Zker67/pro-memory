package llm

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Zker67/pro-memory/internal/collector"
)

func TestLongTranscriptKeepsUserCorrections(t *testing.T) {
	const correction = "更正刚才的决定，取消旧设置，保留现有配置。"
	messages := []collector.Message{{AgentID: "codex", Role: "user", SessionKey: "a", Text: "原来决定修改旧配置。"}}
	for i := 0; i < 25; i++ {
		messages = append(messages, collector.Message{AgentID: "codex", Role: "assistant", SessionKey: "a", Text: fmt.Sprintf("第%d轮", i) + strings.Repeat("内容", 710) + "末尾"})
	}
	messages = append(messages, collector.Message{AgentID: "codex", Role: "user", SessionKey: "a", Text: "先看这段长日志" + strings.Repeat("资料", 4000)}, collector.Message{AgentID: "codex", Role: "user", SessionKey: "a", Text: correction})
	turns := collector.FinalizeMessages(messages)
	var full strings.Builder
	for _, m := range turns {
		fmt.Fprintf(&full, "[%s/%s] %s\n", m.AgentID, m.Role, m.Text)
	}
	if !strings.HasSuffix(turns[len(turns)-1].Text, correction) {
		t.Fatal("lost the final correction while merging")
	}
	got := promptTranscript(full.String(), turns)
	if !utf8.ValidString(got) || utf8.RuneCountInString(got) > transcriptBudget || !strings.HasSuffix(got, correction+"\n") || !strings.HasPrefix(got, "[codex/user] 原来") || strings.Count(got, "[codex/assistant]") != 25 {
		t.Fatalf("budget or continuity failure (%d)", utf8.RuneCountInString(got))
	}
	if promptTranscript("small", turns) != "small" || promptTranscript(full.String(), nil) != full.String() {
		t.Fatal("changed ordinary or non-transcript input")
	}
}
