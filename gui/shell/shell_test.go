package shell

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/uitest"
)

func TestShellSwitchesPagesThemesAndPalette(t *testing.T) {
	f := uitest.New(t)
	m := f.Model
	tt := ui.NewTester(func() { View(m) }, 1440, 860)
	tt.Advance(100 * time.Millisecond)
	for _, want := range []string{"Pro Memory", "记忆", "整理", "项目", "搜索或跳转", "设置", "全局档案", "alpha", "beta"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q in %q", want, tt.Texts())
		}
	}
	for i, name := range model.PageNames {
		if err := tt.Click(name); err != nil {
			t.Fatal(err)
		}
		tt.Advance(50 * time.Millisecond)
		if m.Page.Peek() != model.Page(i) {
			t.Fatalf("clicking %s showed page %d", name, m.Page.Peek())
		}
	}
	tt.Key(ui.Cmd, ui.Key1)
	if m.Page.Peek() != model.PageMemories {
		t.Fatal("Ctrl+1 goes to memories")
	}
	labels := map[string]string{"light": "外观：跟随系统", "dark": "外观：浅色", "system": "外观：深色"}
	for _, mode := range []string{"light", "dark", "system"} {
		if err := tt.Click(labels[mode]); err != nil {
			t.Fatal(err)
		}
		tt.Advance(50 * time.Millisecond)
		if m.Mode.Peek() != mode {
			t.Fatalf("theme cycles to %s, got %s", mode, m.Mode.Peek())
		}
	}
	tt.SetDark(true)
	tt.Advance(50 * time.Millisecond)
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("立即整理") || !tt.HasText("召回预演") {
		t.Fatalf("palette shows commands: %q", tt.Texts())
	}
	tt.Type("beta")
	tt.Advance(50 * time.Millisecond)
	tt.Key(0, ui.KeyEnter)
	tt.Advance(200 * time.Millisecond)
	if m.Nav.Peek().Item != f.Beta.Key || m.Page.Peek() != model.PageProjects {
		t.Fatalf("palette opens a project: nav=%+v page=%d", m.Nav.Peek(), m.Page.Peek())
	}
	clickFoot := func(label string, open *ui.Signal[bool], want string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Advance(200 * time.Millisecond)
		if !open.Peek() || !tt.HasText(want) {
			t.Fatalf("%s opens a dialog showing %q: %q", label, want, tt.Texts())
		}
		tt.Key(0, ui.KeyEscape)
		tt.Advance(200 * time.Millisecond)
		if open.Peek() {
			t.Fatalf("Escape closes %s", label)
		}
	}
	clickFoot("使用说明", m.HelpOpen, "开始使用")
	clickFoot("设置", m.SettingsOpen, "整理模型")
	for _, k := range []struct {
		mods ui.Modifiers
		key  ui.Key
		open *ui.Signal[bool]
	}{{0, ui.KeyF1, m.HelpOpen}, {ui.Cmd, ui.KeyComma, m.SettingsOpen}} {
		tt.Key(k.mods, k.key)
		tt.Advance(200 * time.Millisecond)
		if !k.open.Peek() {
			t.Fatal("F1 opens the guide and Ctrl+, the settings")
		}
		tt.Key(0, ui.KeyEscape)
		tt.Advance(200 * time.Millisecond)
	}
	tt.Resize(1100, 720)
	tt.Advance(100 * time.Millisecond)
	if !tt.HasText("目录") {
		t.Fatalf("narrow windows fold the navigation into a drawer: %q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("signals read once in views: %v", u)
	}
}

func TestPaletteUnifiedSearchKeepsQuery(t *testing.T) {
	f := uitest.New(t)
	tt := ui.NewTester(func() { View(f.Model) }, 1440, 860)
	defer tt.Close()
	uitest.Settle(tt)
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Advance(200 * time.Millisecond)
	tt.Type("SQLite")
	uitest.Settle(tt)
	if err := tt.Click("统一检索「SQLite」"); err != nil {
		t.Fatal(err)
	}
	for range 20 {
		uitest.Settle(tt)
		if tt.HasText("不含历史会话") && f.Model.Nav.Peek().Query == "SQLite" {
			return
		}
	}
	t.Fatalf("palette did not open global unified search: %q", tt.Texts())
}

