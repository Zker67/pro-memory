package memories

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/pkg/app"
)

func nativeSample(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func nativeType(t *testing.T, tt *ui.Tester, label, text string) {
	t.Helper()
	if err := tt.Focus(label); err != nil {
		t.Fatal(label, err)
	}
	tt.Type(text)
	settle(tt)
}

func TestSharedLibraryAutoBrowse(t *testing.T) {
	f, api, tt := sharedFixture(t)
	tt.Resize(920, 600)
	dir := filepath.Join(f.Root, "user", ".codex", "memories")
	rule := filepath.Join(f.Alpha.Root, "CLAUDE.md")
	nativeSample(t, filepath.Join(dir, "MEMORY.md"), "只在打开后显示记忆正文")
	nativeSample(t, rule, "只在打开后显示指令正文")
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "选择一条查看详情")
	want(t, tt, "目录", "MEMORY.md", "客户端记忆")
	if tt.HasText("只在打开后显示") || tt.HasText("确认添加来源") || tt.HasText("添加自定义来源 ·") {
		t.Fatal("expected a metadata list without opening content or a form")
	}
	cfg, err := api.Settings(t.Context())
	if err != nil || len(cfg.Grants) != 2 {
		t.Fatal("expected two automatically detected sources", err)
	}
	for _, g := range cfg.Grants {
		if g.Writable {
			t.Fatal("automatic discovery enabled external writes")
		}
	}
	sharedPreview(t, tt, "native-auto-short")
	clickOK(t, tt, "目录")
	want(t, tt, "按客户端", "有资料", "未发现", "Codex", "Claude Code")
	clickOK(t, tt, "查看发现详情")
	awaitShared(t, tt, rule)
	want(t, tt, dir, "查看")
	if tt.HasText("添加所选") || tt.HasText("选择本页") {
		t.Fatal("automatic sources were offered for manual addition")
	}
	clickOK(t, tt, "返回原生记忆")
	awaitShared(t, tt, "选择一条查看详情")
	clickOK(t, tt, "MEMORY.md")
	awaitShared(t, tt, "只在打开后显示记忆正文")
	clickOK(t, tt, "目录")
	clickOK(t, tt, "Claude Code")
	awaitShared(t, tt, "当前范围仅找到 1 份指令")
	clickOK(t, tt, "查看指令文件")
	awaitShared(t, tt, "指令文件")
	clickOK(t, tt, "CLAUDE.md")
	awaitShared(t, tt, "只在打开后显示指令正文")
	clickOK(t, tt, "目录")
	nativeType(t, tt, "筛选原生记忆客户端", "Hermes")
	clickOK(t, tt, "Hermes")
	awaitShared(t, tt, "刷新来源")
	want(t, tt, "添加自定义来源", "未发现 Hermes")
	if tt.HasText("添加自定义来源 ·") || tt.HasText("只在打开后显示") {
		t.Fatal("unexpected form or stale document in empty state")
	}
	sharedPreview(t, tt, "native-empty-short")
	clickOK(t, tt, "添加自定义来源")
	want(t, tt, "添加自定义来源 · Hermes")
	clickOK(t, tt, "返回原生记忆")
	awaitShared(t, tt, "刷新来源")
	nativeSample(t, filepath.Join(f.Root, "user", ".hermes", "memories", "MEMORY.md"), "刷新后可读取")
	clickOK(t, tt, "刷新来源")
	awaitShared(t, tt, "选择一条查看详情")
	clickOK(t, tt, "MEMORY.md")
	awaitShared(t, tt, "刷新后可读取")
	checkReads(t, tt)
}

