// Package model is the state the window's pages share: the open pro-memory service, the page and
// the memory scope chosen, the project registry, the user's appearance preference, and a revision
// that moves whenever memory changed on disk (from this window, the CLI, a hook or a background sync).
package model

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

// Page is one of the three views; settings and the usage guide open as dialogs.
type Page int

const (
	PageMemories Page = iota
	PageTidy
	PageProjects
)

// PageNames are the pages' titles, by Page.
var PageNames = []string{"记忆", "体检与整理", "项目"}

// PageIcons are the pages' icons, by Page.
var PageIcons = []string{"BookOpenText", "Stethoscope", "FolderTree"}

// Model is shared by the window's pages. Its signals are written on the main thread only.
type Model struct {
	Svc *app.Service

	Page  *ui.Signal[Page]
	Scope *ui.Signal[string] // the memory scope: app.GlobalKey or a project key
	Mode  *ui.Signal[string] // theme.ModeSystem, ModeLight or ModeDark

	Projects     *ui.Signal[[]app.ProjectInfo]
	GlobalActive *ui.Signal[int64]
	Config       *ui.Signal[app.Config]
	SyncStatus   *ui.Signal[app.SyncStatus]
	// Revision moves whenever memory changed on disk; pages reload what they show as it does.
	Revision *ui.Signal[int]
	LoadErr  *ui.Signal[string]

	// NotesDirty tells that the notes editor holds unsaved changes.
	NotesDirty *ui.Signal[bool]
	// SyncBusy is set while this window runs a sync; SyncCancel stops it.
	SyncBusy   *ui.Signal[string] // "", "sync" or "retry"
	SyncCancel context.CancelFunc

	// Requests the command palette sends to pages.
	AddFactOpen *ui.Signal[bool]
	ScanOpen    *ui.Signal[bool]
	// The settings and usage guide dialogs, opened from the foot of the rail.
	SettingsOpen *ui.Signal[bool]
	HelpOpen     *ui.Signal[bool]

	prefsPath   string
	fingerprint string
}

type prefs struct {
	Mode  string `json:"mode"`
	Scope string `json:"scope"`
	Page  int    `json:"page"`
}

// New makes the model for svc, with preferences kept in prefsDir ("" keeps none).
func New(svc *app.Service, prefsDir string) *Model {
	m := &Model{
		Svc:          svc,
		Page:         ui.NewSignal(PageMemories),
		Scope:        ui.NewSignal(app.GlobalKey),
		Mode:         ui.NewSignal(theme.ModeSystem),
		Projects:     ui.NewSignalFunc[[]app.ProjectInfo](nil, nil),
		GlobalActive: ui.NewSignal(int64(0)),
		Config:       ui.NewSignalFunc(svc.Config(), nil),
		SyncStatus:   ui.NewSignalFunc(app.SyncStatus{}, nil),
		Revision:     ui.NewSignal(0),
		LoadErr:      ui.NewSignal(""),
		NotesDirty:   ui.NewSignal(false),
		SyncBusy:     ui.NewSignal(""),
		AddFactOpen:  ui.NewSignal(false),
		ScanOpen:     ui.NewSignal(false),
		SettingsOpen: ui.NewSignal(false),
		HelpOpen:     ui.NewSignal(false),
	}
	if prefsDir != "" {
		m.prefsPath = filepath.Join(prefsDir, "gui.json")
		if raw, err := os.ReadFile(m.prefsPath); err == nil {
			var p prefs
			if json.Unmarshal(raw, &p) == nil {
				if p.Mode == theme.ModeLight || p.Mode == theme.ModeDark {
					m.Mode.Set(p.Mode)
				}
				if p.Scope != "" {
					m.Scope.Set(p.Scope)
				}
				if p.Page >= 0 && p.Page < len(PageNames) {
					m.Page.Set(Page(p.Page))
				}
			}
		}
	}
	m.Reload()
	if !m.HasScope(m.Scope.Peek()) {
		m.Scope.Set(app.GlobalKey)
	}
	return m
}

// SavePrefs keeps the appearance, page and scope for the next launch.
func (m *Model) SavePrefs() {
	if m.prefsPath == "" {
		return
	}
	raw, _ := json.MarshalIndent(prefs{Mode: m.Mode.Peek(), Scope: m.Scope.Peek(), Page: int(m.Page.Peek())}, "", "  ")
	_ = os.MkdirAll(filepath.Dir(m.prefsPath), 0o700)
	_ = os.WriteFile(m.prefsPath, raw, 0o600)
}

