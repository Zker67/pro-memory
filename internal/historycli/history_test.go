package historycli

import (
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/history"
)

func TestHistoryCLIPrintEvidenceHints(t *testing.T) {
	var output strings.Builder
	printHistoryResults(&output, history.Results{Scope: "project", Total: 1, Hint: "补充关键词", Sessions: []history.Hit{{
		MessageID: 41, MatchRole: "user", Collapsed: 3, RelatedID: 42, Relaxed: true,
	}}})
	out := output.String()
	for _, want := range []string{"补充关键词", "message_id=41", " · user", "related_message_id=42", "放宽匹配", "已折叠 3", "--include-duplicates"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q from %q", want, out)
		}
	}
}

func TestHistoryCLIInspectionText(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value history.Inspection
		want  []string
	}{
		{"info", history.Inspection{Info: &history.Info{
			Session: history.Session{Ref: "h1_here", Agent: "codex", Title: "标题\n\x1b[31m", Count: 8},
			Origin:  "CLI", Model: "model", GitBranch: "main", Tokens: 123, Starred: true, Pinned: true, ToolsSupported: true,
		}}, []string{"session=h1_here", "已收藏", "已置顶", "支持工具统计", "模型 model", "来源 CLI", "分支 main", "123 tokens"}},
		{"relations", history.Inspection{Relations: &history.RelationPage{Total: 2, NextOffset: 1, Items: []history.Relation{
			{Kind: "subagent", Parent: true, Session: "h1_parent", MessageID: 38},
		}}}, []string{"subagent", "上级会话", "session=h1_parent", "message_id=38", "--offset 1"}},
		{"tools", history.Inspection{Tools: &history.Tools{Calls: 5, Unknown: 2, Partial: true, Groups: []history.ToolGroup{
			{Label: "执行命令", Calls: 5, Succeeded: 2, Failed: 1, Unknown: 2},
		}}}, []string{"统计不完整", "执行命令 5 次", "成功 2", "失败 1", "未知 2"}},
		{"source", history.Inspection{Source: &history.Source{Status: "可用", ModifiedAt: 1, RetentionWarning: "保留 5 天\u202e"}}, []string{"可用", "最近修改", "保留 5 天"}},
		{"resume", history.Inspection{Resume: &history.Resume{Status: "可用", Command: "codex resume demo", Link: "codex://threads/demo"}}, []string{"续聊提示", "codex resume demo", "codex://threads/demo"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			printHistoryInspection(&out, tc.value)
			for _, want := range tc.want {
				if !strings.Contains(out.String(), want) || strings.ContainsAny(out.String(), "\u202e\x1b") {
					t.Fatalf("want %q and no controls in %q", want, out.String())
				}
			}
		})
	}
}

func TestHistoryCLIPromptsContinue(t *testing.T) {
	var out strings.Builder
	printHistoryPage(&out, history.Page{Session: history.Session{Ref: "h1_here"}, Scope: "realm", PromptsOnly: true, NextOffset: 3, Messages: []history.Message{{MessageID: 2, NextChar: 100}}})
	if !strings.Contains(out.String(), "show h1_here --offset 3 --scope realm --prompts-only") || strings.Count(out.String(), "--prompts-only") != 1 {
		t.Fatalf("wrong next page commands: %q", out.String())
	}
}
