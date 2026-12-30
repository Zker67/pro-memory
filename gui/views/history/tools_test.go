package history_test

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/gui/uitest"
	"github.com/egoist/mygo/ui"
)

func TestHistoryToolsRequireClick(t *testing.T) {
	f := sample(t)
	path := filepath.Join(f.Root, ".codex", "sessions", "studio.jsonl")
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteString(`{"type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"x","arguments":"PRIVATE"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"x","output":"Exit code: 1\nOutput:\nPRIVATE"}}
{"type":"response_item","payload":{"type":"function_call","call_id":"r","name":"Read"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"r","status":"success"}}
{"type":"response_item","payload":{"type":"function_call","call_id":"p","name":"update_plan"}}
{"type":"response_item","payload":{"type":"function_call","call_id":"m","name":"mcp__PRIVATE__read"}}
`)
	if closeErr := file.Close(); err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
	if err := f.Svc.RescanSource(t.Context(), "codex"); err != nil {
		t.Fatal(err)
	}
	tt := mount(t, f, 1240, 760)
	check(t, tt, "25–40 / 40")
	// The source menu stays disabled until the delayed origin check completes.
	deadline := time.Now().Add(5 * time.Second)
	for !tt.HasExactText("查看工具摘要") && time.Now().Before(deadline) {
		_ = tt.Click("会话操作")
		uitest.Settle(tt)
	}
	check(t, tt, "查看工具摘要")
	if tt.HasExactText("共 4 次调用") {
		t.Fatal("dialog opened prematurely")
	}
	click(t, tt, "查看工具摘要")
	check(t, tt, "工具执行摘要", "共 4 次调用", "执行命令", "失败 1", "读取文件", "成功 1", "任务计划", "MCP 工具", "未知 1")
	if out := os.Getenv("PRO_MEMORY_HISTORY_PREVIEW"); out != "" {
		image, err := os.Create(filepath.Join(out, "history-tools.png"))
		if err != nil {
			t.Fatal(err)
		}
		defer image.Close()
		if err := png.Encode(image, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	if tt.HasText("PRIVATE") {
		t.Fatal("exposed raw call data")
	}
	tt.Key(0, ui.KeyEscape)
	uitest.Settle(tt)
	if tt.HasExactText("共 4 次调用") {
		t.Fatal("dialog stayed open")
	}
	if err := os.Rename(path, path+".moved"); err != nil {
		t.Fatal(err)
	}
	click(t, tt, "会话操作")
	click(t, tt, "查看工具摘要")
	check(t, tt, "无法核实原始会话。请检查来源授权，补扫后再试。")
	if tt.HasExactText("共 4 次调用") {
		t.Fatal("stale summary after source disappeared")
	}
}
