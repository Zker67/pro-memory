package history_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/gui/uitest"
	"github.com/egoist/mygo/ui"
)

// Drive both the initial import and the later update through the public scanner.
func addHistory(t *testing.T, f *uitest.Fixture, session string, at time.Time, n int) {
	t.Helper()
	file, err := os.Create(filepath.Join(f.Root, ".codex", "sessions", session+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	enc := json.NewEncoder(file)
	if err := enc.Encode(map[string]any{"type": "session_meta", "payload": map[string]any{"id": session, "cwd": f.Alpha.Root}}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		kind := "user_message"
		if i%2 == 1 {
			kind = "agent_message"
		}
		row := map[string]any{"type": "event_msg", "timestamp": at.Add(time.Duration(i) * time.Second).Format(time.RFC3339), "payload": map[string]any{"type": kind, "message": fmt.Sprintf("%s 里第 %03d 行", session, i)}}
		if err := enc.Encode(row); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSelectionAcrossPages(t *testing.T) {
	f := sample(t)
	for i := 0; i < 61; i++ {
		addHistory(t, f, fmt.Sprintf("较早的对话%03d", i), time.Now().Add(-time.Duration(i+5)*time.Hour), 2)
	}
	if err := f.Svc.RescanSource(t.Context(), "codex"); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	tt := mount(t, f, 1440, 860)
	check(t, tt, "64 个会话", "1–60 / 64", "25–40 / 40")
	click(t, tt, "会话开头")
	check(t, tt, "1–16 / 40", "那旧文件里的空日期怎么处理？")
	click(t, tt, "下文")
	check(t, tt, "17–32 / 40", "讨论记录 16")
	click(t, tt, "排序")
	click(t, tt, "升序")
	check(t, tt, "61–64 / 64", "17–32 / 40", "讨论记录 16")
	click(t, tt, "收藏会话")
	check(t, tt, "取消收藏", "61–64 / 64", "17–32 / 40")
	click(t, tt, "置顶会话")
	check(t, tt, "1–60 / 64", "取消置顶", "取消收藏", "17–32 / 40", "讨论记录 16")
	click(t, tt, "取消置顶")
	check(t, tt, "61–64 / 64", "17–32 / 40")
	click(t, tt, "上一页")
	check(t, tt, "1–60 / 64", "2 条消息")
	click(t, tt, "下一页")
	check(t, tt, "61–64 / 64")
	click(t, tt, "如何在导出时保留原始时间？")
	check(t, tt, "取消收藏", "17–32 / 40", "讨论记录 16")
}

func scrollText(t *testing.T, tt *ui.Tester, dy float32) {
	t.Helper()
	r, ok := tt.Find("会话正文")
	if !ok {
		t.Fatalf("reader missing: %q", tt.Texts())
	}
	tt.Scroll(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}, 0, dy)
	uitest.Settle(tt)
}

func TestReaderWindow(t *testing.T) {
	f := sample(t)
	addHistory(t, f, "长记录", time.Now().Add(-3*time.Minute), 96)
	if err := f.Svc.RescanSource(t.Context(), "codex"); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	tt := mount(t, f, 1440, 860)
	check(t, tt, "81–96 / 96", "长记录 里第 095 行")
	for _, want := range []string{"65–96 / 96", "49–96 / 96", "33–80 / 96", "17–64 / 96", "1–48 / 96"} {
		scrollText(t, tt, -9000)
		check(t, tt, want)
	}
	scrollText(t, tt, -9000)
	check(t, tt, "长记录 里第 001 行")
	for _, want := range []string{"17–64 / 96", "33–80 / 96", "49–96 / 96"} {
		scrollText(t, tt, 9000)
		check(t, tt, want)
	}
	scrollText(t, tt, 9000)
	check(t, tt, "长记录 里第 095 行")
	click(t, tt, "会话开头")
	check(t, tt, "1–16 / 96", "长记录 里第 001 行")
	click(t, tt, "会话末尾")
	check(t, tt, "81–96 / 96", "长记录 里第 095 行")
}

func TestReaderKeepsSearchTargetOnPrepend(t *testing.T) {
	f := sample(t)
	tt := mount(t, f, 1440, 860)
	check(t, tt, "25–40 / 40")
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Type("归档")
	uitest.Settle(tt)
	check(t, tt, "1 / 2", "21–36 / 40")
	click(t, tt, "下一条命中")
	check(t, tt, "2 / 2", "25–40 / 40")
	check(t, tt, "归档字段与文件名在 export.go 中定义。")
	// After a fast wheel jump to the start of the loaded window, its old
	// first message should be at the viewport edge, with older rows above.
	box, ok := tt.Find("会话正文")
	if !ok {
		t.Fatal("no reader")
	}
	for _, step := range []struct{ label, first string }{{"9–40 / 40", "讨论记录 24"}, {"1–40 / 40", "如果时区也丢了呢？"}} {
		scrollText(t, tt, -9000)
		check(t, tt, step.label, "2 / 2")
		r, found := tt.Find(step.first)
		if !found || r.Y < box.Y || r.Y > box.Y+65 {
			t.Fatalf("prepend lost the previous edge %q: box=%+v row=%+v", step.first, box, r)
		}
	}
	click(t, tt, "上一条命中")
	check(t, tt, "1 / 2", "21–36 / 40")
}

func TestReadPositionAfterFindAndAppend(t *testing.T) {
	f := sample(t)
	tt := mount(t, f, 1400, 820)
	check(t, tt, "25–40 / 40")
	click(t, tt, "会话开头")
	check(t, tt, "1–16 / 40", "那旧文件里的空日期怎么处理？")
	click(t, tt, "下文")
	check(t, tt, "17–32 / 40", "讨论记录 16")
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Type("归档")
	check(t, tt, "1 / 2", "21–36 / 40")
	tt.Key(0, ui.KeyEscape)
	check(t, tt, "17–32 / 40", "讨论记录 16")
	click(t, tt, "全屏阅读")
	check(t, tt, "退出全屏")
	top, ok := tt.Find("讨论记录 16")
	if !ok {
		t.Fatal("reading position is missing")
	}
	file, err := os.OpenFile(filepath.Join(f.Root, ".codex", "sessions", "studio.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	err = json.NewEncoder(file).Encode(map[string]any{"type": "event_msg", "timestamp": time.Now().UTC().Format(time.RFC3339), "payload": map[string]any{"type": "user_message", "message": "刚收到的补充问题"}})
	if err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	if err = f.Svc.RescanSource(t.Context(), "codex"); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	check(t, tt, "41 条消息", "17–32 / 41", "退出全屏")
	row, ok := tt.Find("讨论记录 16")
	if !ok || row.Y != top.Y {
		t.Fatalf("append moved visible message %v to %v", top, row)
	}
	click(t, tt, "会话末尾")
	check(t, tt, "26–41 / 41", "刚收到的补充问题")
}

func TestReaderSelectionOmitsChrome(t *testing.T) {
	f := sample(t)
	tt := mount(t, f, 1400, 820)
	check(t, tt, "25–40 / 40")
	a, ok := tt.Find("讨论记录 36")
	b, found := tt.Find("讨论记录 37")
	if !ok || !found {
		t.Fatal("both turns should be visible")
	}
	tt.Drag(ui.Point{X: a.X + 1, Y: a.Y + a.H/2}, ui.Point{X: b.X + b.W - 1, Y: b.Y + b.H/2})
	tt.Key(ui.Cmd, ui.KeyC)
	text := tt.Clipboard()
	if !strings.Contains(text, "讨论记录 36") || !strings.Contains(text, "讨论记录 37") || strings.Contains(text, "Codex") || strings.Contains(text, "复制消息") {
		t.Fatalf("drag across both messages included chrome or omitted text: %q", text)
	}
	click(t, tt, "讨论记录 37")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(ui.Cmd, ui.KeyC)
	text = tt.Clipboard()
	if !strings.Contains(text, "讨论记录 35") || !strings.Contains(text, "讨论记录 37") || strings.Contains(text, "Codex") || strings.Contains(text, "复制消息") {
		t.Fatalf("select all included chrome or omitted text: %q", text)
	}
}
