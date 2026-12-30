package memories

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestNativeDocumentContinuousScroll(t *testing.T) {
	f, svc, tt := sharedFixture(t)
	file := filepath.Join(f.Root, "MEMORY.md")
	first := strings.Repeat("甲", nativePassageSize)
	second := strings.Repeat("乙", nativePassageSize)
	nativeSample(t, file, first+second+"尾部")
	if _, err := svc.Grant(t.Context(), "codex", file, "project"); err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "选择一条查看详情")
	clickOK(t, tt, "MEMORY.md")
	awaitShared(t, tt, "复制本段")
	scroll := func(dy float32) {
		r, ok := tt.Find("原生记忆正文")
		if !ok {
			t.Fatal("reader missing")
		}
		tt.Scroll(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}, 0, dy)
		settle(tt)
	}
	scroll(10000)
	awaitShared(t, tt, "乙乙")
	scroll(10000)
	awaitShared(t, tt, "第 2 段")
	copyNativePassage(t, tt)
	if tt.Clipboard() != second {
		t.Fatal("wrong visible passage after scrolling")
	}
	scroll(-10000)
	awaitShared(t, tt, "第 1 段")
	copyNativePassage(t, tt)
	if tt.Clipboard() != first {
		t.Fatal("failed to return to original passage")
	}
	checkReads(t, tt)
}

func TestNativeDocumentOutlineFindAndRevocation(t *testing.T) {
	f, svc, tt := sharedFixture(t)
	file := filepath.Join(f.Root, "MEMORY.md")
	const first = "# 第一章\n\n**字符定位**与时区\n\n"
	const second = "## 下一章\n\n最后一次命中在这里。"
	const word = "时间边界"
	lead := first + strings.Repeat("界", nativePassageSize-len([]rune(first))-1)
	body := lead + word + " 🐻\n\n" + strings.Repeat("按原始时区导出每一条记录。\n\n", 155) + second + word
	nativeSample(t, file, body)
	g, err := svc.Grant(t.Context(), "codex", file, "project")
	if err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "原生记忆")
	awaitShared(t, tt, "选择一条查看详情")
	clickOK(t, tt, "MEMORY.md")
	awaitShared(t, tt, "复制本段")
	if tt.HasText("最后一次命中") {
		t.Fatal("preloaded a later passage")
	}
	clickOK(t, tt, "文档目录")
	awaitShared(t, tt, "下一章")
	clickOK(t, tt, "下一章")
	awaitShared(t, tt, "最后一次命中")
	copyNativePassage(t, tt)
	if tt.Clipboard() != second+word {
		t.Fatal("outline sought the wrong original offset")
	}
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Type(word)
	tt.Advance(250 * time.Millisecond)
	awaitShared(t, tt, "1 / 2")
	awaitShared(t, tt, "复制本段")
	copyNativePassage(t, tt)
	if !strings.Contains(tt.Clipboard(), word+" 🐻") || strings.Contains(tt.Clipboard(), "最后一次命中") {
		t.Fatal("match across a passage boundary not resolved")
	}
	clickOK(t, tt, "下一处匹配")
	awaitShared(t, tt, "2 / 2")
	awaitShared(t, tt, "最后一次命中")
	clickOK(t, tt, "全屏阅读")
	awaitShared(t, tt, "退出全屏")
	clickOK(t, tt, "切换原文与排版")
	tt.Resize(920, 600)
	tt.SetDark(true)
	settle(tt)
	sharedPreview(t, tt, "native-document-search")
	clickOK(t, tt, "退出全屏")
	if err := svc.Revoke(t.Context(), g.ID); err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "上一处匹配")
	awaitShared(t, tt, "来源已变化")
	if tt.HasExactText("复制本段") || tt.HasText("最后一次命中") {
		t.Fatal("content retained after revoke")
	}
	checkReads(t, tt)
}
