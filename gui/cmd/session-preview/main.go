// Command session-preview opens an isolated workbench, never the installed
// profile. The default mode uses synthetic client stores exclusively.
package main

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"

	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/shell"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

var mode = "sample"

type obj = map[string]any

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func openPreview(root string, sample bool) *app.Service {
	home := filepath.Join(root, "store")
	check(os.Mkdir(home, 0700))
	roots := map[string]string{}
	if sample {
		roots = writeSamples(root)
	}
	cfg := obj{"service": obj{"enabled": true}, "collector": obj{"mode": "native", "roots": roots, "history": false}, "llm": obj{"provider": "none"}, "sync": obj{"auto_trigger": false}, "recall": obj{"mode": "local"}}
	data, err := json.Marshal(cfg)
	check(err)
	check(os.WriteFile(filepath.Join(home, "config.json"), data, 0600))
	svc, err := app.Open(app.Options{Home: home, LocalDiscovery: !sample, HooksHome: filepath.Join(root, "isolated-hooks"), CLIPath: filepath.Join(root, "disabled-cli.exe")})
	check(err)
	if sample {
		_, err = svc.ScanProjects(app.ScanRequest{Root: filepath.Join(root, "workspace"), Depth: 1, MarkHub: true, Realm: "personal"})
		check(err)
		projects, err := svc.Projects()
		check(err)
		for _, p := range projects {
			if p.Name == "alpha" {
				_, err = svc.AddFact(p.Key, "decision", "export", "导出文件保留 UTC 时间戳，仅在界面上转换到本地时区。")
				check(err)
			}
		}
		for _, spec := range app.Sources() {
			check(svc.RescanSource(context.Background(), spec.ID))
		}
		seedMemoryPreview(root, svc)
		// Exercise the same local bookmark operation as the real reader.
		ctx := context.Background()
		page, err := svc.History(ctx, app.HistoryFilter{Host: "codex"})
		check(err)
		for _, row := range page.Threads {
			if row.Session == "studio" {
				check(svc.SetHistoryFlags(ctx, row, true, true))
			}
		}
	}
	return svc
}

func previewAllowsEdit(sample bool, root, path string) bool {
	if !sample {
		return false
	}
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel) && rel != "."
}

func main() {
	sample := mode != "local"
	title := "Pro Memory · 原生记忆与会话示例"
	if !sample {
		title = "Pro Memory · 本机隔离预览"
	}
	root, err := os.MkdirTemp("", "Pro-Memory-Preview-")
	check(err)
	check(os.Chdir(root))
	check(os.Setenv("PRO_MEMORY_HOME", filepath.Join(root, "store")))
	if sample {
		for _, key := range []string{"USERPROFILE", "HOME", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_DATA_HOME"} {
			check(os.Setenv(key, root))
		}
		for _, key := range []string{"CODEX_HOME", "CLAUDE_CONFIG_DIR", "GEMINI_CLI_HOME", "HERMES_HOME", "OPENCLAW_STATE_DIR", "KIMI_CODE_HOME", "WORKBUDDY_CONFIG_DIR", "CODEBUDDY_CONFIG_DIR", "QODER_CONFIG_DIR", "ZCODE_STORAGE_DIR", "MIMOCODE_HOME", "OPENCODE_DB", "KILO_DB"} {
			check(os.Unsetenv(key))
		}
	}
	mygo.App.SetName(title)
	svc := openPreview(root, sample)
	defer svc.Close()
	if !sample {
		stop := svc.StartNativeWatch()
		defer stop()
	}
	m := model.New(svc, filepath.Join(root, "prefs"))
	m.Page.Set(model.PageHistory)
	if sample {
		// Start in the workspace containing the synthetic conversations and native memory.
		alpha, err := svc.Shared(filepath.Join(root, "workspace", "alpha"))
		check(err)
		m.Scope.Set(alpha.ProjectKey())
		m.Navigate(model.Target{Page: model.PageMemories, View: "native", Project: alpha.ProjectKey()})
	} else {
		m.OpenSourceSettings("")
	}
	m.CanOpenAtLoginFn = func() bool { return false }
	m.AllowNativeEditFn = func(path string) bool { return previewAllowsEdit(sample, root, path) }
	shell.SetAppearance = func(mode string) {
		switch mode {
		case theme.ModeLight:
			mygo.Theme.SetSource(mygo.ThemeLight)
		case theme.ModeDark:
			mygo.Theme.SetSource(mygo.ThemeDark)
		default:
			mygo.Theme.SetSource(mygo.ThemeSystem)
		}
	}
	shell.SetAppearance(m.Mode.Peek())

	background := "#f3f0e8"
	if m.Mode.Peek() == "dark" {
		background = "#121110"
	}

	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{Title: title, Width: 1320, Height: 820, MinWidth: 920, MinHeight: 600, TitleBarStyle: mygo.TitleBarHidden, TitleBarHeight: shell.TitleBarHeight, BackgroundColor: background, Content: ui.View(func() { shell.View(m) })})
		win.OnClose(func(e *mygo.CloseEvent) { mygo.App.Quit() })
	})
	check(mygo.App.Run())
}
