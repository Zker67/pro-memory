package shell

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/icons"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/uitest"
)

func TestPaletteSourceIcons(t *testing.T) {
	seen := map[string]bool{}
	for _, tab := range paletteTypes {
		name := sourceIcon(tab.key)
		if !icons.Has(name) || seen[name] {
			t.Fatalf("%s needs a distinct bundled icon, got %q", tab.label, name)
		}
		seen[name] = true
	}
}

func TestPaletteFilterCycleAndReset(t *testing.T) {
	f := uitest.New(t)
	tt := ui.NewTester(func() { View(f.Model) }, 920, 600)
	defer tt.Close()
	uitest.Settle(tt)
	open := func() { tt.Key(ui.Cmd, ui.KeyK); tt.Advance(200 * time.Millisecond) }
	check := func(label string) {
		t.Helper()
		tt.Advance(40 * time.Millisecond)
		if !tt.Checked("筛选："+label) || !tt.Focused("搜索") {
			t.Fatalf("expected %s and focused search, got %q", label, tt.Texts())
		}
	}
	open()
	check("全部")
	tt.Type("SQLite")
	for _, label := range []string{"记忆", "原生记忆", "历史会话", "项目", "命令", "全部"} {
		tt.Key(0, ui.KeyTab)
		check(label)
	}
	if !tt.HasExactText("统一检索「SQLite」") {
		t.Fatal("lost query when cycling filters")
	}
	tt.Key(ui.Shift, ui.KeyTab)
	check("命令")
	tt.Key(ui.Shift, ui.KeyTab)
	check("项目")
	if err := tt.Click("筛选：记忆"); err != nil {
		t.Fatal(err)
	}
	check("记忆")
	tt.Key(0, ui.KeyEscape)
	tt.Advance(200 * time.Millisecond)
	open()
	check("全部")
	if tt.HasExactText("统一检索「SQLite」") {
		t.Fatal("palette should clear the previous query")
	}
	tt.Type("#beta")
	check("项目")
	tt.Key(0, ui.KeyEnter)
	uitest.Settle(tt)
	if f.Model.Page.Peek() != model.PageProjects || f.Model.Nav.Peek().Item != f.Beta.Key {
		t.Fatal("project shortcut failed")
	}
	open()
	tt.Type(">recall")
	check("命令")
	tt.Key(0, ui.KeyEnter)
	uitest.Settle(tt)
	if !f.Model.RecallOpen.Peek() {
		t.Fatal("command shortcut failed")
	}
	tt.Key(0, ui.KeyEscape)
	uitest.Settle(tt)
	if left := tt.Untracked(); len(left) > 0 {
		t.Error(left)
	}
}

func TestPaletteEnterPreservesSource(t *testing.T) {
	f := uitest.New(t)
	m := f.Model
	tt := ui.NewTester(func() { View(m) }, 1200, 740)
	defer tt.Close()
	uitest.Settle(tt)
	m.Navigate(model.Target{Page: model.PageMemories, View: "native", Project: f.Alpha.Key})
	uitest.Settle(tt)
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Advance(200 * time.Millisecond)
	tt.Type("SQLite")
	tt.Key(0, ui.KeyTab)
	for range 30 {
		uitest.Settle(tt)
		if tt.HasExactText("生效事实 · alpha") {
			break
		}
	}
	if !tt.HasExactText("生效事实 · alpha") {
		t.Fatalf("missing project fact %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	uitest.Settle(tt)
	nav := m.Nav.Peek()
	if nav.Find == nil || nav.Find.Source != "memory" || nav.Find.Hit.Source != "" || nav.Project != f.Alpha.Key || nav.Query != "SQLite" {
		t.Fatalf("expected full search with current project, source and query: %+v", nav)
	}
	for range 24 {
		uitest.Settle(tt)
		if tt.HasExactText("记忆") && tt.HasText("生效事实 · alpha") && tt.HasText("alpha 使用 SQLite WAL 模式") {
			return
		}
	}
	t.Fatalf("missing filtered result %q", tt.Texts())
}

func TestPaletteOpensSourceSettings(t *testing.T) {
	f := uitest.New(t)
	tt := ui.NewTester(func() { View(f.Model) }, 920, 600)
	defer tt.Close()
	uitest.Settle(tt)
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Advance(200 * time.Millisecond)
	tt.Type(">设置对话来源")
	uitest.Settle(tt)
	tt.Key(0, ui.KeyEnter)
	uitest.Settle(tt)
	if !f.Model.SettingsOpen.Peek() || f.Model.SettingsTab.Peek() != model.SettingsSources || !tt.HasText("查找本机来源") || len(f.Svc.Config().Collector.ActiveRoots()) != 0 {
		t.Fatal("palette did not open the source settings without activating a source")
	}
}
