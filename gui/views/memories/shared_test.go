package memories

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/uitest"
	"github.com/Zker67/pro-memory/pkg/app"
)

func sharedPreview(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if out := os.Getenv("PRO_MEMORY_SHARED_PREVIEW"); out != "" {
		file, err := os.Create(filepath.Join(out, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if err := png.Encode(file, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
}

func awaitShared(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	// Async storage and catalog reads run on wall time, not the UI test clock.
	for until := time.Now().Add(8 * time.Second); time.Now().Before(until); {
		if tt.HasText(label) {
			return
		}
		settle(tt)
	}
	want(t, tt, label)
}

func sharedFixture(t *testing.T) (*uitest.Fixture, *app.SharedMemory, *ui.Tester) {
	t.Helper()
	f := uitest.New(t)
	svc, err := f.Svc.Shared(f.Alpha.Root)
	if err != nil {
		t.Fatal(err)
	}
	tt := mount(t, f)
	clickOK(t, tt, "alpha")
	clickOK(t, tt, "共享记忆")
	awaitShared(t, tt, "查看事实明细")
	return f, svc, tt
}

func TestSharedProjectExceptionAndCorrection(t *testing.T) {
	f, svc, tt := sharedFixture(t)
	want(t, tt, "全局记忆", "在工作台编辑", "回复一律用简体中文")
	sharedPreview(t, tt, "profile")
	clickOK(t, tt, "查看事实明细")
	awaitShared(t, tt, "当前生效")
	clickOK(t, tt, "回复一律用简体中文")
	want(t, tt, "添加项目例外", "手动指定")
	sharedPreview(t, tt, "active")
	clickOK(t, tt, "添加项目例外")
	if err := tt.Focus("修订内容"); err != nil {
		t.Fatal(err)
	}
	tt.Type("alpha 的交付文档使用英文")
	settle(tt)
	clickOK(t, tt, "保存并生效")
	awaitShared(t, tt, "已添加项目例外")
	fact := factByContent(t, f.Svc, "alpha 的交付文档使用英文")
	if fact.ProjectKey != f.Alpha.Key {
		t.Fatal("project exception crossed scope")
	}
	got, err := svc.Search(context.Background(), app.SharedSearchInput{Scope: "global"})
	if err != nil || len(got.Items) != 1 || got.Items[0].Content != "回复一律用简体中文" {
		t.Fatalf("global changed %+v %v", got, err)
	}
	clickOK(t, tt, "回复一律用简体中文")
	clickOK(t, tt, "纠正记忆")
	if err := tt.Focus("修订内容"); err != nil {
		t.Fatal(err)
	}
	tt.Type("，代码除外")
	settle(tt)
	clickOK(t, tt, "保存并生效")
	awaitShared(t, tt, "已纠正记忆")
	after, err := svc.Search(context.Background(), app.SharedSearchInput{Scope: "global"})
	if err != nil || len(after.Items) != 1 || after.Items[0].ID == got.Items[0].ID || !strings.Contains(after.Items[0].Content, "代码除外") {
		t.Fatalf("wrong correction %+v %v", after, err)
	}
	checkReads(t, tt)
}

func TestSharedNativeCustomSourceAndPaging(t *testing.T) {
	f, svc, tt := sharedFixture(t)
	ctx := context.Background()
	file := filepath.Join(f.Root, "MEMORY.md")
	body := "首段证据" + strings.Repeat("项目测试内容 ", 305) + "末段证据"
	if err := os.WriteFile(file, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "添加自定义来源")
	if tt.HasExactText("原生记忆路径") {
		t.Fatal("custom path form opened without a request")
	}
	clickOK(t, tt, "Codex")
	awaitShared(t, tt, "未发现 Codex")
	clickOK(t, tt, "添加自定义来源")
	awaitShared(t, tt, "原生记忆路径")
	sharedPreview(t, tt, "inline")
	if err := tt.Focus("原生记忆路径"); err != nil {
		t.Fatal(err)
	}
	tt.Type(file)
	settle(tt)
	clickOK(t, tt, "添加来源")
	clickOK(t, tt, "确认添加")
	awaitShared(t, tt, "选择一条查看详情")
	cfg, err := svc.Settings(ctx)
	if err != nil || len(cfg.Grants) != 1 || cfg.Grants[0].ProjectKey != f.Alpha.Key {

		t.Fatalf("wrong grant %+v %v %v", cfg, err, tt.Texts())
	}

	want(t, tt, "MEMORY.md")
	if tt.HasText("首段证据") {
		t.Fatal("native body shown before selection")
	}
	if err := tt.Focus("搜索原生记忆"); err != nil {
		t.Fatal(err)
	}
	tt.Type("项目测试")
	settle(tt)
	clickOK(t, tt, "搜索原生记忆并查询")
	awaitShared(t, tt, "选择一条查看详情")
	clickOK(t, tt, "MEMORY.md")
	awaitShared(t, tt, "下一段")
	sharedPreview(t, tt, "native")
	want(t, tt, "首段证据", "下一段")
	if tt.HasText("末段证据") {
		t.Fatal("unexpected text")
	}
	clickOK(t, tt, "下一段")
	awaitShared(t, tt, "末段证据")
	want(t, tt, "末段证据", "上一段")
	// The list intentionally keeps the original match. Copy must stay local to the current passage.
	copyNativePassage(t, tt)
	if got := tt.Clipboard(); strings.Contains(got, "首段证据") || !strings.HasSuffix(got, "末段证据") {
		t.Fatal("retained old body in active passage")
	}
	if !tt.HasText("首段证据") {
		t.Fatal("lost the matching snippet in the list")
	}
	clickOK(t, tt, "管理来源")
	awaitShared(t, tt, "移除来源")
	sharedPreview(t, tt, "grants")
	clickOK(t, tt, "移除来源")
	clickOK(t, tt, "确认移除")
	awaitShared(t, tt, "尚未发现来源")
	if _, err := svc.NativeList(ctx, app.SharedNativeInput{Grant: cfg.Grants[0].ID}); err == nil {
		t.Fatal("revoked source readable")
	}
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "添加自定义来源")
	if raw, err := os.ReadFile(file); err != nil || string(raw) != body {
		t.Fatal("removal changed the original file", err)
	}
	checkReads(t, tt)
}

func TestSharedAutomaticSourceVisibility(t *testing.T) {
	f, svc, tt := sharedFixture(t)
	ctx := t.Context()
	path := filepath.Join(f.Root, "user", ".codex", "memories", "MEMORY.md")
	const body = "北极星索引测试"
	nativeSample(t, path, body)
	tt.Resize(920, 600)
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "选择一条查看详情")
	clickOK(t, tt, "MEMORY.md")
	awaitShared(t, tt, body)
	nativeDirectory(t, tt)
	clickOK(t, tt, "管理来源")
	awaitShared(t, tt, "隐藏来源")
	want(t, tt, "自动发现", filepath.Dir(path))
	if tt.HasText(body) || tt.HasExactText("原生记忆路径") {
		t.Fatal("source management exposed document content or opened the form")
	}
	checkVisible := func(visible bool) {
		t.Helper()
		cfg, err := svc.Settings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if visible {
			if len(cfg.Grants) != 1 || cfg.Grants[0].Writable || len(cfg.Hidden) != 0 {
				t.Fatal("unexpected visible sources", cfg)
			}
		} else if len(cfg.Grants) != 0 || len(cfg.Hidden) != 1 {
			t.Fatal("unexpected hidden sources", cfg)
		}
		page, err := svc.Find(ctx, app.SharedFindInput{Query: body, Source: "native"})
		if err != nil || (len(page.Items) > 0) != visible {
			t.Fatal("search ignored source visibility", page, err)
		}
	}
	checkVisible(true)
	clickOK(t, tt, "隐藏来源")
	awaitShared(t, tt, "恢复来源")
	checkVisible(false)
	clickOK(t, tt, "查看原生记忆")
	awaitShared(t, tt, "尚未发现可用的原生记忆来源")
	if tt.HasText(body) || tt.HasExactText("MEMORY.md") {
		t.Fatal("hidden source remained in the reader")
	}
	nativeDirectory(t, tt)
	clickOK(t, tt, "管理来源")
	awaitShared(t, tt, "恢复来源")
	clickOK(t, tt, "恢复来源")
	awaitShared(t, tt, "可用来源")
	checkVisible(true)
	clickOK(t, tt, "查看原生记忆")
	awaitShared(t, tt, "MEMORY.md")
	clickOK(t, tt, "MEMORY.md")
	awaitShared(t, tt, body)
	if raw, err := os.ReadFile(path); err != nil || string(raw) != body {
		t.Fatal("visibility changed original file", err)
	}
	checkReads(t, tt)
}

func TestSharedRestoringSourceKeepsRemoteWriteOff(t *testing.T) {
	f, svc, tt := sharedFixture(t)
	nativeSample(t, filepath.Join(f.Root, "user", ".hermes", "memories", "MEMORY.md"), "桌面直接查看，远程修改需明确开启")
	clickOK(t, tt, "管理来源")
	awaitShared(t, tt, "允许 CLI / MCP 写回")
	clickOK(t, tt, "允许 CLI / MCP 写回")
	clickOK(t, tt, "确认允许 CLI / MCP 写回")
	awaitShared(t, tt, "关闭 CLI / MCP 写回")
	before, err := svc.Settings(t.Context())
	if err != nil || len(before.Grants) != 1 || !before.Grants[0].Writable {
		t.Fatal("write switch did not apply to the automatic source", before, err)
	}
	clickOK(t, tt, "隐藏来源")
	want(t, tt, "CLI 和 MCP 写回也会关闭")
	clickOK(t, tt, "确认隐藏")
	awaitShared(t, tt, "恢复来源")
	clickOK(t, tt, "恢复来源")
	awaitShared(t, tt, "允许 CLI / MCP 写回")
	after, err := svc.Settings(t.Context())
	if err != nil || len(after.Grants) != 1 || after.Grants[0].Writable || after.Grants[0].ID == before.Grants[0].ID {
		t.Fatal("restoring a source revived old references or write access", after, err)
	}
	checkReads(t, tt)
}

func TestSharedDisconnectedSourceCanDisableRemoteWrite(t *testing.T) {
	f, svc, tt := sharedFixture(t)
	ctx := t.Context()
	dir := filepath.Join(f.Root, "user", ".hermes", "memories")
	nativeSample(t, filepath.Join(dir, "MEMORY.md"), "离线后不应出现正文")
	cfg, err := svc.Settings(ctx)
	if err != nil || len(cfg.Grants) != 1 {
		t.Fatal(cfg, err)
	}
	if _, err = svc.NativeAccess(ctx, cfg.Grants[0].ID, true); err != nil {
		t.Fatal(err)
	}
	offline := filepath.Join(f.Root, "offline")
	if err = os.Rename(dir, offline); err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "管理来源")
	awaitShared(t, tt, "已失联")
	want(t, tt, dir, "关闭 CLI / MCP 写回")
	if tt.HasExactText("允许 CLI / MCP 写回") || tt.HasExactText("隐藏来源") || tt.HasText("离线后不应出现正文") {
		t.Fatal("offline capability leaked")
	}
	clickOK(t, tt, "关闭 CLI / MCP 写回")
	clickOK(t, tt, "确认关闭 CLI / MCP 写回")
	awaitShared(t, tt, "尚未发现来源")
	if tt.HasExactText("已失联") {
		t.Fatal("revoked source remained in disconnected section")
	}
	if err = os.Rename(offline, dir); err != nil {
		t.Fatal(err)
	}
	after, err := svc.Settings(ctx)
	if err != nil || len(after.Grants) != 1 || after.Grants[0].Writable || len(after.Disconnected) != 0 {
		t.Fatal("write access revived", after, err)
	}
	checkReads(t, tt)
}

func TestSharedReviewConfirmationAndClosedSwitch(t *testing.T) {
	_, svc, tt := sharedFixture(t)
	ctx := context.Background()
	clickOK(t, tt, "管理来源")
	awaitShared(t, tt, "开启外部建议")
	clickOK(t, tt, "开启外部建议")
	clickOK(t, tt, "确认更改")
	awaitShared(t, tt, "关闭外部建议")
	got, err := svc.Search(ctx, app.SharedSearchInput{Query: "SQLite"})
	if err != nil || got.Total != 1 {
		t.Fatalf("select target %+v %v", got, err)
	}
	old := got.Items[0]
	content := "alpha 测试库仍使用 SQLite"
	evidence := "已核对开发环境配置"
	receipt, err := svc.Suggest(ctx, app.SharedSuggestInput{TargetID: old.ID, TargetVersion: old.Version, Agent: "claude", Evidence: evidence, Content: content})
	if err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "建议审核")
	awaitShared(t, tt, content)
	if tt.HasText(evidence) {
		t.Fatal("evidence loaded before selection")
	}
	clickOK(t, tt, content)
	awaitShared(t, tt, "拟改为")
	want(t, tt, "拟替代的原值", "拟改为", old.Content, evidence, "未经核实")
	sharedPreview(t, tt, "review")
	clickOK(t, tt, "接受建议")
	before, err := svc.Search(ctx, app.SharedSearchInput{ID: old.ID})
	if err != nil || before.Total != 1 || before.Items[0].Content != old.Content {
		t.Fatal("target changed before confirmation", err)
	}
	clickOK(t, tt, "确认写入")
	awaitShared(t, tt, "暂无待审核的建议")
	approved, err := svc.Proposal(ctx, receipt.ID)
	if err != nil || approved.Status != "accepted" {
		t.Fatal("review did not succeed", err)
	}
	after, err := svc.Search(ctx, app.SharedSearchInput{Query: "SQLite"})
	if err != nil || after.Total != 1 || after.Items[0].Content != content || after.Items[0].Origin != "reviewed" {
		t.Fatalf("wrong effective record %+v %v", after, err)
	}
	another := "临时测试建议"
	candidate, err := svc.Suggest(ctx, app.SharedSuggestInput{Agent: "codex", Evidence: "待核实", Content: another})
	if err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "管理来源")
	awaitShared(t, tt, "关闭外部建议")
	clickOK(t, tt, "关闭外部建议")
	clickOK(t, tt, "确认更改")
	awaitShared(t, tt, "开启外部建议")
	clickOK(t, tt, "建议审核")
	awaitShared(t, tt, another)
	clickOK(t, tt, another)
	awaitShared(t, tt, "拒绝建议")
	want(t, tt, "外部建议已关闭", "拒绝建议")
	clickOK(t, tt, "拒绝建议")
	clickOK(t, tt, "确认拒绝")
	awaitShared(t, tt, "暂无待审核的建议")
	rejected, err := svc.Proposal(ctx, candidate.ID)
	if err != nil || rejected.Status != "rejected" {
		t.Fatal("rejection blocked by closed switch", err)
	}
	checkReads(t, tt)
}

