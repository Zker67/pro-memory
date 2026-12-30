// Package model is the state the window's pages share: the open pro-memory service, the page and
// the memory scope chosen, the project registry, the user's appearance preference, and a revision
// that moves whenever memory changed on disk (from this window, the CLI, a hook or a background sync).
package model

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

// Page is one of the pages, chosen by the tabs in the title bar; settings and the usage guide
// open as dialogs from the foot of each page's navigation.
type Page int

const (
	PageMemories Page = iota
	PageOrganize
	PageProjects
	PageHistory
)

// PageNames are the pages' titles, by Page.
var PageNames = []string{"记忆", "整理", "项目", "会话"}

// PageIcons are the pages' icons, by Page.
var PageIcons = []string{"Brain", "ListChecks", "FolderTree", "History"}

// Dialog tabs are shared by direct navigation and the settings view.
const (
	SettingsModels = iota
	SettingsServiceHooks
	SettingsSources
	SettingsFolders
	SettingsPolicy
	SettingsDoctor
)

// SearchRoute transfers a source filter and an optional stable identity.
// The destination must re-check it against the current workspace.
type SearchRoute struct {
	Source string
	Hit    app.SharedFindHit
}

// Target is where Navigate goes: a page, and what to show there. Empty fields leave the page's own
// choice as it is.
type Target struct {
	Page Page
	// View is a view of the page's navigation (memories: all, boot, recall, trash; organize: review,
	// batch, a finding kind, captures, jobs, log; projects: a role, a status or a realm).
	View string
	// Project filters by a project key or app.GlobalKey; AllProjects clears the filter.
	Project     string
	AllProjects bool
	// Item is the item to choose: a fact id, a document key (DocProfile, DocNotes+key, DocIndex+key),
	// a finding's fingerprint or a project key.
	Item string
	// Query fills the page's filter.
	Query string
	Find  *SearchRoute
	// Native opens an exact grant-bound item from the history workbench.
	// Its version must still match when the destination reads the body.
	Native *app.SharedNativeItem
	// MessageID narrows an exact authorized history reference in Item.
	MessageID  int64
	CharOffset int
	seq        int
}

// Document keys of the memories page.
const (
	DocProfile = "doc:profile"
	DocNotes   = "doc:notes:"
	DocIndex   = "doc:index:"
)

// Model is shared by the window's pages. Its signals are written on the main thread only.
type Model struct {
	Svc *app.Service

	Page  *ui.Signal[Page]
	Scope *ui.Signal[string] // the memory scope: app.GlobalKey or a project key
	Mode  *ui.Signal[string] // theme.ModeSystem, ModeLight or ModeDark

	Projects *ui.Signal[[]app.ProjectInfo]
	// Icons holds each project's own icon by key (WatchIcons keeps it).
	Icons         *ui.Signal[map[string]ui.ImageSource]
	GlobalActive  *ui.Signal[int64]
	Config        *ui.Signal[app.Config]
	SyncStatus    *ui.Signal[app.SyncStatus]
	ServiceStatus *ui.Signal[app.ServiceStatus]
	OpenAtLogin   *ui.Signal[bool]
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
	// Nav is the last place Navigate sent the window to; each page acts on the targets of its own page.
	Nav *ui.Signal[Target]
	// MemoryView identifies the visible memory tool. Unlike Nav it tracks local tab changes too.
	MemoryView     *ui.Signal[string]
	LibraryProject *ui.Signal[string] // active library owner, app.GlobalKey for global only
	// RecallOpen shows the recall preview.
	RecallOpen *ui.Signal[bool]
	// Pending is what waits for a decision (WatchPending keeps it).
	Pending *ui.Signal[Pending]
	// The settings and usage guide dialogs, opened from the foot of the rail.
	SettingsOpen *ui.Signal[bool]
	SettingsTab  *ui.Signal[int]
	// Each direct request has its own identity. nil means ordinary settings,
	// an empty host shows all sources, and an ID selects that client's editor.
	SourceSettings *ui.Signal[*string]
	HelpOpen       *ui.Signal[bool]

	// Platform hooks for open-at-login; main wires them to MyGo, tests can override them.
	CanOpenAtLoginFn func() bool
	// Preview builds can restrict original-file edits to generated fixtures.
	AllowNativeEditFn func(path string) bool
	GetOpenAtLoginFn  func() bool
	SetOpenAtLoginFn  func(bool) error

	prefsPath   string
	fingerprint string
	saved       prefs
	navSeq      int
	// refreshPending sweeps again now; WatchPending sets it.
	refreshPending func()
}

