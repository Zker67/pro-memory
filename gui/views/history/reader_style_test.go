package history

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

func TestReaderLayoutAndFormatting(t *testing.T) {
	timestamp := time.Date(2026, time.December, 28, 7, 36, 0, 0, time.Local).Unix()
	thread := app.HistoryThread{
		Host: "codex", Session: "sample", Title: "如何在导出时保留原始时间？",
		Project: filepath.Join("D:/workspace", "alpha"), FirstTS: timestamp, LastTS: timestamp + 750, Count: 87,
		Model: "model-v1", GitBranch: "feature/export", Source: "desktop", Tokens: 12345,
		Favorite: true, Incomplete: true,
	}
	var p *page
	source := "使用 **UTC 时间** 保存。\n\n- 导出记录\n- 保留时区\n\n```go\nreturn t.UTC().Format(time.RFC3339)\n```"
	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Apply(c, theme.ModeSystem)
		kit.Install(c)
		p = &page{c: c, m: &model.Model{Projects: ui.NewSignalFunc([]app.ProjectInfo{}, nil)},
			selected: ui.NewSignal(thread), raw: ui.NewSignal(false), full: ui.NewSignal(false),
			prompts: ui.NewSignal(false), flash: ui.NewSignal(int64(0)), actions: ui.NewSignal(app.HistoryActions{}),
			within: ui.NewSignal("UTC"), saving: ui.NewSignal(false), reading: ui.NewSignal(false),
			readErr: ui.NewSignal(false), text: ui.NewSignalFunc(app.Transcript{Hits: 1, HitIndex: 1}, nil)}
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(theme.Paper)).Children(func() {
			p.header()
			ui.Column().Style(s.Padding(16, 20), s.Gap(16), s.Width(s.Fill)).Selectable().CopyData(markdown.CopyData).Children(func() {
				p.turn(turnRow{msg: app.HistoryMessage{TS: timestamp, Role: "user", Body: "给我一个 **Go** 示例"}, focused: false})
				p.turn(turnRow{msg: app.HistoryMessage{TS: timestamp + 30, Role: "assistant", Body: source, Match: true}, focused: true})
				p.turn(turnRow{msg: app.HistoryMessage{TS: timestamp + 50, Role: "user", Body: "还有什么要注意的？\n\n1. 记录排序\n2. 重新导入"}, focused: false})
			})
		})
	}, 1100, 780)
	defer tt.Close()
	settle := func() {
		for range 5 {
			tt.Advance(16 * time.Millisecond)
		}
	}
	settle()
	for _, text := range []string{"87 条消息", "记录不完整", "feature/export", "12345 tokens", "model-v1", "desktop", "导出记录", "重新导入"} {
		if !tt.HasText(text) {
			t.Fatalf("missing %q: %q", text, tt.Texts())
		}
	}
	for _, label := range []string{"取消收藏", "置顶会话", "复制会话 ID", "切换原文与排版", "全屏阅读"} {
		if _, ok := tt.Find(label); !ok {
			t.Errorf("missing %s", label)
		}
	}
	if tt.HasText("**UTC 时间**") || tt.HasText("**Go**") || tt.HasText("查看原文中的匹配") {
		t.Fatalf("a visible hit should keep Markdown formatting: %q", tt.Texts())
	}
	save := func(name string) {
		if dir := os.Getenv("PRO_MEMORY_HISTORY_PREVIEW"); dir != "" {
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
	save("reader-format")
	if err := tt.Click("导出记录"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(ui.Cmd, ui.KeyC)
	if text := tt.Clipboard(); !strings.Contains(text, "给我一个") || !strings.Contains(text, "重新导入") ||
		!strings.Contains(text, "t.UTC()") || strings.Contains(text, "2026-12-28 07:36") {
		t.Fatalf("shared selection should include both roles without timestamps: %q", text)
	}
	tt.ClickAt(ui.Point{X: 4, Y: 4})
	tt.Resize(360, 780)
	tt.SetDark(true)
	settle()
	save("reader-compact")
	if b, ok := tt.Find("全屏阅读"); !ok || b.X+b.W > 360 {
		t.Errorf("action outside narrow reader: %+v", b)
	}
	if err := tt.Click("切换原文与排版"); err != nil {
		t.Fatal(err)
	}
	settle()
	if !tt.HasText(source) || !tt.HasText("**Go**") {
		t.Fatal("raw mode must preserve source syntax")
	}
	if x := tt.Untracked(); len(x) > 0 {
		t.Error(x)
	}
	if x := tt.StaticEffects(); len(x) > 0 {
		t.Error(x)
	}
}

func TestReaderHiddenAndLongSource(t *testing.T) {
	const source = "[项目文档](https://example.invalid/only-in-source)"
	large := "**unparsed**" + strings.Repeat("x", 64<<10)
	tt := ui.NewTester(func() {
		p := &page{c: ui.Current(), raw: ui.NewSignal(false), within: ui.NewSignal("only-in-source")}
		ui.Column().Selectable().Children(func() {
			p.turnBody(app.HistoryMessage{Body: source, Match: true}, true)
			p.turnBody(app.HistoryMessage{Body: large}, false)
		})
	}, 480, 320)
	defer tt.Close()
	for range 4 {
		tt.Advance(16 * time.Millisecond)
	}
	if !tt.HasText("**unparsed**") {
		t.Fatal("large source must stay as text")
	}
	if err := tt.Click("查看原文中的匹配"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(source) {
		t.Fatal("hidden destination must be readable in raw mode")
	}
}

func TestReaderPromptPreviewAndAttribution(t *testing.T) {
	question := strings.Repeat("细节", 190) + "附加说明"
	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Apply(c, theme.ModeSystem)
		kit.Install(c)
		p := &page{c: c, selected: ui.NewSignal(app.HistoryThread{Host: "claude@account", Session: "current"}),
			flash: ui.NewSignal(int64(0)), raw: ui.NewSignal(false),
			relations: relationNav{items: ui.NewSignalFunc([]app.HistoryRelation{{Parent: true, Session: "original", Kind: "fork"}}, nil)}}
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(8)).Children(func() {
			p.turn(turnRow{ordinal: 37, msg: app.HistoryMessage{ID: 1, Role: "user", Body: question}})
			p.turn(turnRow{msg: app.HistoryMessage{ID: 2, Role: "user", Body: "parent", Owner: "original", Branch: "fork"}})
			p.turn(turnRow{msg: app.HistoryMessage{ID: 3, Role: "assistant", Body: "details", Subagent: true}})
			p.turn(turnRow{msg: app.HistoryMessage{ID: 4, Role: "user", Body: "task", Subagent: true}})
		})
	}, 720, 900)
	defer tt.Close()
	tt.Advance(time.Second)
	for _, label := range []string{"提问 37", "展开全文", "分支 fork", "来自 original", "继承的提问", "子任务指令", "子任务", "Claude Code"} {
		if !tt.HasExactText(label) {
			t.Fatalf("missing %q from %q", label, tt.Texts())
		}
	}
	if tt.HasText("附加说明") {
		t.Fatal("long prompt rendered before expansion")
	}
	if err := tt.Click("复制消息"); err != nil || tt.Clipboard() != question {
		t.Fatalf("copy of folded prompt was truncated: %v", err)
	}
	if err := tt.Click("展开全文"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !tt.HasText("附加说明") || !tt.HasExactText("收起全文") {
		t.Fatal("failed to reveal complete prompt")
	}
}