func TestSharedGlobalProfileAndProjectIsolation(t *testing.T) {
	f := uitest.New(t)
	api, err := f.Svc.Shared(f.Alpha.Root)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(f.Root, "MEMORY.md")
	if err := os.WriteFile(file, []byte("仅 alpha 可见的内容"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := api.Grant(context.Background(), "codex", file, "project"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Svc.SaveNotes(app.GlobalKey, "# 实际开场档案\n- 仅在档案内出现的内容\n", "", true); err != nil {
		t.Fatal(err)
	}
	tt := mount(t, f)
	clickOK(t, tt, "全局")
	clickOK(t, tt, "共享记忆")
	awaitShared(t, tt, "仅在档案内出现的内容")
	want(t, tt, "仅全局", "在工作台编辑")
	clickOK(t, tt, "查看事实明细")
	awaitShared(t, tt, "当前生效")
	if tt.HasExactText("添加项目例外") || tt.HasText("alpha 使用 SQLite WAL 模式") {
		t.Fatalf("global selection gained project entries %v", tt.Texts())
	}
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "添加自定义来源")
	if tt.HasText(file) {
		t.Fatal("project source appeared outside its project")
	}
	clickOK(t, tt, "建议审核")
	want(t, tt, "请选择一个已登记项目")
	clickOK(t, tt, "全局记忆")
	clickOK(t, tt, "在工作台编辑")
	want(t, tt, "快照历史", "仅在档案内出现的内容")
	if tt.HasText("查看事实明细") {
		t.Fatal("did not return to existing workbench")
	}
	checkReads(t, tt)
}

func TestSharedNativeGroupsAndChangedEvidence(t *testing.T) {
	f, svc, tt := sharedFixture(t)
	dir := filepath.Join(f.Root, "memories")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"AGENTS.md": "仅作指令", "MEMORY.md": "用户选择的记忆样本", "memory_summary.md": "平台生成的摘要"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	if _, err := svc.Grant(ctx, "codex", dir, "project"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Enable(ctx, true); err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "客户端记忆")
	clickOK(t, tt, "全部")
	awaitShared(t, tt, "指令文件")
	want(t, tt, "平台摘要", "客户端记忆", "Claude Code", "Cursor")
	clickOK(t, tt, "AGENTS.md")
	awaitShared(t, tt, "指令仅供查看")
	if tt.HasText("提交项目建议") {
		t.Fatal("instruction file was eligible as evidence")
	}
	clickOK(t, tt, "Claude Code")
	awaitShared(t, tt, "未发现 Claude Code")
	want(t, tt, "未发现 Claude Code", "添加自定义来源")
	if tt.HasText("仅作指令") {
		t.Fatal("stale body remained after client switch")
	}
	clickOK(t, tt, "Codex")
	awaitShared(t, tt, "客户端记忆")
	clickOK(t, tt, "全部")
	awaitShared(t, tt, "平台摘要")
	clickOK(t, tt, "MEMORY.md")
	awaitShared(t, tt, "用户选择的记忆样本")
	sharedPreview(t, tt, "grouped")
	tt.Resize(920, 600)
	settle(tt)
	sharedPreview(t, tt, "small")
	clickOK(t, tt, "提交项目建议")
	if err := tt.Focus("建议内容"); err != nil {
		t.Fatal(err)
	}
	draft := "从原生记忆提交的新建议"
	tt.Type(draft)
	settle(tt)
	clickOK(t, tt, "提交审核")
	awaitShared(t, tt, "选择一条查看详情")
	if err := os.WriteFile(filepath.Join(dir, "MEMORY.md"), []byte("已经变更的来源"), 0600); err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, draft)
	awaitShared(t, tt, "来源不可用")
	if tt.HasText("用户选择的记忆样本") {
		t.Fatal("stale evidence shown")
	}
	if err := tt.Click("接受建议"); err == nil {
		settle(tt)
		if tt.HasText("确认写入") {
			t.Fatal("approval offered on stale evidence")
		}
	}
	checkReads(t, tt)
}
