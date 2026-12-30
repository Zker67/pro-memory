package settings

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/gui/uitest"
	"github.com/Zker67/pro-memory/pkg/app"
)

func TestFolderRulesDraft(t *testing.T) {
	f := uitest.New(t)
	tt := mount(t, f)
	t.Cleanup(tt.Close)
	path := filepath.Join(f.Root, "Games")
	original := pickWorkDir
	pickWorkDir = func() (string, error) { return path, nil }
	t.Cleanup(func() { pickWorkDir = original })
	clickOK(t, tt, "排除目录")
	clickOK(t, tt, "添加目录")
	if !tt.HasText("待保存") || len(f.Svc.FolderRules()) != 0 {
		t.Fatal("picker should only create a draft")
	}
	clickOK(t, tt, "对话来源")
	clickOK(t, tt, "排除目录")
	clickOK(t, tt, "保存设置")
	want := []app.FolderRule{{Path: path, Mode: "history", Recursive: true}}
	if got := f.Svc.FolderRules(); !slices.Equal(got, want) {
		t.Fatalf("default rule = %+v", got)
	}
	clickOK(t, tt, "包含子目录 "+path)
	clickOK(t, tt, "目录模式 "+path)
	clickOK(t, tt, "完全关闭")
	clickOK(t, tt, "保存设置")
	want[0].Mode, want[0].Recursive = "off", false
	if got := f.Svc.FolderRules(); !slices.Equal(got, want) {
		t.Fatalf("edited rule = %+v", got)
	}
	clickOK(t, tt, "移除规则 "+path)
	clickOK(t, tt, "还原")
	clickOK(t, tt, "移除规则 "+path)
	clickOK(t, tt, "保存设置")
	if len(f.Svc.FolderRules()) != 0 {
		t.Fatal("rule not removed")
	}
	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatalf("reactive UI issues: %v %v", tt.Untracked(), tt.StaticEffects())
	}
}

func TestFolderExceptionInSmallDialog(t *testing.T) {
	f := uitest.New(t)
	parent := filepath.Join(f.Root, "Games")
	child := filepath.Join(parent, "Tools")
	if err := f.Svc.SetFolderRules([]app.FolderRule{{Path: parent, Mode: "off", Recursive: true}}); err != nil {
		t.Fatal(err)
	}
	original := pickWorkDir
	pickWorkDir = func() (string, error) { return child, nil }
	t.Cleanup(func() { pickWorkDir = original })
	f.Model.SettingsOpen.Set(true)
	f.Model.SettingsTab.Set(TabFolders)
	tt := ui.NewTester(func() {
		theme.Apply(ui.Current(), theme.ModeSystem)
		kit.Install(ui.Current())
		Dialog(f.Model)
	}, 920, 600)
	t.Cleanup(tt.Close)
	uitest.Settle(tt)
	clickOK(t, tt, "添加目录")
	clickOK(t, tt, "目录模式 "+child)
	clickOK(t, tt, "正常使用")
	for _, label := range []string{"目录模式 " + child, "包含子目录 " + parent, "移除规则 " + parent, "保存设置"} {
		r, ok := tt.Find(label)
		if !ok || r.X < 24 || r.X+r.W > 896 || r.Y < 24 || r.Y+r.H > 576 || r.W < 24 {
			t.Fatalf("%s outside the small dialog: %+v", label, r)
		}
	}
	clickOK(t, tt, "保存设置")
	cfg := f.Svc.Config()
	if cfg.FolderMode(filepath.Join(child, "sub")) != "normal" || cfg.FolderMode(filepath.Join(parent, "Game")) != "off" {
		t.Fatalf("unexpected overrides: %+v", cfg.FolderRules)
	}
}