func TestSharedLibraryManualProjectDiscovery(t *testing.T) {
	f, api, tt := sharedFixture(t)
	tt.Resize(920, 600)
	dir := filepath.Join(f.Root, "user", ".claude", "projects", "acct-private", "memory")
	nativeSample(t, filepath.Join(dir, "MEMORY.md"), "归属确认后可见")
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "刷新来源")
	if tt.HasText(dir) || tt.HasText("归属确认后可见") || tt.HasText("有资料") {
		t.Fatal("ambiguous location automatically attached to the current project")
	}
	nativeDirectory(t, tt)
	clickOK(t, tt, "查看发现详情")
	awaitShared(t, tt, "需选择所属项目")
	want(t, tt, dir, "仅当前项目")
	clickOK(t, tt, "选择本页可添加项")
	clickOK(t, tt, "添加所选 · 1")
	want(t, tt, "核对来源", dir, "可见范围 · alpha")
	if tt.HasText("归属确认后可见") {
		t.Fatal("review revealed document content")
	}
	clickOK(t, tt, "取消")
	cfg, err := api.Settings(t.Context())
	if err != nil || len(cfg.Grants) != 0 {
		t.Fatal("source added on cancel", err)
	}
	clickOK(t, tt, "添加来源")
	clickOK(t, tt, "确认添加来源")
	awaitShared(t, tt, "选择一条查看详情")
	cfg, err = api.Settings(t.Context())
	if err != nil || len(cfg.Grants) != 1 || cfg.Grants[0].ProjectKey != f.Alpha.Key || cfg.Grants[0].Writable {
		t.Fatal("new source does not match manual selection", err)
	}
	clickOK(t, tt, "MEMORY.md")
	awaitShared(t, tt, "归属确认后可见")
	checkReads(t, tt)
}

func TestSharedLibraryHiddenDiscovery(t *testing.T) {
	f, api, tt := sharedFixture(t)
	path := filepath.Join(f.Root, "user", ".codex", "memories", "MEMORY.md")
	nativeSample(t, path, "不可通过发现详情重新打开")
	cfg, err := api.Settings(t.Context())
	if err != nil || len(cfg.Grants) != 1 {
		t.Fatal("expected visible automatic source", err)
	}
	if err := api.Revoke(t.Context(), cfg.Grants[0].ID); err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "尚未发现可用的原生记忆来源")
	nativeDirectory(t, tt)
	clickOK(t, tt, "Codex")
	awaitShared(t, tt, "Codex 的来源已隐藏")
	nativeDirectory(t, tt)
	clickOK(t, tt, "查看发现详情")
	awaitShared(t, tt, "已隐藏 · 可在管理来源中恢复")
	if tt.HasExactText("查看") || tt.HasExactText("添加来源") || tt.HasText("添加所选") || tt.HasText("不可通过发现详情") {
		t.Fatal("hidden document offered for viewing or addition")
	}
	checkReads(t, tt)
}

func TestSharedLibraryCrossProjectReadOnly(t *testing.T) {
	f, _, tt := sharedFixture(t)
	beta, err := f.Svc.Shared(f.Beta.Root)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(f.Root, "other", "MEMORY.md")
	nativeSample(t, file, "beta 专属查阅样本")
	if _, err = beta.Grant(t.Context(), "codex", file, "project"); err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "刷新来源")
	if tt.HasText(file) {
		t.Fatal("default scope saw other project")
	}
	clickOK(t, tt, "当前项目及全局")
	clickOK(t, tt, "同场域及全局")
	awaitShared(t, tt, "选择一条查看详情")
	clickOK(t, tt, "MEMORY.md")
	awaitShared(t, tt, "beta 专属查阅样本")
	check := func() {
		t.Helper()
		want(t, tt, "跨项目只读", "beta")
		for _, text := range []string{"采纳为自有记忆", "允许写回", "写回客户端", "提交项目建议", "追加内容", "纠正原文", "恢复备份"} {
			if tt.HasText(text) {
				t.Fatal("foreign mutation offered", text)
			}
		}
	}
	check()
	sharedPreview(t, tt, "cross-project")
	clickOK(t, tt, "复制引用")
	if ref := tt.Clipboard(); !strings.HasPrefix(ref, "(ref:"+f.Beta.Key+"/codex/") || strings.Contains(ref, file) || strings.Contains(ref, "查阅样本") {
		t.Fatal("wrong citation")
	}
	clickOK(t, tt, "统一检索")
	awaitShared(t, tt, "输入关键词")
	nativeType(t, tt, "统一检索关键词", "专属查阅样本")
	clickOK(t, tt, "检索")
	awaitShared(t, tt, "没有匹配项")
	clickOK(t, tt, "当前项目会话与原生记忆")
	clickOK(t, tt, "全部会话与原生记忆")
	awaitShared(t, tt, "beta 专属查阅样本")
	clickOK(t, tt, "beta 专属查阅样本")
	awaitShared(t, tt, "跨项目只读")
	check()
	clickOK(t, tt, "全部会话与原生记忆")
	clickOK(t, tt, "当前项目会话与原生记忆")
	awaitShared(t, tt, "没有匹配项")
	if tt.HasText("beta 专属查阅样本") {
		t.Fatal("stale detail")
	}
	checkReads(t, tt)
}

