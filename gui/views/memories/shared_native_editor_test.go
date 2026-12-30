package memories

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Automatic local editing and persistent CLI/MCP access are independent.
func TestNativeEditorAutomaticSource(t *testing.T) {
	f, api, tt := sharedFixture(t)
	tt.Resize(920, 600)
	path := filepath.Join(f.Root, "user", ".hermes", "memories", "USER.md")
	const initial = "保留项目约定。\r\n"
	nativeSample(t, path, initial)
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "选择一条查看详情")
	clickOK(t, tt, "USER.md")
	awaitShared(t, tt, "追加内容")
	want(t, tt, "纠正原文", "恢复备份")
	if tt.HasText("允许 CLI / MCP 写回") || tt.HasText("关闭 CLI / MCP 写回") {
		t.Fatal("persistent access controls on reader")
	}
	remoteOff := func() {
		t.Helper()
		cfg, err := api.Settings(t.Context())
		if err != nil || len(cfg.Grants) != 1 || cfg.Grants[0].Writable || !strings.HasPrefix(cfg.Grants[0].ID, "na1_") {
			t.Fatalf("unexpected automatic grant %+v %v", cfg.Grants, err)
		}
	}
	assertBody := func(want string) {
		t.Helper()
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("original = %q, want %q (%v)", got, want, err)
		}
	}
	remoteOff()
	clickOK(t, tt, "追加内容")
	want(t, tt, path, "Hermes", "预览修改")
	nativeType(t, tt, "写回内容", "取消的旧草稿")
	clickOK(t, tt, "取消")
	clickOK(t, tt, "纠正原文")
	if tt.HasText("取消的旧草稿") {
		t.Fatal("stale draft in correction")
	}
	nativeType(t, tt, "唯一原文", "项目约定")
	nativeType(t, tt, "写回内容", "文档约定")
	clickOK(t, tt, "预览修改")
	awaitShared(t, tt, "修改后")
	assertBody(initial)
	clickOK(t, tt, "返回修改")
	clickOK(t, tt, "取消")
	clickOK(t, tt, "追加内容")
	nativeType(t, tt, "写回内容", "新增的独立记录")
	clickOK(t, tt, "预览修改")
	awaitShared(t, tt, "修改后")
	assertBody(initial)
	clickOK(t, tt, "确认写回")
	awaitShared(t, tt, "已写回客户端")
	assertBody(initial + "§\r\n新增的独立记录\r\n")
	remoteOff()
	awaitShared(t, tt, "恢复备份")
	clickOK(t, tt, "恢复备份")
	awaitShared(t, tt, "备份 1 ·")
	clickOK(t, tt, "取消")
	checkReads(t, tt)
}

func TestNativeEditorRestrictedPreview(t *testing.T) {
	f, _, tt := sharedFixture(t)
	path := filepath.Join(f.Root, "user", ".hermes", "memories", "MEMORY.md")
	nativeSample(t, path, "预览模式只读")
	f.Model.AllowNativeEditFn = func(string) bool { return false }
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "选择一条查看详情")
	clickOK(t, tt, "MEMORY.md")
	awaitShared(t, tt, "预览模式只读")
	for _, label := range []string{"纠正原文", "追加内容", "恢复备份", "允许 CLI / MCP 写回"} {
		if tt.HasText(label) {
			t.Fatalf("offered %q in read-only preview", label)
		}
	}
	checkReads(t, tt)
}
