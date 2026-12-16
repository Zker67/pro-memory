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
	tt := ui.NewTester(func() { View(m) }, 1160, 760)
	tt.Advance(100 * time.Millisecond)
	for _, want := range []string{"Pro Memory", "记忆", "体检与整理", "项目", "设置", "全局档案", "alpha", "beta"} {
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
	if !tt.HasText("打开设置") || !tt.HasText("前往项目") {
		t.Fatalf("palette shows commands: %q", tt.Texts())
	}
	tt.Type("beta")
	tt.Advance(50 * time.Millisecond)
	tt.Key(0, ui.KeyEnter)
	tt.Advance(200 * time.Millisecond)
	if m.Scope.Peek() != f.Beta.Key || m.Page.Peek() != model.PageMemories {
		t.Fatalf("palette opens a project: scope=%s page=%d", m.Scope.Peek(), m.Page.Peek())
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
	tt.Resize(920, 600)
	tt.Advance(100 * time.Millisecond)
	if r, ok := tt.Find("体检与整理"); !ok || r.W > 60 {
		t.Fatalf("the rail narrows to icons at the minimum width: %+v %v", r, ok)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("signals read once in views: %v", u)
	}
}