func TestSharedLibraryAdoptReadOnly(t *testing.T) {
	f, api, tt := sharedFixture(t)
	file := filepath.Join(f.Root, "MEMORY.md")
	const original = "说明文档使用中文"
	nativeSample(t, file, original)
	if _, err := api.Grant(t.Context(), "codex", file, "project"); err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "选择一条查看详情")
	clickOK(t, tt, "MEMORY.md")
	awaitShared(t, tt, "采纳为自有记忆")
	if tt.HasText("提交项目建议") || tt.HasText("写回客户端") {
		t.Fatal("unexpected write path")
	}
	clickOK(t, tt, "采纳为自有记忆")
	const conclusion = "项目文档默认用中文编写"
	nativeType(t, tt, "采纳内容", conclusion)
	sharedPreview(t, tt, "adopt")
	clickOK(t, tt, "确认采纳")
	awaitShared(t, tt, "当前生效")
	awaitShared(t, tt, conclusion)
	page, err := api.Search(t.Context(), app.SharedSearchInput{Query: conclusion})
	if err != nil || len(page.Items) != 1 || page.Items[0].ProjectKey != f.Alpha.Key {
		t.Fatal("wrong adoption", err)
	}
	clickOK(t, tt, conclusion)
	clickOK(t, tt, "查看证据")
	awaitShared(t, tt, "选择一项查看详情")
	clickOK(t, tt, original)
	awaitShared(t, tt, "复制本段")
	want(t, tt, "MEMORY.md", "客户端记忆")
	tt.Key(0, ui.KeyEscape)
	awaitShared(t, tt, "选择一项查看详情")
	if tt.HasExactText("复制本段") {
		t.Fatal("dismissed source remained visible")
	}
	body, err := os.ReadFile(file)
	if err != nil || string(body) != original {
		t.Fatal("adoption changed original", err)
	}
	checkReads(t, tt)
}