type prefs struct {
	// Resume stores target IDs by client and origin class, never paths or session IDs.
	Resume map[string]string `json:"resume,omitempty"`
	Mode   string            `json:"mode"`
	Scope  string            `json:"scope"`
	Page   int               `json:"page"`
	// Panes holds each workbench's navigation and list widths, by page key.
	Panes map[string][2]float32 `json:"panes,omitempty"`
	// Views holds each page's navigation choice (view and project filter), by page key.
	Views map[string][2]string `json:"views,omitempty"`
}

// New makes the model for svc, with preferences kept in prefsDir ("" keeps none).
func New(svc *app.Service, prefsDir string) *Model {
	m := &Model{
		Svc:            svc,
		Page:           ui.NewSignal(PageMemories),
		Scope:          ui.NewSignal(app.GlobalKey),
		Mode:           ui.NewSignal(theme.ModeSystem),
		Projects:       ui.NewSignalFunc[[]app.ProjectInfo](nil, nil),
		Icons:          ui.NewSignalFunc[map[string]ui.ImageSource](nil, nil),
		GlobalActive:   ui.NewSignal(int64(0)),
		Config:         ui.NewSignalFunc(svc.Config(), nil),
		SyncStatus:     ui.NewSignalFunc(app.SyncStatus{}, nil),
		ServiceStatus:  ui.NewSignalFunc(svc.ServiceStatus(), nil),
		OpenAtLogin:    ui.NewSignal(false),
		Revision:       ui.NewSignal(0),
		LoadErr:        ui.NewSignal(""),
		NotesDirty:     ui.NewSignal(false),
		SyncBusy:       ui.NewSignal(""),
		AddFactOpen:    ui.NewSignal(false),
		ScanOpen:       ui.NewSignal(false),
		SettingsOpen:   ui.NewSignal(false),
		SettingsTab:    ui.NewSignal(0),
		SourceSettings: ui.NewSignal[*string](nil),
		HelpOpen:       ui.NewSignal(false),
		Nav:            ui.NewSignalFunc(Target{}, nil),
		MemoryView:     ui.NewSignal(""),
		LibraryProject: ui.NewSignal(""),
		RecallOpen:     ui.NewSignal(false),
		Pending:        ui.NewSignalFunc(Pending{}, nil),
	}
	if prefsDir != "" {
		m.prefsPath = filepath.Join(prefsDir, "gui.json")
		if raw, err := os.ReadFile(m.prefsPath); err == nil {
			var p prefs
			if json.Unmarshal(raw, &p) == nil {
				m.saved = p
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
	p := m.saved
	p.Mode, p.Scope, p.Page = m.Mode.Peek(), m.Scope.Peek(), int(m.Page.Peek())
	m.saved = p
	raw, _ := json.MarshalIndent(p, "", "  ")
	_ = os.MkdirAll(filepath.Dir(m.prefsPath), 0o700)
	_ = os.WriteFile(m.prefsPath, raw, 0o600)
}

// Reload is synchronous for explicit actions. Poll-driven database refreshes
// collect the same snapshot off the UI thread and discard superseded reads.
func (m *Model) Reload() {
	m.publish(m.load(), m.stamp())
}

type stateSnapshot struct {
	projects          []app.ProjectInfo
	loadErr, countErr error
	active            int64
	cfg               app.Config
	status            app.SyncStatus
	service           app.ServiceStatus
}

func (m *Model) load() stateSnapshot {
	var snapshot stateSnapshot
	snapshot.projects, snapshot.loadErr = m.Svc.Projects()
	snapshot.active, snapshot.countErr = m.Svc.ActiveGlobalCount()
	cfg, err := m.Svc.ReloadConfig()
	snapshot.cfg = cfg
	if err == nil {
		snapshot.status, err = m.Svc.SyncStatus()
	}
	if err != nil {
		// History hides its contents while grants cannot be verified.
		// Preserve the last configuration for pending settings edits.
		snapshot.status = app.SyncStatus{LoadError: "读取采集与整理状态失败"}
	}
	snapshot.service = m.Svc.ServiceStatus()
	return snapshot
}

func (m *Model) publish(snapshot stateSnapshot, stamp string) {
	if snapshot.loadErr != nil {
		m.LoadErr.Set(snapshot.loadErr.Error())
	} else {
		m.LoadErr.Set("")
		m.Projects.Set(snapshot.projects)
	}
	if snapshot.countErr == nil {
		m.GlobalActive.Set(snapshot.active)
	}
	m.Config.Set(snapshot.cfg)
	m.SyncStatus.Set(snapshot.status)
	m.ServiceStatus.Set(snapshot.service)
	m.RefreshOpenAtLogin()
	m.fingerprint = stamp
	m.Revision.Update(func(n int) int { return n + 1 })
}

// CanOpenAtLogin reports whether this build can toggle login autostart.
func (m *Model) CanOpenAtLogin() bool {
	if m.CanOpenAtLoginFn != nil {
		return m.CanOpenAtLoginFn()
	}
	return false
}

// RefreshOpenAtLogin syncs the OpenAtLogin signal from the platform.
func (m *Model) RefreshOpenAtLogin() {
	if !m.CanOpenAtLogin() || m.GetOpenAtLoginFn == nil {
		m.OpenAtLogin.Set(false)
		return
	}
	m.OpenAtLogin.Set(m.GetOpenAtLoginFn())
}

// SetOpenAtLogin updates the platform login item and refreshes OpenAtLogin.
func (m *Model) SetOpenAtLogin(on bool) error {
	if !m.CanOpenAtLogin() || m.SetOpenAtLoginFn == nil {
		return os.ErrPermission
	}
	if err := m.SetOpenAtLoginFn(on); err != nil {
		m.RefreshOpenAtLogin()
		return err
	}
	m.RefreshOpenAtLogin()
	return nil
}

// OpenSettings opens the settings dialog on a specific tab index.
func (m *Model) OpenSettings(tab int) {
	if tab >= 0 {
		m.SettingsTab.Set(tab)
	}
	m.SettingsOpen.Set(true)
}

// OpenSourceSettings selects a transcript source without granting it access.
func (m *Model) OpenSourceSettings(host string) {
	m.SourceSettings.Set(&host)
	m.OpenSettings(SettingsSources)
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
		scope, rev, last := m.Scope.Peek(), m.Revision.Peek(), m.fingerprint
		notes := m.Svc.NotesPath(scope)
		retry := m.SyncStatus.Peek().LoadError != ""
		go func() {
			fp := m.Svc.Fingerprint() + app.FileStamp(notes)
			changed := fp != last || retry
			var next stateSnapshot
			if changed {
				next = m.load()
			}
			c.Post(func() {
				if changed && m.Revision.Peek() == rev && m.Scope.Peek() == scope {
					m.publish(next, fp)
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

// OpenScope shows a scope's memories: the memories page filtered by the project (or the global profile).
func (m *Model) OpenScope(key string) {
	m.Navigate(Target{Page: PageMemories, View: "all", Project: key})
}

// Navigate shows t's page and asks it to show what t names.
func (m *Model) Navigate(t Target) {
	m.navSeq++
	t.seq = m.navSeq
	m.Page.Set(t.Page)
	m.Nav.Set(t)
	m.SavePrefs()
}

// Panes keeps the workbench widths of the pages between launches.
func (m *Model) Panes() *kit.PaneStore {
	return &kit.PaneStore{
		Get: func(key string) ([2]float32, bool) { v, ok := m.saved.Panes[key]; return v, ok },
		Set: func(key string, v [2]float32) {
			if m.saved.Panes == nil {
				m.saved.Panes = map[string][2]float32{}
			}
			m.saved.Panes[key] = v
			m.SavePrefs()
		},
	}
}

// SavedView is a page's last navigation choice: its view and project filter.
func (m *Model) SavedView(page string) (view, project string) {
	v := m.saved.Views[page]
	return v[0], v[1]
}

// SaveView keeps a page's navigation choice for the next launch.
func (m *Model) SaveView(page, view, project string) {
	if m.saved.Views == nil {
		m.saved.Views = map[string][2]string{}
	}
	m.saved.Views[page] = [2]string{view, project}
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

// SyncBlocked permits a foreground sync to preempt an idle background waiter.
func (m *Model) SyncBlocked() bool {
	return m.SyncBusy.Get() != "" || (m.SyncStatus.Get().Running && m.ServiceStatus.Get().BackgroundState != "waiting")
}

// StartSync gives every workbench entry point the same completion feedback.
func (m *Model) StartSync(c *ui.Context, retry bool) {
	if m.SyncBlocked() || (retry && m.SyncStatus.Peek().RetryableJobs() == 0) {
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
		out, err := m.Svc.RunSyncReport(ctx, retry)
		c.Post(func() {
			cancel()
			m.SyncCancel = nil
			m.SyncBusy.Set("")
			m.Reload()
			cfg := m.Config.Peek()
			switch {
			case err != nil:
				kit.Fail(c, "整理没有完成", fmt.Errorf("%s", HumanError(err)))
			case out.FailedBatches > 0:
				kit.Note(c, "部分批次未完成", fmt.Sprintf("%d 个批次需要检查，请查看整理日志。", out.FailedBatches))
			case out.Warning && len(cfg.Collector.ActiveRoots()) == 0:
				kit.Note(c, "本次未采集新会话", "请在「设置 › 对话来源」选择会话目录并保存。")
			case out.Warning && len(cfg.Collector.ExtractRoots()) == 0:
				kit.Note(c, "尚未启用会话提炼", "可在「设置 › 对话来源」为指定客户端开启「参与提炼」。")
			case out.Warning:
				kit.Note(c, "整理结束，仍有警告", "请在健康诊断中检查会话来源。")
			default:
				kit.Done(c, "整理完成")
			}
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
