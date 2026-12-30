package collector

import (
	"slices"
	"testing"

	"github.com/Zker67/pro-memory/internal/project"
)

func TestCollapseConsecutiveAssistantPreservesTurnsAcrossInterleavedSessions(t *testing.T) {
	in := []Message{
		{SessionKey: "s1", Role: "user", Text: "Question 1 in s1"},
		{SessionKey: "s1", Role: "assistant", Text: "Let me read file A..."},
		{SessionKey: "s1", Role: "assistant", Text: "Now checking file B..."},
		{SessionKey: "s2", Role: "user", Text: "Question 1 in s2"},
		{SessionKey: "s1", Role: "assistant", Text: "Final conclusion for s1 turn 1"},
		{SessionKey: "s2", Role: "assistant", Text: "Final conclusion for s2 turn 1"},
		{SessionKey: "s1", Role: "user", Text: "Follow-up in s1"},
		{SessionKey: "s1", Role: "assistant", Text: "Final conclusion for s1 turn 2"},
	}

	got := CollapseConsecutiveAssistant(in)
	if len(got) != 6 {
		t.Fatalf("expected 6 messages after collapsing consecutive assistants, got %d: %+v", len(got), got)
	}
	wantTexts := []string{
		"Question 1 in s1",
		"Question 1 in s2",
		"Final conclusion for s1 turn 1",
		"Final conclusion for s2 turn 1",
		"Follow-up in s1",
		"Final conclusion for s1 turn 2",
	}
	for i, w := range wantTexts {
		if got[i].Text != w {
			t.Fatalf("idx %d: want %q, got %q", i, w, got[i].Text)
		}
	}
}

func TestNativeNormalizationKeepsIndependentTurns(t *testing.T) {
	const text = "重复一次，请保留软删除"
	first := Message{Source: "native", AgentID: "codex", OriginRoot: "first-root", SessionKey: "same", Project: project.Identity{Key: "demo"}, Role: "user", Text: text, CursorID: 1}
	for _, field := range []string{"client", "directory", "session", "project"} {
		t.Run(field, func(t *testing.T) {
			second := first
			second.CursorID = 2
			switch field {
			case "client":
				second.AgentID = "claude"
			case "directory":
				second.OriginRoot = "other-root"
			case "session":
				second.SessionKey = "other"
			case "project":
				second.Project.Key = "other"
			}
			replyA, replyB := first, second
			replyA.Role, replyA.Text, replyA.CursorID, replyA.ModifiedFiles = "assistant", "已核对第一个项目的约束", 3, []string{"a.go"}
			replyB.Role, replyB.Text, replyB.CursorID, replyB.ModifiedFiles = "assistant", "已核对第二个项目的约束", 4, []string{"b.go"}
			final := replyA
			final.CursorID, final.Text, final.ModifiedFiles = 5, "已实现软删除并完成测试", []string{"a.go", "c.go"}
			next := first
			next.CursorID = 6
			got := NormalizeMessages([]Message{first, second, replyA, replyB, final, next}, true)
			if len(got) != 5 || got[0].Text != text || got[1].Text != text || got[4].Text != text || got[4].CursorID != 6 {
				t.Fatalf("lost an independent user turn: %+v", got)
			}
			if got[2].Text != replyB.Text || !slices.Equal(got[2].ModifiedFiles, replyB.ModifiedFiles) ||
				got[3].Text != final.Text || !slices.Equal(got[3].ModifiedFiles, final.ModifiedFiles) {
				t.Fatalf("assistant response or write hints crossed sessions: %+v", got)
			}
		})
	}
}

func TestNativeToolCallsDoNotBreakAdjacentUserMerging(t *testing.T) {
	rows := []Message{
		{Role: "user", Text: "帮我重构一下订单清理脚本"},
		{Role: "assistant", Text: " Bash ls -la /tmp/demo"},
		{Role: "assistant", Text: " Read /tmp/demo/cleanup.sql"},
		{Role: "user", Text: "别删表"},
		{Role: "assistant", Text: ` exec text(await tools.exec_command({cmd:"go test ./..."}))`},
		{Role: "user", Text: "改用软删除"},
		{Role: "assistant", Text: "已全部改成软删除方案并通过测试。"},
	}
	var prepared []Message
	for i, row := range rows {
		if text, ok := PrepareForConsolidation(row.Role, row.Text); ok {
			row.Text, row.CursorID, row.SessionKey = text, int64(i+1), "demo"
			prepared = append(prepared, row)
		}
	}
	got := NormalizeMessages(prepared, true)
	if len(got) != 2 || got[0].Role != "user" || got[0].Text != "帮我重构一下订单清理脚本\n别删表\n改用软删除" || got[0].CursorID != 6 ||
		got[1].Role != "assistant" || got[1].Text != rows[6].Text || got[1].CursorID != 7 {
		t.Fatalf("unexpected normalized turns: %+v", got)
	}
}

func TestNativeBurstRetainsRepeatedMessages(t *testing.T) {
	first := Message{Source: "native", AgentID: "codex", SessionKey: "s1", CursorID: 1, Role: "user", Text: "不要删表"}
	second := first
	second.CursorID = 2
	got := NormalizeMessages([]Message{first, second}, true)
	if len(got) != 1 || got[0].Text != "不要删表\n不要删表" || got[0].CursorID != 2 {
		t.Fatalf("distinct message IDs were treated as duplicate text: %+v", got)
	}
}