func TestSharedLibraryWritePreviewRecovery(t *testing.T) {
	f, api, tt := sharedFixture(t)
	tt.Resize(920, 600)
	dir := filepath.Join(f.Root, "workspace")
	file := filepath.Join(dir, "MEMORY.md")
	const original = "请保留单元测试。\n"
	nativeSample(t, file, original)
	if _, err := api.Grant(t.Context(), "openclaw", file, "project"); err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "选择一条查看详情")
	clickOK(t, tt, "MEMORY.md")
	awaitShared(t, tt, "第 1 段")
	verifyReopened := func(label string) {
		t.Helper()
		// A write remounts the workspace, source list and then the reader.
		// The title becomes visible before the last asynchronous read finishes.
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			if !tt.HasText("确认写回") && tt.HasText("第 1 段") && tt.HasText(label) {
				return
			}
			settle(tt)
		}
		t.Fatalf("did not restore active document after write: %q", tt.Texts())
	}
	read := func() string {
		t.Helper()
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	awaitShared(t, tt, "编辑原件")
	sharedPreview(t, tt, "writable")
	clickOK(t, tt, "编辑原件")
	clickOK(t, tt, "追加内容")
	const addition = "回归使用临时目录。"
	nativeType(t, tt, "写回内容", addition)
	clickOK(t, tt, "预览修改")
	awaitShared(t, tt, "修改后")
	if read() != original {
		t.Fatal("preview changed original")
	}
	sharedPreview(t, tt, "write-preview")
	clickOK(t, tt, "确认写回")
	verifyReopened(addition)
	appended := read()
	if !strings.Contains(appended, addition) || !strings.Contains(appended, original) {
		t.Fatal("append failed")
	}
	clickOK(t, tt, "编辑原件")
	clickOK(t, tt, "纠正原文")
	nativeType(t, tt, "唯一原文", "保留单元测试")
	nativeType(t, tt, "写回内容", "运行单元测试")
	clickOK(t, tt, "预览修改")
	awaitShared(t, tt, "修改后")
	sharedPreview(t, tt, "replace-preview")
	clickOK(t, tt, "确认写回")
	verifyReopened("运行单元测试")
	if read() != strings.Replace(appended, "保留单元测试", "运行单元测试", 1) {
		t.Fatal("replace changed other content")
	}
	clickOK(t, tt, "编辑原件")
	clickOK(t, tt, "恢复备份")
	awaitShared(t, tt, "备份 1 ·")
	for _, label := range tt.Texts() {
		if strings.HasPrefix(label, "备份 1 ·") {
			clickOK(t, tt, label)
			break
		}
	}
	clickOK(t, tt, "预览修改")
	awaitShared(t, tt, "修改后")
	want(t, tt, "恢复将替换整个文件", "备份之后的其他修改也会被覆盖")
	clickOK(t, tt, "确认写回")
	verifyReopened("保留单元测试")
	if read() != appended {
		t.Fatal("failed to restore latest backup")
	}
	clickOK(t, tt, "编辑原件")
	clickOK(t, tt, "追加内容")
	nativeType(t, tt, "写回内容", "旧预览不应写入")
	clickOK(t, tt, "预览修改")
	awaitShared(t, tt, "修改后")
	nativeSample(t, file, "另一个客户端已更新")
	clickOK(t, tt, "确认写回")
	awaitShared(t, tt, "未能写回客户端")
	if read() != "另一个客户端已更新" {
		t.Fatal("stale overwrite")
	}
	clickOK(t, tt, "返回修改")
	clickOK(t, tt, "取消")
	clickOK(t, tt, "放弃草稿")
	nativeDirectory(t, tt)
	clickOK(t, tt, "管理来源")
	waitForAction := func(label string) {
		t.Helper()
		for until := time.Now().Add(8 * time.Second); time.Now().Before(until); {
			if _, ok := tt.Find(label); ok {
				return
			}
			settle(tt)
		}
		t.Fatal("source management action missing", label)
	}
	waitForAction("允许 CLI / MCP 写回")
	clickOK(t, tt, "允许 CLI / MCP 写回")
	clickOK(t, tt, "确认允许 CLI / MCP 写回")
	waitForAction("关闭 CLI / MCP 写回")
	clickOK(t, tt, "关闭 CLI / MCP 写回")
	clickOK(t, tt, "确认关闭 CLI / MCP 写回")
	waitForAction("允许 CLI / MCP 写回")
	clickOK(t, tt, "查看原生记忆")
	verifyReopened("另一个客户端已更新")
	awaitShared(t, tt, "编辑原件")
	cfg, err := api.Settings(t.Context())
	if err != nil || len(cfg.Grants) != 1 || cfg.Grants[0].Writable {
		t.Fatal("write access persisted", err)
	}
	checkReads(t, tt)
}

