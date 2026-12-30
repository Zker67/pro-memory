// Command pro-memory-gui is Pro Memory's desktop workbench: a native window (MyGo's package ui, drawn
// on the GPU, no web view) over the same local engine the pro-memory CLI runs (pkg/app).
package main

import (
	_ "embed"
	"log"
	"os"
	"path/filepath"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/shell"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

//go:embed resources/icon.png
var trayIcon []byte

func main() {
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	svc, err := app.Open(app.Options{})
	if err != nil {
		log.Fatalf("open pro-memory: %v", err)
	}
	defer svc.Close()
	stopWatch := svc.StartNativeWatch()
	defer stopWatch()
	prefsDir := ""
	if dir, err := os.UserConfigDir(); err == nil {
		prefsDir = filepath.Join(dir, "Pro Memory")
	}
	m := model.New(svc, prefsDir)
	m.CanOpenAtLoginFn = func() bool { return !mygo.IsDev() }
	m.GetOpenAtLoginFn = func() bool { return mygo.App.OpenAtLogin() }
	m.SetOpenAtLoginFn = func(on bool) error { return mygo.App.SetOpenAtLogin(on) }
	m.RefreshOpenAtLogin()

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
	var quitting atomic.Bool
	showMain := func() {
		if win == nil {
			return
		}
		win.Show()
		if win.IsMinimized() {
			win.Restore()
		}
		win.Focus()
	}
	quitApp := func() {
		quitting.Store(true)
		mygo.App.Quit()
	}
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		quitting.Store(true)
	})
	mygo.App.OnSecondInstance(func([]string, string) {
		showMain()
	})
	mygo.App.WhenReady(func() {
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:           "Pro Memory",
			Width:           1160,
			Height:          760,
			MinWidth:        920,
			MinHeight:       600,
			Hidden:          mygo.App.WasOpenedAtLogin(),
			StateKey:        "main",
			TitleBarStyle:   mygo.TitleBarHidden,
			TitleBarHeight:  shell.TitleBarHeight,
			BackgroundColor: background,
			Content:         ui.View(func() { shell.View(m) }),
		})
		win.OnClose(func(e *mygo.CloseEvent) {
			if !quitting.Load() {
				e.PreventDefault()
				win.Hide()
			}
		})
		makeTray(m, showMain, quitApp)
	})
	if err := mygo.App.Run(); err != nil {
		log.Println(err)
	}
}

func makeTray(m *model.Model, showMain, quitApp func()) {
	tray, err := mygo.NewTray(mygo.TrayOptions{Icon: trayIcon, ToolTip: "Pro Memory"})
	if err != nil {
		log.Println("tray:", err)
		return
	}
	tray.OnClick(showMain)
	tray.OnRightClick(func() {
		st := m.Svc.ServiceStatus()
		svcLabel := "关闭记忆服务"
		if !st.Enabled {
			svcLabel = "启动记忆服务"
		}
		items := []*mygo.MenuItem{
			{Label: "打开 Pro Memory", Click: func(*mygo.MenuItem, *mygo.Window) { showMain() }},
			mygo.Separator(),
			{Label: svcLabel, Click: func(*mygo.MenuItem, *mygo.Window) {
				next := !st.Enabled
				if _, err := m.Svc.SetServiceEnabled(next); err != nil {
					log.Println("set service enabled:", err)
					return
				}
				m.Reload()
			}},
		}
		if m.CanOpenAtLogin() {
			loginOn := m.GetOpenAtLoginFn()
			items = append(items, &mygo.MenuItem{
				Label:   "开机自动启动",
				Type:    mygo.MenuItemCheckbox,
				Checked: loginOn,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if err := m.SetOpenAtLogin(!loginOn); err != nil {
						log.Println("set open at login:", err)
					}
				},
			})
		}
		items = append(items,
			mygo.Separator(),
			&mygo.MenuItem{Label: "退出", Click: func(*mygo.MenuItem, *mygo.Window) { quitApp() }},
		)
		tray.SetMenu(mygo.NewMenu(items))
		tray.PopUpMenu()
		tray.SetMenu(nil)
	})
}
