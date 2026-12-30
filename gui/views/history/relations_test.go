package history_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/gui/uitest"
	"github.com/egoist/mygo/ui"
)

func TestHistoryRelationNavigation(t *testing.T) {
	f := sample(t)
	add := func(id, body string, payload map[string]any) {
		t.Helper()
		payload["id"] = id
		payload["cwd"] = f.Alpha.Root
		file, err := os.Create(filepath.Join(f.Root, ".codex", "sessions", id+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		enc := json.NewEncoder(file)
		ts := time.Now().UTC().Add(-4 * time.Hour)
		if err := enc.Encode(map[string]any{"type": "session_meta", "timestamp": ts.Format(time.RFC3339), "payload": payload}); err != nil {
			t.Fatal(err)
		}
		if err := enc.Encode(map[string]any{"type": "event_msg", "timestamp": ts.Add(time.Minute).Format(time.RFC3339), "payload": map[string]any{"type": "user_message", "message": body}}); err != nil {
			t.Fatal(err)
		}
	}
	add("assistant-child", "核对错误码", map[string]any{"source": map[string]any{"subagent": map[string]any{"thread_spawn": map[string]any{"parent_thread_id": "studio"}}}})
	add("fork-child", "对照另一个实现", map[string]any{"forked_from_id": "studio"})
	if err := f.Svc.RescanSource(t.Context(), "codex"); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	tt := mount(t, f, 1320, 820)
	check(t, tt, "子任务 1", "分支 1", "25–40 / 40")
	click(t, tt, "只看我的提问")
	click(t, tt, "会话开头")
	check(t, tt, "1–16 / 20")
	click(t, tt, "子任务 1")
	check(t, tt, "返回上一会话", "子任务指令", "1 条消息")
	click(t, tt, "返回上一会话")
	check(t, tt, "1–16 / 20", "完整会话", "分支 1")
	click(t, tt, "完整会话")
	click(t, tt, "分支 1")
	check(t, tt, "返回上一会话", "1–1 / 1", "对照另一个实现")
	click(t, tt, "返回上一会话")
	check(t, tt, "25–40 / 40", "分支 1")
	if err := tt.Focus("搜索会话原文…"); err != nil {
		t.Fatal(err)
	}
	tt.Type("讨论记录 12")
	check(t, tt, "1 个会话", "分支 1", "1 / 1")
	click(t, tt, "子任务 1")
	check(t, tt, "返回上一会话", "子任务指令")
	f.Model.Reload()
	uitest.Settle(tt)
	check(t, tt, "返回上一会话", "子任务指令")
	click(t, tt, "返回上一会话")
	check(t, tt, "13–28 / 40", "1 / 1")
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("归档")
	check(t, tt, "1 / 2")
	click(t, tt, "下一条命中")
	check(t, tt, "2 / 2", "25–40 / 40")
	click(t, tt, "分支 1")
	check(t, tt, "返回上一会话")
	click(t, tt, "返回上一会话")
	check(t, tt, "2 / 2", "25–40 / 40", "归档字段与文件名在 export.go 中定义。")
}

func TestHistoryRelationInsidePagedConversation(t *testing.T) {
	f := sample(t)
	path := filepath.Join(f.Root, ".claude", "projects", "studio.jsonl")
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(file)
	now := time.Now().UTC().Add(-time.Minute)
	for i := range 34 {
		row := map[string]any{"type": "user", "sessionId": "studio", "timestamp": now.Add(time.Duration(i) * time.Second).Format(time.RFC3339), "cwd": f.Beta.Root, "message": map[string]any{"role": "user", "content": "后续提问"}}
		if i == 0 {
			row["type"], row["isSidechain"], row["agentId"] = "assistant", true, "inline-1"
			row["message"] = map[string]any{"role": "assistant", "content": "子任务的起点"}
		}
		if err := enc.Encode(row); err != nil {
			t.Fatal(err)
		}
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Svc.RescanSource(t.Context(), "claude"); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	tt := mount(t, f, 1320, 790)
	check(t, tt, "子任务 1", "21–36 / 36")
	click(t, tt, "只看我的提问")
	check(t, tt, "19–34 / 34")
	click(t, tt, "子任务 1")
	check(t, tt, "正在查看分支起点", "子任务的起点", "3–18 / 36")
	click(t, tt, "返回原处")
	check(t, tt, "完整会话", "19–34 / 34")
}