func TestSharedLibraryResumeReadingAndClear(t *testing.T) {
	f, api, tt := sharedFixture(t)
	tt.Resize(920, 600)
	// A project with existing grants and a new candidate should open directly
	// in the browser. Discovery remains available without taking over focus.
	rule := filepath.Join(f.Alpha.Root, "CLAUDE.md")
	nativeSample(t, rule, "另一个客户端的项目规则")
	codex := filepath.Join(f.Root, "memories", "MEMORY.md")
	const tail = "第二段内容"
	nativeSample(t, codex, "独特关键词"+strings.Repeat("索引", 1100)+tail)
	other := filepath.Join(f.Root, "other", "USER.md")
	nativeSample(t, other, "另一个客户端的记忆")
	for agent, path := range map[string]string{"codex": codex, "hermes": other} {
		if _, err := api.Grant(t.Context(), agent, path, "project"); err != nil {
			t.Fatal(err)
		}
	}
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "选择一条查看详情")
	if tt.HasText(rule) || tt.HasText(tail) {
		t.Fatal("unexpected initial disclosure")
	}
	nativeDirectory(t, tt)
	clickOK(t, tt, "Codex")
	awaitShared(t, tt, "选择一条查看详情")
	nativeDirectory(t, tt)
	nativeType(t, tt, "筛选原生记忆客户端", "no-such-client")
	want(t, tt, "没有匹配的客户端")
	clickOK(t, tt, "清除筛选")
	tt.Key(0, ui.KeyEscape)
	settle(tt)
	nativeType(t, tt, "搜索原生记忆", "独特关键词")
	clickOK(t, tt, "搜索原生记忆并查询")
	awaitShared(t, tt, "独特关键词")
	clickOK(t, tt, "MEMORY.md")
	awaitShared(t, tt, "下一段")
	clickOK(t, tt, "下一段")
	awaitShared(t, tt, tail)
	sharedPreview(t, tt, "native-reading-short")
	copyNativePassage(t, tt)
	if body := tt.Clipboard(); !strings.HasSuffix(body, tail) || strings.Contains(body, "独特关键词") {
		t.Fatal("copied more than selected passage")
	}
	nativeDirectory(t, tt)
	clickOK(t, tt, "添加自定义来源")

	clickOK(t, tt, "返回原生记忆")
	awaitShared(t, tt, tail)
	clickOK(t, tt, "目录")
	clickOK(t, tt, "Hermes")
	awaitShared(t, tt, "选择一条查看详情")
	want(t, tt, "USER.md")
	if tt.HasText(tail) || tt.HasText("独特关键词") {
		t.Fatal("query leaked across clients")
	}
	nativeDirectory(t, tt)
	nativeType(t, tt, "筛选原生记忆客户端", "Co Dex")
	tt.Key(0, ui.KeyEnter)
	awaitShared(t, tt, tail)
	want(t, tt, "第 2 段", "清除检索")
	nativeDirectory(t, tt)
	clickOK(t, tt, "查看发现详情")
	awaitShared(t, tt, rule)
	clickOK(t, tt, "返回原生记忆")
	awaitShared(t, tt, tail)
	nativeDirectory(t, tt)
	if tt.HasText("Hermes") {
		t.Fatal("client filter was reset")
	}
	tt.Key(0, ui.KeyEscape)
	settle(tt)
	tt.Resize(1440, 860)
	tt.SetDark(true)
	settle(tt)
	sharedPreview(t, tt, "native-reading-wide")
	clickOK(t, tt, "关闭原文")
	awaitShared(t, tt, "选择一条查看详情")
	if tt.HasText(tail) {
		t.Fatal("detail still visible")
	}
	clickOK(t, tt, "清除检索")
	awaitShared(t, tt, "选择一条查看详情")
	if tt.HasText("独特关键词") {
		t.Fatal("query was not cleared")
	}
	checkReads(t, tt)
}

func TestSharedLibrarySearchPositionAndRetry(t *testing.T) {
	f, _, tt := sharedFixture(t)
	tt.Resize(920, 600)
	path := filepath.Join(f.Root, "user", ".codex", "memories", "MEMORY.md")
	const term = "按需定位命中"
	nativeSample(t, path, "文件开头"+strings.Repeat("导出时将日期保存为 UTC，并在显示时转换成本地时区。\n\n", 90)+term+strings.Repeat("验证时区跨日、夏令时边界和空日期。\n", 150)+"文件结尾")
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "选择一条查看详情")
	nativeType(t, tt, "搜索原生记忆", term)
	clickOK(t, tt, "搜索原生记忆并查询")
	awaitShared(t, tt, term)
	clickOK(t, tt, "MEMORY.md")
	awaitShared(t, tt, "复制本段")
	copyPassage := func() string { t.Helper(); copyNativePassage(t, tt); return tt.Clipboard() }
	initial := copyPassage()
	if !strings.Contains(initial, term) || strings.Contains(initial, "文件开头") || strings.Contains(initial, "文件结尾") {
		t.Fatal("unbounded read or incorrect hit")
	}
	clickOK(t, tt, "上一段")
	awaitShared(t, tt, "回到命中处")
	tt.Advance(4 * time.Second)
	sharedPreview(t, tt, "native-hit-context")
	clickOK(t, tt, "回到命中处")
	awaitShared(t, tt, "复制本段")
	if copyPassage() != initial {
		t.Fatal("lost original hit")
	}
	nativeType(t, tt, "搜索原生记忆", "草稿")
	awaitShared(t, tt, "恢复关键词")

	clickOK(t, tt, "恢复关键词")
	nativeSample(t, path, "文件已替换")
	clickOK(t, tt, "搜索原生记忆并查询")
	awaitShared(t, tt, "没有匹配的记忆")
	if tt.HasExactText("复制本段") || tt.HasText("恢复关键词") {
		t.Fatal("stale native result remained visible")
	}
	checkReads(t, tt)
}

func nativeDirectory(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if tt.HasExactText("目录") && !tt.HasText("筛选原生记忆客户端") {
		clickOK(t, tt, "目录")
	}
	awaitShared(t, tt, "筛选原生记忆客户端")
}
