package memories

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/pkg/app"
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
	awaitShared(t, tt, "编辑原件")
	clickOK(t, tt, "编辑原件")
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
	clickOK(t, tt, "放弃草稿")
	clickOK(t, tt, "编辑原件")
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
	clickOK(t, tt, "放弃草稿")
	clickOK(t, tt, "编辑原件")
	clickOK(t, tt, "追加内容")
	nativeType(t, tt, "写回内容", "新增的独立记录")
	clickOK(t, tt, "预览修改")
	awaitShared(t, tt, "修改后")
	assertBody(initial)
	clickOK(t, tt, "确认写回")
	awaitShared(t, tt, "已写回客户端")
	assertBody(initial + "§\r\n新增的独立记录\r\n")
	remoteOff()
	awaitShared(t, tt, "编辑原件")
	clickOK(t, tt, "编辑原件")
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
	for _, label := range []string{"编辑原件", "纠正原文", "追加内容", "恢复备份", "允许 CLI / MCP 写回"} {
		if tt.HasText(label) {
			t.Fatalf("offered %q in read-only preview", label)
		}
	}
	checkReads(t, tt)
}

func TestNativeEditorKeepsDraftAndRequiresFreshConfirmation(t *testing.T) {
	f, _, tt := sharedFixture(t)
	path := filepath.Join(f.Root, "user", ".hermes", "memories", "MEMORY.md")
	nativeSample(t, path, "旧说明\n")
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "MEMORY.md")
	clickOK(t, tt, "MEMORY.md")
	awaitShared(t, tt, "编辑原件")
	clickOK(t, tt, "编辑原件")
	clickOK(t, tt, "追加内容")
	const draft = "明确保留的草稿"
	nativeType(t, tt, "写回内容", draft)
	tt.Key(0, ui.KeyEscape)
	awaitShared(t, tt, "放弃草稿")
	clickOK(t, tt, "继续编辑")
	clickOK(t, tt, "预览修改")
	awaitShared(t, tt, "修改后")
	want(t, tt, draft)
	const external = "其他客户端的新内容\n"
	nativeSample(t, path, external)
	clickOK(t, tt, "确认写回")
	awaitShared(t, tt, "草稿已保留")
	want(t, tt, "其他客户端的新内容")
	sharedPreview(t, tt, "native-editor-conflict")
	clickOK(t, tt, "返回修改")
	clickOK(t, tt, "预览修改")
	awaitShared(t, tt, "修改后")
	want(t, tt, "其他客户端的新内容", draft)
	if b, err := os.ReadFile(path); err != nil || string(b) != external {
		t.Fatal("conflict retry changed the original", err)
	}
	clickOK(t, tt, "确认写回")
	awaitShared(t, tt, "已写回客户端")
	if b, err := os.ReadFile(path); err != nil || string(b) != external+"§\n"+draft+"\n" {
		t.Fatalf("new preview failed to retain the draft: %q (%v)", b, err)
	}
	checkReads(t, tt)
}

func TestNativeAdoptionRoundTrip(t *testing.T) {
	f, api, tt := sharedFixture(t)
	file := filepath.Join(f.Root, "MEMORY.md")
	const body = "待核实的原件"
	nativeSample(t, file, body)
	g, err := api.Grant(t.Context(), "codex", file, "project")
	if err != nil {
		t.Fatal(err)
	}
	page, err := api.NativeList(t.Context(), app.SharedNativeInput{Grant: g.ID})
	if err != nil || len(page.Items) != 1 {
		t.Fatal(page, err)
	}
	doc, err := api.NativeRead(t.Context(), app.SharedReadInput{Grant: g.ID, Ref: page.Items[0].Ref})
	if err != nil {
		t.Fatal(err)
	}
	const note = "独立维护的项目结论"
	if _, err := api.AdoptNative(t.Context(), app.SharedAdoptInput{Grant: g.ID, Ref: doc.Ref, Version: doc.Version, Content: note}); err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "MEMORY.md")
	clickOK(t, tt, "MEMORY.md")
	awaitShared(t, tt, body)
	clickOK(t, tt, "来源详情")
	clickOK(t, tt, "复制引用")
	if tt.Clipboard() != "grant="+g.ID+" ref="+doc.Ref {
		t.Fatal("copying a citation must identify the source and document only")
	}
	clickOK(t, tt, "完成")
	clickOK(t, tt, "采纳记录")
	awaitShared(t, tt, note)
	sharedPreview(t, tt, "native-adopted-facts")
	clickOK(t, tt, "返回原文")
	want(t, tt, body)
	nativeSample(t, file, "原件已更换")
	clickOK(t, tt, "采纳记录")
	awaitShared(t, tt, "来源不可用")
	if tt.HasText(note) {
		t.Fatal("changed source still displayed a prior conclusion")
	}
	checkReads(t, tt)
}

func TestNativeEditorDropsPreviewAfterRevocation(t *testing.T) {
	f, api, tt := sharedFixture(t)
	const source = "撤权后不可见的原件"
	file := filepath.Join(f.Root, "workspace", "MEMORY.md")
	nativeSample(t, file, source)
	g, err := api.Grant(t.Context(), "openclaw", file, "project")
	if err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "MEMORY.md")
	clickOK(t, tt, "MEMORY.md")
	awaitShared(t, tt, "编辑原件")
	clickOK(t, tt, "编辑原件")
	clickOK(t, tt, "追加内容")
	nativeType(t, tt, "写回内容", "不会提交的草稿")
	clickOK(t, tt, "预览修改")
	awaitShared(t, tt, "修改后")
	if err := api.Revoke(t.Context(), g.ID); err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "确认写回")
	awaitShared(t, tt, "来源不可用，请重新选择原件")
	settle(tt)
	if tt.HasText(source) || tt.HasText("确认写回") || tt.HasText("不会提交的草稿") {
		t.Fatal("revoked preview stayed on screen", tt.Texts())
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != source {
		t.Fatal("revoked write applied", err)
	}
	checkReads(t, tt)
}