// Reload reads the registry, counts, config and sync status again and moves the revision.
func (m *Model) Reload() {
	projects, err := m.Svc.Projects()
	if err != nil {
		m.LoadErr.Set(err.Error())
	} else {
		m.LoadErr.Set("")
		m.Projects.Set(projects)
	}
	if st, err := m.Svc.Stats(""); err == nil {
		m.GlobalActive.Set(st.GlobalActive)
	}
	if cfg, err := m.Svc.ReloadConfig(); err == nil {
		m.Config.Set(cfg)
	}
	if ss, err := m.Svc.SyncStatus(); err == nil {
		m.SyncStatus.Set(ss)
	}
	m.fingerprint = m.stamp()
	m.Revision.Update(func(n int) int { return n + 1 })
}

func (m *Model) stamp() string {
	return m.Svc.Fingerprint() + app.FileStamp(m.Svc.NotesPath(m.Scope.Peek()))
}

// Watch polls the disk every second and reloads when memory changed outside the window's view.
func (m *Model) Watch(c *ui.Context) {
	var tick func()
	tick = func() {
		// The fingerprint queries the database, which may be busy with a background read: take it off the
		// main thread and compare on it.
		notes := m.Svc.NotesPath(m.Scope.Peek())
		go func() {
			fp := m.Svc.Fingerprint() + app.FileStamp(notes)
			c.Post(func() {
				if fp != m.fingerprint {
					m.Reload()
				}
				c.After(time.Second, tick)
			})
		}()
	}
	c.After(time.Second, tick)
}

// HasScope tells whether key is the global profile or a registered project.
func (m *Model) HasScope(key string) bool {
	if key == app.GlobalKey {
		return true
	}
	return slices.ContainsFunc(m.Projects.Peek(), func(p app.ProjectInfo) bool { return p.Key == key })
}

// Project returns the registered project key.
func (m *Model) Project(key string) (app.ProjectInfo, bool) {
	for _, p := range m.Projects.Peek() {
		if p.Key == key {
			return p, true
		}
	}
	return app.ProjectInfo{}, false
}

// ScopeName is how a scope is shown.
func (m *Model) ScopeName(key string) string {
	if key == app.GlobalKey {
		return "全局档案"
	}
	if p, ok := m.Project(key); ok {
		return p.Name
	}
	return key
}

// OpenScope shows a scope on the memories page.
func (m *Model) OpenScope(key string) {
	m.Scope.Set(key)
	m.Page.Set(PageMemories)
	m.SavePrefs()
}

// Realms lists the realms in use, sorted.
func (m *Model) Realms() []string {
	var out []string
	for _, p := range m.Projects.Get() {
		if p.Realm != "" && !slices.Contains(out, p.Realm) {
			out = append(out, p.Realm)
		}
	}
	slices.Sort(out)
	return out
}

// StartSync runs `pro-memory sync` (retry resumes paused batches) in the background and reports
// through done on the main thread.
func (m *Model) StartSync(c *ui.Context, retry bool, done func(out string, err error)) {
	if m.SyncBusy.Peek() != "" {
		return
	}
	kind := "sync"
	if retry {
		kind = "retry"
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.SyncCancel = cancel
	m.SyncBusy.Set(kind)
	go func() {
		out, err := m.Svc.RunSync(ctx, retry)
		c.Post(func() {
			cancel()
			m.SyncCancel = nil
			m.SyncBusy.Set("")
			m.Reload()
			done(out, err)
		})
	}()
}

// HumanError turns an engine error into a short Chinese sentence where one is known.
func HumanError(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "CLI not found"):
		return "找不到 pro-memory 命令行程序：请把 pro-memory 放在本程序旁边或加入 PATH"
	case strings.Contains(msg, "missing API key"), strings.Contains(msg, "API key is not set"):
		return "还没有配置模型密钥"
	case strings.Contains(msg, "llm.provider is disabled"):
		return "整理模型已关闭"
	case strings.Contains(msg, "llm.model is not configured"):
		return "还没有填写整理模型名称"
	case strings.Contains(msg, "context deadline exceeded"):
		return "请求超时"
	case strings.Contains(msg, "context canceled"):
		return "已取消"
	}
	return msg
}
