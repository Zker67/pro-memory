package main

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/shell"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/gui/uitest"
	"github.com/egoist/mygo/ui"
)

// Exercise the shell and both pages together. The same isolated sample is used
// for interactive preview, so layout captures do not depend on a user's stores.
func TestWorkbenchRoundTrip(t *testing.T) {
	root := t.TempDir()
	svc := openPreview(root, true)
	defer svc.Close()
	api, err := svc.Shared(filepath.Join(root, "workspace", "alpha"))
	if err != nil {
		t.Fatal(err)
	}
	m := model.New(svc, filepath.Join(root, "prefs"))
	m.Scope.Set(api.ProjectKey())
	m.Mode.Set(theme.ModeLight)
	m.Page.Set(model.PageHistory)
	m.AllowNativeEditFn = func(path string) bool { return previewAllowsEdit(true, root, path) }
	tt := ui.NewTester(func() { shell.View(m) }, 1320, 820)
	defer tt.Close()
	wait := func(label string) {
		t.Helper()
		deadline := time.Now().Add(7 * time.Second)
		for {
			if _, ok := tt.Find(label); ok || tt.HasText(label) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("missing %q in %q", label, tt.Texts())
			}
			uitest.Settle(tt)
		}
	}
	click := func(label string) {
		t.Helper()
		wait(label)
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		uitest.Settle(tt)
	}
	capture := func(name string) {
		t.Helper()
		if dir := os.Getenv("PRO_MEMORY_WORKBENCH_PREVIEW"); dir != "" {
			tt.MoveTo(ui.Point{X: 5, Y: 5})
			uitest.Settle(tt)
			f, err := os.Create(filepath.Join(dir, name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := png.Encode(f, tt.Image()); err != nil {
				t.Fatal(err)
			}
		}
	}
	wait("如何在导出时保留原始时间？")
	click("搜索或跳转")
	capture("palette-home")
	tt.Type("导出")
	wait("原生记忆 · Codex")
	wait("历史会话 · Codex")
	wait("全局档案 - 做导出任务时")
	wait("生效事实 · alpha")
	capture("palette")
	tt.Key(0, ui.KeyTab)
	wait("生效事实 · alpha")
	wait("全局档案 - 做导出任务时")
	if !tt.Checked("筛选：记忆") || tt.HasText("历史会话 · Codex") || tt.HasText("原生记忆 · Codex") {
		t.Fatalf("memory must combine only facts and profile: %q", tt.Texts())
	}
	capture("palette-memory")
	// A transient native query must not overwrite the following history filter.
	click("筛选：原生记忆")
	tt.Key(0, ui.KeyTab)
	wait("历史会话 · Codex")
	if !tt.Checked("筛选：历史会话") || !tt.Focused("搜索") || tt.HasText("原生记忆 · Codex") {
		t.Fatalf("history filter or input focus lost: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	wait("返回检索结果")
	nav := m.Nav.Peek()
	if nav.Find == nil || nav.Find.Source != "history" || nav.Find.Hit.Source != "history" || nav.MessageID == 0 || nav.Item == "" || nav.Find.Hit.Snippet != "" || nav.Find.Hit.Title != "" {
		t.Fatalf("expected exact history target without content: %+v", nav)
	}
	wait("导出文件能跨设备复现这个顺序吗？")
	click("返回检索结果")
	wait("打开原会话")
	if m.Nav.Peek().Query != "导出" || tt.HasText("原生记忆 · Codex") || tt.HasText("生效事实 · alpha") {
		t.Fatal("return lost the history filter")
	}
	tt.Key(ui.Cmd, ui.KeyK)
	uitest.Settle(tt)
	tt.Type("导出")
	click("筛选：原生记忆")
	wait("原生记忆 · Codex")
	click("导出字段保留原始时间，避免跨时区排序出错。")
	wait("第 1 段")
	if nav := m.Nav.Peek(); nav.Find == nil || nav.Find.Source != "native" || nav.Find.Hit.Source != "native" || nav.Find.Hit.Grant == "" || nav.Find.Hit.Snippet != "" {
		t.Fatalf("expected a native reference with its filter: %+v", nav)
	}
	tt.Resize(920, 600)
	uitest.Settle(tt)
	capture("native-search-small")
	tt.Key(0, ui.KeyEscape)
	wait("选择一项查看原文")
	if m.MemoryView.Peek() != "unified" || !tt.HasText("原生记忆 · Codex") || tt.HasExactText("复制本段") {
		t.Fatal("closing the original must preserve the filtered search")
	}
	tt.Resize(1320, 820)
	uitest.Settle(tt)
	click("搜索或跳转")
	if !tt.Checked("筛选：全部") {
		t.Fatal("palette must reopen in aggregate mode")
	}
	tt.Type("导出")
	wait("历史会话 · Codex")
	click("导出结果要带时区。")
	wait("查看证据")
	capture("search")
	click("查看证据")
	wait("选择一项查看详情")
	click("给我一个能直接复用的 Go 函数，导出结果要带时区。")
	wait("打开原会话")
	click("打开原会话")
	wait("返回检索结果")
	wait("导出结果要带时区")
	capture("history")
	click("返回检索结果")
	wait("查看证据")
	if m.MemoryView.Peek() != "unified" {
		t.Fatal("history did not restore the selected search result")
	}
	click("原生记忆")
	wait("选择一条查看详情")
	wait("时区与日期字段约定")
	if tt.HasText("保留原始时间戳") || tt.HasText("timestamps.rules") {
		t.Fatal("initial memory view disclosed a body or included a rule")
	}
	capture("native-list")
	click("Cursor IDE")
	click("指令")
	click("export.mdc")
	wait("日期列统一使用 UTC，保留空值。")
	if tt.HasText("授权管理") || tt.HasText("选择文件或目录，或粘贴本机路径") {
		t.Fatal("client selection opened setup")
	}
	capture("cursor")
	click("Codex")
	click("时区与日期字段约定")
	wait("查看原会话")
	wait("写入规则")
	if !tt.Checked("原生记忆段") || tt.HasText("讨论了跨设备排序") {
		t.Fatal("mixed thread opened at the wrong section")
	}
	capture("native")
	click("会话摘要")
	wait("讨论了跨设备排序")
	capture("native-summary")
	click("原生记忆段")
	wait("写入规则")
	click("查看原会话")
	wait("返回原生记忆")
	wait("给我一个能直接复用的 Go 函数，导出结果要带时区。")
	if m.Nav.Peek().Item != nav.Item {
		t.Fatal("did not reach the original transcript")
	}
	capture("native-history")
	click("返回原生记忆")
	wait("查看原会话")
	wait("写入规则")
	click("全屏阅读")
	wait("退出全屏")
	capture("native-fullscreen")
	tt.Key(0, ui.KeyEscape)
	wait("全屏阅读")
	click("文档目录")
	wait("文档开头")
	capture("native-outline")
	tt.Key(0, ui.KeyEscape)
	uitest.Settle(tt)
	for _, sc := range []float32{1.25, 1.5} {
		tt.SetScale(sc)
		uitest.Settle(tt)
		if _, ok := tt.Find("关闭原文"); !ok {
			t.Fatal("scaled reader is missing the close command")
		}
		capture(fmt.Sprintf("native-scale-%.2f", sc))
	}
	tt.SetScale(1)
	m.Mode.Set(theme.ModeDark)
	capture("native-dark")
	m.Mode.Set(theme.ModeLight)
	tt.Resize(920, 600)
	uitest.Settle(tt)
	capture("native-small-light")
	m.Mode.Set(theme.ModeDark)
	uitest.Settle(tt)
	wait("写入规则")
	capture("native-small")
	click("目录")
	wait("Hermes")
	capture("native-drawer")
	click("Hermes")
	click("MEMORY.md")
	wait("导出完成后，先核对记录总数，再抽查正文。")
	click("目录")
	click("Codex")
	wait("写入规则")
	tt.Key(0, ui.KeyEscape)
	wait("选择一条查看详情")
	if m.MemoryView.Peek() != "native" {
		t.Fatal("Escape should close only the reader")
	}
	click("工作区验收手册")
	wait("在文档中查找")
	tt.Key(ui.Cmd, ui.KeyF)
	uitest.Settle(tt)
	if !tt.Focused("在文档中查找") {
		t.Fatal("Ctrl+F did not focus the reader")
	}
	tt.Type("末段定位成功")
	tt.Key(0, ui.KeyEnter)
	wait("1 / 1")
	wait("核对阅读位置是否保留")
	capture("native-find-last")
	click("搜索或跳转")
	tt.Type("导出")
	click("筛选：原生记忆")
	wait("原生记忆 · Codex")
	capture("palette-small")
	tt.Key(0, ui.KeyEscape)
	uitest.Settle(tt)
	click("搜索或跳转")
	click("统一检索")
	wait("查看证据")
	capture("search-small")
	click("纠正记忆")
	wait("修订内容")
	tt.Key(ui.Cmd, ui.Key3)
	uitest.Settle(tt)
	if m.Page.Peek() != model.PageMemories {
		t.Fatal("changed workspace behind an edit dialog")
	}
	tt.Key(0, ui.KeyEscape)
	uitest.Settle(tt)
	if m.MemoryView.Peek() != "unified" {
		t.Fatal("Escape closed search behind the editor")
	}
	click("返回记忆")
	if m.MemoryView.Peek() != "" {
		t.Fatal("return did not restore memory home")
	}
}
