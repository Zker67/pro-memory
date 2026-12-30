package history_test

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
	"github.com/Zker67/pro-memory/pkg/app"
	"github.com/egoist/mygo/ui"
)

// Exercise the real tab strip and palette, including the first lazy mount.
// A standalone history view cannot detect title-bar or shortcut collisions.
func TestHistoryFromWorkbench(t *testing.T) {
	f := sample(t)
	tt := ui.NewTester(func() { shell.View(f.Model) }, 1400, 860)
	defer tt.Close()
	tt.Key(ui.Cmd, ui.Key4)
	uitest.Settle(tt)
	if f.Model.Page.Peek() != model.PageHistory {
		t.Fatal("Ctrl+4 did not select history")
	}
	check(t, tt, "全部客户端", "3 个会话")
	save := func(name string) {
		if dir := os.Getenv("PRO_MEMORY_HISTORY_PREVIEW"); dir != "" {
			file, err := os.Create(filepath.Join(dir, name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			if err := png.Encode(file, tt.Image()); err != nil {
				t.Fatal(err)
			}
		}
	}
	save("workbench")
	click(t, tt, "查看支持的客户端")
	check(t, tt, "未接入", "搜索其他客户端")
	save("workbench-clients")
	click(t, tt, "查看支持的客户端")
	tt.Key(ui.Cmd, ui.Key1)
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Advance(180 * time.Millisecond)
	tt.Type("export.go")
	uitest.Settle(tt)
	if err := tt.Click("在会话原文中查找「export.go」"); err != nil {
		t.Fatal(err)
	}
	uitest.Settle(tt)
	check(t, tt, "命中 2 条")
	f.Model.Mode.Set(theme.ModeDark)
	tt.Resize(920, 600)
	uitest.Settle(tt)
	tabs, ok := tt.Find("会话")
	search, found := tt.Find("搜索或跳转")
	if !ok || !found || tabs.X+tabs.W > search.X || search.X+search.W > 920 {
		t.Fatalf("overlapping title bar: tab=%+v search=%+v", tabs, search)
	}
	save("workbench-small")
	click(t, tt, fmt.Sprintf("已接入 2 / %d", len(app.Sources())))
	save("workbench-small-clients")
	if err := tt.Focus("搜索其他客户端"); err != nil {
		t.Fatal(err)
	}
	tt.Type("hermes")
	uitest.Settle(tt)
	click(t, tt, "Hermes")
	if err := tt.Focus("对话来源：Hermes"); err != nil {
		t.Fatalf("target source editor did not open: %v, %q", err, tt.Texts())
	}
	if f.Svc.Config().Collector.Roots["hermes"] != "" {
		t.Fatal("opening source settings must never grant directory access")
	}
	save("workbench-source")
	if x := tt.Untracked(); len(x) != 0 {
		t.Error(x)
	}
	if x := tt.StaticEffects(); len(x) != 0 {
		t.Error(x)
	}
}

func TestLegacyCollectionFirstOpen(t *testing.T) {
	for _, mode := range []string{"auto", "wake"} {
		t.Run(mode, func(t *testing.T) {
			f := uitest.New(t)
			path := filepath.Join(f.Root, "home", "config.json")
			raw := fmt.Sprintf(`{"collector":{"mode":"%s"}}`, mode)
			if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			f.Model.Reload()
			cfg := f.Model.Config.Peek()
			if cfg.Collector.LegacyMode != mode || cfg.Collector.History {
				t.Fatal("legacy collector fixture did not load")
			}
			f.Model.Page.Set(model.PageHistory)
			tt := ui.NewTester(func() { shell.View(f.Model) }, 920, 600)
			defer tt.Close()
			uitest.Settle(tt)
			check(t, tt, "还没有启用对话来源", "切换到本机会话采集", cfg.Collector.MigrationHint())
			capture := func(name string) {
				t.Helper()
				if dir := os.Getenv("PRO_MEMORY_HISTORY_PREVIEW"); dir != "" && mode == "auto" {
					file, err := os.Create(filepath.Join(dir, name+".png"))
					if err != nil {
						t.Fatal(err)
					}
					defer file.Close()
					if err := png.Encode(file, tt.Image()); err != nil {
						t.Fatal(err)
					}
				}
			}
			capture("migration-history")
			click(t, tt, "设置对话来源")
			check(t, tt, "也提炼近期历史")
			if !tt.HasText("切换后至启用前") || !tt.HasText("切换前的会话仅供查看") {
				t.Fatal("missing migration window")
			}
			capture("migration-settings")
			click(t, tt, "对话来源：也提炼近期历史")
			if !tt.HasText("发送给整理模型") || !tt.HasText("已记录旧库切换时间时") {
				t.Fatal("missing model or cutoff notice")
			}
			click(t, tt, "还原")
			if tt.HasText("发送给整理模型") {
				t.Fatal("discarded setting remained active")
			}
			cfg = f.Svc.Config()
			if cfg.Collector.History || len(cfg.Collector.ActiveRoots()) != 0 {
				t.Fatal("opening settings or editing a draft activated sources")
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != raw {
				t.Fatal("opening migration settings rewrote the original config")
			}
		})
	}
}
