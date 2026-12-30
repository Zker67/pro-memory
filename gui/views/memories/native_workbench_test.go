package memories

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestNativeSourcesContinueIndependently(t *testing.T) {
	f, svc, tt := sharedFixture(t)
	tt.Resize(1320, 820)
	const term = "后续批唯一命中"
	long := strings.Repeat("a", 2<<20)
	for _, source := range []struct{ agent, directory, last string }{
		{"codex", "memories", "不匹配"},
		{"openclaw", "workspace/memory", term},
	} {
		dir := filepath.Join(f.Root, source.directory)
		for i := range 8 {
			nativeSample(t, filepath.Join(dir, fmt.Sprintf("%d.md", i)), long)
		}
		nativeSample(t, filepath.Join(dir, "z.md"), source.last)
		if _, err := svc.Grant(t.Context(), source.agent, dir, "project"); err != nil {
			t.Fatal(err)
		}
	}
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "选择一条查看详情")
	nativeType(t, tt, "搜索原生记忆", term)
	tt.Key(0, ui.KeyEnter)
	const first, second = "继续扫描 Codex · 记忆目录", "继续扫描 OpenClaw · 记忆目录"
	awaitShared(t, tt, first)
	want(t, tt, second)
	clickOK(t, tt, first)
	awaitShared(t, tt, "第 2 批 · 本批匹配 0 条")
	clickOK(t, tt, "返回全部结果")
	awaitShared(t, tt, second)
	clickOK(t, tt, second)
	awaitShared(t, tt, "第 2 批 · 本批匹配 1 条")
	clickOK(t, tt, "z.md")
	awaitShared(t, tt, "复制本段")
	copyNativePassage(t, tt)
	if tt.Clipboard() != term {
		t.Fatal("continuation opened the wrong document")
	}
	checkReads(t, tt)
}

func TestNativeKeyboardAndDeepReturn(t *testing.T) {
	f, svc, tt := sharedFixture(t)
	tt.Resize(1320, 820)
	dir := filepath.Join(f.Root, "memories")
	for i := range 125 {
		nativeSample(t, filepath.Join(dir, fmt.Sprintf("memo-%03d.md", i)), fmt.Sprintf("项目规则内容 %03d", i))
	}
	if _, err := svc.Grant(t.Context(), "codex", dir, "project"); err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "40 / 125")
	clickOK(t, tt, "排序")
	clickOK(t, tt, "按标题")
	awaitShared(t, tt, "memo-000.md")
	clickOK(t, tt, "加载更多")
	awaitShared(t, tt, "80 / 125")
	clickOK(t, tt, "加载更多")
	awaitShared(t, tt, "120 / 125")
	clickOK(t, tt, "memo-000.md")
	awaitShared(t, tt, "项目规则内容 000")
	for range 96 {
		tt.Key(0, ui.KeyDown)
	}
	awaitShared(t, tt, "项目规则内容 096")
	clickOK(t, tt, "统一检索")
	awaitShared(t, tt, "输入关键词")
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "项目规则内容 096")
	want(t, tt, "前面的条目", "memo-096.md")
	if tt.HasText("项目规则内容 000") {
		t.Fatal("reader fell back to the first result")
	}
	tt.Key(0, ui.KeyEscape)
	awaitShared(t, tt, "选择一条查看详情")
	checkReads(t, tt)
}

func copyNativePassage(t *testing.T, tt *ui.Tester) {
	t.Helper()
	old := tt.Clipboard()
	clickOK(t, tt, "复制本段")
	for until := time.Now().Add(5 * time.Second); tt.Clipboard() == old && time.Now().Before(until); {
		settle(tt)
	}
}

func TestNativeCopyRejectsWithdrawnSource(t *testing.T) {
	f, svc, tt := sharedFixture(t)
	path := filepath.Join(f.Root, "memories", "MEMORY.md")
	nativeSample(t, path, "确认前已撤回的内容")
	g, err := svc.Grant(t.Context(), "codex", path, "project")
	if err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "选择一条查看详情")
	clickOK(t, tt, "MEMORY.md")
	awaitShared(t, tt, "确认前已撤回的内容")
	before := tt.Clipboard()
	if err := svc.Revoke(t.Context(), g.ID); err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "复制本段")
	awaitShared(t, tt, "来源已变化")
	if tt.HasText("确认前已撤回的内容") || tt.HasText("MEMORY.md") || tt.Clipboard() != before {
		t.Fatal("withdrawn document remained visible or reached clipboard")
	}
	checkReads(t, tt)
}

func TestNativeTitleMatchAndOwnership(t *testing.T) {
	f, svc, tt := sharedFixture(t)
	tt.Resize(1320, 820)
	path := filepath.Join(f.Root, "memories", "审阅条件.md")
	nativeSample(t, path, "只允许打开后看到的正文")
	if _, err := svc.Grant(t.Context(), "codex", filepath.Dir(path), "project"); err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "选择一条查看详情")
	nativeType(t, tt, "搜索原生记忆", "审阅条件")
	tt.Key(0, ui.KeyEnter)
	awaitShared(t, tt, "标题命中")
	if tt.HasText("只允许打开后看到的正文") {
		t.Fatal("title hit displayed a body excerpt")
	}
	clickOK(t, tt, "审阅条件.md")
	awaitShared(t, tt, "复制本段")
	clickOK(t, tt, "来源详情")
	want(t, tt, "手动添加 · 所属项目 alpha", "内容标识", "复制引用")
	checkReads(t, tt)
}
