package memories

import (
	"path/filepath"
	"testing"
)

func TestNativeUnverifiedSessionRequiresExplicitSearch(t *testing.T) {
	f, _, tt := sharedFixture(t)
	const query = "日期格式"
	const body = "在会话中确认日期格式"
	sampleConversation(t, f, body)
	// A quoted ID in an ordinary memory is not a thread relationship.
	nativeSample(t, filepath.Join(f.Root, ".codex", "memories", "MEMORY.md"), "thread_id: research\n\n"+query)
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "MEMORY.md")
	nativeType(t, tt, "搜索原生记忆", query)
	clickOK(t, tt, "搜索原生记忆并查询")
	awaitShared(t, tt, query)
	clickOK(t, tt, "MEMORY.md")
	awaitShared(t, tt, "复制本段")
	if tt.HasText(body) || tt.HasText("查看原会话") {
		t.Fatal("a quoted ID was mistaken for an authorized original conversation")
	}
	clickOK(t, tt, "在会话中搜索当前关键词")
	awaitShared(t, tt, body)
	if tt.HasText("返回原生记忆") || f.Model.MemoryView.Peek() != "unified" {
		t.Fatal("explicit search opened a purported original")
	}
	checkReads(t, tt)
}
