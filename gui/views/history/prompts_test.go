package history_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/uitest"
	"github.com/Zker67/pro-memory/pkg/app"
)

func TestHistoryPromptsWhenAnswerSpansEntirePage(t *testing.T) {
	f := sample(t)
	file, err := os.OpenFile(filepath.Join(f.Root, ".codex", "sessions", "studio.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(file)
	at := time.Now().UTC().Add(-10 * time.Minute)
	for i := range 16 {
		err = enc.Encode(map[string]any{
			"type": "event_msg", "timestamp": at.Add(time.Duration(i) * time.Second).Format(time.RFC3339),
			"payload": map[string]any{"type": "agent_message", "message": fmt.Sprintf("分段回答 %d", i)},
		})
		if err != nil {
			file.Close()
			t.Fatal(err)
		}
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Svc.RescanSource(t.Context(), "codex"); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	tt := mount(t, f, 1440, 860)
	check(t, tt, "41–56 / 56", "分段回答 15")
	click(t, tt, "只看我的提问")
	check(t, tt, "5–20 / 20", "提问 20", "需要针对时间戳补一个测试吗？")
	tt.Key(0, ui.KeyEscape)
	check(t, tt, "41–56 / 56", "分段回答 15")
}

func TestHistoryPromptPagesAndContext(t *testing.T) {
	f := sample(t)
	tt := mount(t, f, 1440, 860)
	check(t, tt, "25–40 / 40")
	click(t, tt, "只看我的提问")
	check(t, tt, "完整会话", "5–20 / 20")
	click(t, tt, "会话开头")
	check(t, tt, "1–16 / 20", "提问 1", "那旧文件里的空日期怎么处理？")
	if tt.HasText("可以把原始时间和显示时间分开") {
		t.Fatal("answer shown in prompts")
	}
	click(t, tt, "复制消息")
	if tt.Clipboard() != "如何在导出时保留原始时间？" {
		t.Fatalf("wrong prompt: %q", tt.Clipboard())
	}
	click(t, tt, "下文")
	check(t, tt, "17–20 / 20", "提问 17", "讨论记录 32")
	tt.Key(0, ui.KeyEscape)
	check(t, tt, "25–40 / 40", "只看我的提问", "增加跨时区的回归测试，覆盖缺失时间与重复时间。")
	click(t, tt, "只看我的提问")
	click(t, tt, "会话开头")
	check(t, tt, "1–16 / 20", "提问 1")
	click(t, tt, "查看上下文")
	check(t, tt, "1–16 / 40", "只看我的提问", "那旧文件里的空日期怎么处理？")
	click(t, tt, "只看我的提问")
	click(t, tt, "把命令行的输出改成更好读的格式")
	check(t, tt, "只看我的提问", "保留简短摘要，完整明细通过 --verbose 查看。")
}

func TestHistoryPromptSearch(t *testing.T) {
	f := sample(t)
	tt := mount(t, f, 1240, 740)
	check(t, tt, "25–40 / 40")
	if err := tt.Focus("搜索会话原文…"); err != nil {
		t.Fatal(err)
	}
	// The first match is an assistant turn. In prompt mode the other hit
	// is the sole valid anchor even though it was outside the initial page.
	tt.Type("export.go")
	check(t, tt, "1 / 2", "4–19 / 40")
	click(t, tt, "只看我的提问")
	check(t, tt, "1 / 1", "5–20 / 20", "归档字段与文件名在 export.go 中定义。")
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("归档")
	check(t, tt, "1 / 2", "只导出归档后的记录。")
	click(t, tt, "下一条命中")
	check(t, tt, "2 / 2", "归档字段与文件名在 export.go 中定义。")
	click(t, tt, "上一条命中")
	check(t, tt, "1 / 2", "只导出归档后的记录。")
	click(t, tt, "完整会话")
	check(t, tt, "1 / 2", "21–36 / 40", "只导出归档后的记录。")
}

func TestHistoryFilterPills(t *testing.T) {
	f := sample(t)
	tt := mount(t, f, 1320, 740)
	click(t, tt, "Codex")
	click(t, tt, "未归档")
	click(t, tt, "全部时间")
	click(t, tt, "近 24 小时")
	if err := tt.Focus("搜索会话原文…"); err != nil {
		t.Fatal(err)
	}
	tt.Type("归档")
	check(t, tt, "移除 搜索「归档」", "移除 近 24 小时", "移除 未归档", "移除 Codex", "1 个会话")
	click(t, tt, "移除 搜索「归档」")
	check(t, tt, "移除 近 24 小时", "移除 未归档", "移除 Codex", "1 个会话")
	click(t, tt, "移除 未归档")
	click(t, tt, "移除 近 24 小时")
	check(t, tt, "移除 Codex", "2 个会话")
	click(t, tt, "已归档")
	click(t, tt, "清除全部筛选")
	check(t, tt, "3 个会话")
	if tt.HasText("移除 Codex") || tt.HasText("移除 已归档") {
		t.Fatal("filters retained after clearing")
	}
}

func TestHistoryFilterPillBodyRemovesOnlyItsFilter(t *testing.T) {
	f := sample(t)
	tt := mount(t, f, 1120, 780)
	check(t, tt, "3 个会话")
	for _, scope := range []string{"Codex", "alpha"} {
		click(t, tt, "目录")
		click(t, tt, scope)
		check(t, tt, "移除 "+scope)
	}
	if err := tt.Focus("搜索会话原文…"); err != nil {
		t.Fatal(err)
	}
	tt.Type("归档")
	check(t, tt, "移除 搜索「归档」", "移除 alpha", "移除 Codex", "1 个会话")
	// Click the visible text itself, without targeting the close icon.
	click(t, tt, "搜索「归档」")
	check(t, tt, "移除 alpha", "移除 Codex", "2 个会话")
	click(t, tt, "移除 Codex")
	check(t, tt, "移除 alpha", "2 个会话")
	if tt.HasExactText("移除 Codex") || tt.HasExactText("移除 搜索「归档」") {
		t.Fatal("removed filter persisted while the directory drawer was closed")
	}
	click(t, tt, "移除 alpha")
	check(t, tt, "3 个会话")
}

func TestHistoryCopyActionsRecheckSource(t *testing.T) {
	f := sample(t)
	tt := mount(t, f, 1300, 800)
	check(t, tt, "25–40 / 40")
	openActions := func() {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !tt.HasExactText("复制来源路径") && time.Now().Before(deadline) {
			_ = tt.Click("会话操作")
			uitest.Settle(tt)
		}
	}
	openActions()
	check(t, tt, "复制来源路径", "复制续聊命令")
	click(t, tt, "复制续聊命令")
	check(t, tt, "续聊命令已复制，请在原项目目录运行")
	if tt.Clipboard() != "codex resume studio" {
		t.Fatalf("unexpected command: %q", tt.Clipboard())
	}
	openActions()
	path := filepath.Join(f.Root, ".codex", "sessions", "studio.jsonl")
	if err := os.Rename(path, path+".moved"); err != nil {
		t.Fatal(err)
	}
	click(t, tt, "复制来源路径")
	check(t, tt, "来源已变化，无法复制")
	if tt.Clipboard() != "codex resume studio" {
		t.Fatal("copied stale source")
	}
}

func TestHistoryExtraAccountOnly(t *testing.T) {
	f := sample(t)
	dir := filepath.Join(f.Root, ".claude", "projects")
	if _, err := f.Svc.SetConfigs([][2]string{
		{"collector.root.claude", ""},
		{"collector.extra_roots.claude", app.ExtraRootsValue([]string{dir})},
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.Svc.RescanSource(t.Context(), "claude"); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	tt := mount(t, f, 1300, 800)
	check(t, tt, "3 个会话")
	click(t, tt, "Claude Code")
	check(t, tt, "1 个会话", "移除 Claude Code", "保留简短摘要，完整明细通过 --verbose 查看。")
	if tt.HasText("claude@") {
		t.Fatal("internal grant key rendered instead of the client name")
	}
	if _, err := f.Svc.SetConfig("collector.extra_roots.claude", "[]"); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	check(t, tt, "2 个会话")
	if tt.HasText("--verbose") {
		t.Fatal("revoked profile remained visible")
	}
}