func TestTitleBarFitsWindowControls(t *testing.T) {
	f := uitest.New(t)
	tt := ui.NewTester(func() { View(f.Model) }, 1440, 860)
	defer tt.Close()
	for _, size := range []struct{ width, height, left, right float32 }{
		{1440, 860, 0, 138}, {920, 600, 0, 138}, {920, 600, 84, 0}, {920, 600, 0, 0}, {1080, 720, 0, 138},
		{1088, 720, 0, 138}, {1178, 720, 0, 138}, {1248, 720, 0, 138}, {1288, 720, 0, 138}, {1700, 960, 0, 138},
	} {
		ss := f.Model.SyncStatus.Peek()
		ss.PausedJobs = 123456789
		f.Model.SyncStatus.Set(ss)
		tt.Resize(size.width, size.height)
		tt.SetTitleBar(ui.TitleBar{Height: 32, Left: size.left, Right: size.right, Bottom: 32})
		tt.Advance(100 * time.Millisecond)
		last := size.left
		for _, duplicate := range []string{"统一检索", "命令面板"} {
			if r, ok := tt.Find(duplicate); ok && r.Y < TitleBarHeight {
				t.Fatalf("duplicate search button %q at %+v", duplicate, r)
			}
		}
		for _, label := range []string{"记忆", "整理", "项目", "原生记忆", "会话", "搜索或跳转", "外观：跟随系统"} {
			r, ok := tt.Find(label)
			if !ok || r.X < last || r.X+r.W > size.width-size.right || r.Y < 0 || r.Y+r.H > TitleBarHeight || r.W < 26 {
				t.Fatalf("title bar %+v: %q bounds %+v after x=%.1f", size, label, r, last)
			}
			if tt.DragRegionAt(r.Center()) {
				t.Fatalf("button %s is draggable", label)
			}
			switch label {
			case "原生记忆":
				if r.X-last < 12 {
					t.Fatalf("missing separator after projects at %.0f px", size.width)
				}
			case "整理", "项目", "会话":
				if r.X-last >= 12 {
					t.Fatalf("unexpected gap before %s at %.0f px", label, size.width)
				}
			}
			if label == "搜索或跳转" {
				tools, ok := tt.Find("工具与状态")
				left, right := r.X-last, tools.X-r.X-r.W
				if !ok || left < 24 || right < 24 || left-right > 2 || right-left > 2 || r.W < 116 || !tt.HasExactText("搜索或跳转…") {
					t.Fatalf("title bar %+v: search %+v, left %.1f right %.1f, tools %+v", size, r, left, right, tools)
				}
				if !tt.DragRegionAt(ui.Point{X: (last + r.X) / 2, Y: TitleBarHeight / 2}) {
					t.Fatalf("title bar %+v missing free drag region between %.1f and %.1f", size, last, r.X)
				}
			}
			last = r.X + r.W
		}
	}
}

func TestShellLibraryRoutesAndShortcutIsolation(t *testing.T) {
	f := uitest.New(t)
	m := f.Model
	tt := ui.NewTester(func() { View(m) }, 1440, 860)
	defer tt.Close()
	uitest.Settle(tt)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Advance(200 * time.Millisecond)
	}
	want := func(view string) {
		t.Helper()
		active := view
		if active == "memory-home" {
			active = ""
		}
		if m.Page.Peek() != model.PageMemories || m.Nav.Peek().View != view || m.MemoryView.Peek() != active {
			t.Fatalf("wanted %q, got page=%d target=%+v active=%q", view, m.Page.Peek(), m.Nav.Peek(), m.MemoryView.Peek())
		}
	}
	find := func() { tt.Key(ui.Cmd|ui.Shift, ui.KeyF); tt.Advance(200 * time.Millisecond) }
	click("会话")
	if err := tt.Focus("搜索会话原文…"); err != nil {
		t.Fatal(err)
	}
	find()
	if !tt.Focused("搜索会话原文…") || m.Page.Peek() != model.PageHistory {
		t.Fatal("global find stole editor focus")
	}
	click("项目")
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Advance(200 * time.Millisecond)
	find()
	if !m.SettingsOpen.Peek() || m.Page.Peek() != model.PageProjects {
		t.Fatal("shortcut routed behind settings")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(200 * time.Millisecond)
	click("搜索或跳转")
	find()
	if m.Page.Peek() != model.PageProjects || !tt.HasText("立即整理") {
		t.Fatal("shortcut routed behind palette")
	}
	tt.Type("native")
	tt.Advance(80 * time.Millisecond)
	tt.Key(0, ui.KeyEnter)
	tt.Advance(200 * time.Millisecond)
	want("native")
	tt.Key(ui.Cmd, ui.Key1)
	tt.Advance(200 * time.Millisecond)
	want("memory-home")
	click("整理")
	find()
	want("unified")
	click("记忆")
	want("memory-home")
	tt.Resize(920, 600)
	tt.SetTitleBar(ui.TitleBar{Height: 32, Right: 138})
	click("会话")
	click("原生记忆")
	want("native")
	click("搜索或跳转")
	click("统一检索")
	want("unified")
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked: %v", u)
	}
}
