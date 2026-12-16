// Command pro-memory-gui is Pro Memory's desktop workbench: a native window (MyGo's package ui, drawn
// on the GPU, no web view) over the same local engine the pro-memory CLI runs (pkg/app).
package main

import (
	"log"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/shell"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

func main() {
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	svc, err := app.Open(app.Options{})
	if err != nil {
		log.Fatalf("open pro-memory: %v", err)
	}
	defer svc.Close()
	prefsDir := ""
	if dir, err := os.UserConfigDir(); err == nil {
		prefsDir = filepath.Join(dir, "Pro Memory")
	}
	m := model.New(svc, prefsDir)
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
	var win *mygo.Window
	mygo.App.OnSecondInstance(func([]string, string) {
		if win != nil {
			win.Show()
			win.Restore()
			win.Focus()
		}
	})
	mygo.App.WhenReady(func() {
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:           "Pro Memory",
			Width:           1160,
			Height:          760,
			MinWidth:        920,
			MinHeight:       600,
			StateKey:        "main",
			TitleBarStyle:   mygo.TitleBarHidden,
			TitleBarHeight:  shell.TitleBarHeight,
			BackgroundColor: background,
			Content:         ui.View(func() { shell.View(m) }),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Println(err)
	}
}
