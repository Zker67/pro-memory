package settings

import (
	"context"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/gui/uitest"
	"github.com/Zker67/pro-memory/pkg/app"
)

func sourceDialog(t *testing.T, f *uitest.Fixture, w, h float32) *ui.Tester {
	t.Helper()
	f.Model.SettingsOpen.Set(true)
	f.Model.SettingsTab.Set(TabSources)
	tt := ui.NewTester(func() {
		theme.Apply(ui.Current(), theme.ModeSystem)
		kit.Install(ui.Current())
		Dialog(f.Model)
	}, w, h)
	t.Cleanup(tt.Close)
	uitest.Settle(tt)
	return tt
}

func expectSourceText(t *testing.T, tt *ui.Tester, want string) {
	t.Helper()
	for i := 0; i < 20 && !tt.HasText(want); i++ {
		uitest.Settle(tt)
	}
	if !tt.HasText(want) {
		t.Fatalf("missing %q in %q", want, tt.Texts())
	}
}

func TestSourceFilterRetainsDraftInSmallDialog(t *testing.T) {
	f := uitest.New(t)
	tt := sourceDialog(t, f, 920, 600)
	tt.SetDark(true)
	tt.SetScale(1.5)
	root := filepath.Join(f.Root, strings.Repeat("长路径", 20), "hermes")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	old := pickSourceDir
	pickSourceDir = func(host string) (string, error) {
		if host != "Hermes" {
			t.Fatal(host)
		}
		return root, nil
	}
	t.Cleanup(func() { pickSourceDir = old })
	if err := tt.Focus("筛选客户端"); err != nil {
		t.Fatal(err)
	}
	tt.Type("heRmeS")
	uitest.Settle(tt)
	clickOK(t, tt, "管理 Hermes")
	clickOK(t, tt, "选择 Hermes 目录")
	if tt.HasText("管理 Codex") || !tt.HasText("待保存") || f.Svc.Config().Collector.Roots["hermes"] != "" {
		t.Fatalf("filtered selection did not stay a draft: %q", tt.Texts())
	}
	for _, label := range []string{"管理 Hermes", "对话来源：Hermes", "选择 Hermes 目录", "清空", "保存设置"} {
		r, ok := tt.Find(label)
		if !ok || r.X < 24 || r.X+r.W > 896 || r.Y < 24 || r.Y+r.H > 576 || r.W < 24 {
			t.Fatalf("%s outside the small settings dialog: %+v", label, r)
		}
	}
	clickOK(t, tt, "清除筛选")
	if !tt.HasText("待保存") {
		t.Fatal("filter change discarded the edited source")
	}
	clickOK(t, tt, "保存设置")
	if got := f.Svc.Config().Collector.Roots["hermes"]; got != root {
		t.Fatalf("unexpected path %q", got)
	}
	clickOK(t, tt, "清空")
	if !tt.HasText("待移除") || f.Svc.Config().Collector.Roots["hermes"] == "" {
		t.Fatal("clearing a draft must not revoke immediately")
	}
	clickOK(t, tt, "还原")
	if tt.HasText("待移除") {
		t.Fatal("reset did not restore the saved grant")
	}
	if len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
		t.Fatalf("reactive UI issues: %v %v", tt.Untracked(), tt.StaticEffects())
	}
}

func TestSourceRescanRecoveryAndReadFailure(t *testing.T) {
	f := uitest.New(t)
	root := filepath.Join(f.Root, "sessions")
	if _, err := f.Svc.SetConfig("collector.root.codex", root); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	tt := sourceDialog(t, f, 1160, 760)
	expectSourceText(t, tt, "待检查")
	clickOK(t, tt, "重新扫描")
	expectSourceText(t, tt, "目录不可用")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "重新扫描")
	expectSourceText(t, tt, "未发现会话")
	log := filepath.Join(root, "rollout-session.jsonl")
	if err := os.WriteFile(log, []byte("{broken}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "重新扫描")
	expectSourceText(t, tt, "部分失败")
	valid := fmt.Sprintf(`{"type":"session_meta","payload":{"id":"demo","cwd":%q}}
{"type":"event_msg","timestamp":%q,"payload":{"type":"user_message","message":"项目需要保留每一条可阅读的消息"}}
`, filepath.ToSlash(f.Alpha.Root), time.Now().UTC().Format(time.RFC3339Nano))
	if err := os.WriteFile(log, []byte(valid), 0600); err != nil {
		t.Fatal(err)
	}
	clickOK(t, tt, "重新扫描")
	expectSourceText(t, tt, "正常")
	if !tt.HasText("1 个文件") || !tt.HasText("待整理 1 条") || tt.HasText("上次新增 暂无") {
		t.Fatalf("missing recovered source statistics: %q", tt.Texts())
	}
	clickOK(t, tt, "重新扫描")
	// Wait for the second asynchronous scan to publish its status before
	// simulating a read failure. A late success would replace the fake error.
	expectSourceText(t, tt, "正常")
	if n := f.Model.SyncStatus.Peek().PendingCaptures; n != 1 {
		t.Fatalf("rescan changed pending count to %d", n)
	}
	f.Model.SyncStatus.Set(app.SyncStatus{LoadError: "无法打开数据库"})
	uitest.Settle(tt)
	if !tt.HasText("无法读取采集状态") || tt.HasText("待整理 1 条") || tt.HasText("待整理 0 条") {
		t.Fatalf("failed read should suppress stale or empty counts: %q", tt.Texts())
	}
	clickOK(t, tt, "重新读取")
	expectSourceText(t, tt, "正常")
	if len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
		t.Fatalf("reactive UI issues: %v %v", tt.Untracked(), tt.StaticEffects())
	}
}

func TestSourceSettingsTargetAndDefaultPaths(t *testing.T) {
	f := uitest.New(t)
	first, second := filepath.Join(f.Root, "projects"), filepath.Join(f.Root, "User")
	old := suggestedSourceRoots
	suggestedSourceRoots = func(id string) []string {
		if id == "cursor" {
			return []string{first, second}
		}
		return nil
	}
	t.Cleanup(func() { suggestedSourceRoots = old })
	tt := sourceDialog(t, f, 920, 600)
	f.Model.SettingsOpen.Set(false)
	uitest.Settle(tt)
	f.Model.OpenSourceSettings("cursor")
	uitest.Settle(tt)
	if r, ok := tt.Find("选择 Cursor 目录"); !ok || r.Y+r.H > 576 || tt.HasText("管理 Codex") {
		t.Fatalf("unconfigured client's editor was not brought into view: %q", tt.Texts())
	}
	clickOK(t, tt, "使用默认目录")
	if len(f.Svc.Config().Collector.Roots) != 0 || !tt.HasText("待保存") {
		t.Fatal("default path did not stay a draft")
	}
	clickOK(t, tt, "其他默认目录")
	clickOK(t, tt, second)
	if len(f.Svc.Config().Collector.Roots) != 0 {
		t.Fatal("alternative path granted access before save")
	}
	clickOK(t, tt, "保存设置")
	if got := f.Svc.Config().Collector.Roots["cursor"]; got != second {
		t.Fatalf("selected %q, saved %q", second, got)
	}
	f.Model.OpenSourceSettings("pi")
	uitest.Settle(tt)
	if !tt.HasText("选择 Pi 目录") || tt.HasText("管理 Oh My Pi") {
		t.Fatalf("source request must select exactly one ID: %q", tt.Texts())
	}
	f.Model.OpenSourceSettings("")
	uitest.Settle(tt)
	for _, spec := range app.Sources() {
		if _, ok := tt.Find("管理 " + spec.Name); !ok {
			t.Fatalf("all sources missing %s", spec.Name)
		}
	}
	f.Model.SettingsOpen.Set(false)
	uitest.Settle(tt)
	if f.Model.SourceSettings.Peek() != nil {
		t.Fatal("target leaked into later manual settings opens")
	}
	if len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
		t.Fatalf("reactive UI issues: %v %v", tt.Untracked(), tt.StaticEffects())
	}
}

func TestExplicitDiscoveryProtectsExistingAndDraftGrants(t *testing.T) {
	f := uitest.New(t)
	saved := filepath.Join(f.Root, "saved")
	draft := filepath.Join(f.Root, "draft")
	found := filepath.Join(f.Root, "found")
	if _, err := f.Svc.SetConfig("collector.root.claude", saved); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Svc.SetHostDisabled("gemini", true); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	var calls atomic.Int32
	ready := make(chan struct{})
	old := findLocalSources
	findLocalSources = func(ctx context.Context) (map[string]string, error) {
		calls.Add(1)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ready:
			return map[string]string{"codex": found, "claude": found, "gemini": found, "hermes": found}, nil
		}
	}
	t.Cleanup(func() { findLocalSources = old })
	tt := sourceDialog(t, f, 1160, 760)
	f.Model.OpenSourceSettings("codex")
	uitest.Settle(tt)
	if calls.Load() != 0 {
		t.Fatal("opened settings must not run discovery")
	}
	clickOK(t, tt, "查找本机来源")
	if err := tt.Focus("对话来源：Codex"); err != nil {
		t.Fatal(err)
	}
	tt.Type(draft)
	close(ready)
	expectSourceText(t, tt, "保存前不会采集")
	if calls.Load() != 1 {
		t.Fatal("discovery was not tied to one explicit click")
	}
	for _, host := range []string{"Codex", "Claude Code"} {
		if _, ok := tt.Find("填入 " + host + " 目录"); ok {
			t.Fatalf("discovery offered %s despite drafts or existing permissions", host)
		}
	}
	clickOK(t, tt, "填入 Gemini CLI 目录")
	if !tt.HasExactText("Hook 已停用") {
		t.Fatal("source editor did not show the independent Hook state")
	}
	clickOK(t, tt, "填入 Hermes 目录")
	if len(f.Svc.Config().Collector.Roots) != 1 || !tt.HasText("待保存") {
		t.Fatal("choosing a detected path changed permissions")
	}
	clickOK(t, tt, "保存设置")
	cfg := f.Svc.Config()
	roots := cfg.Collector.Roots
	if roots["codex"] != draft || roots["claude"] != saved || roots["hermes"] != found || roots["gemini"] != found || len(roots) != 4 || !cfg.IsHostDisabled("gemini") {
		t.Fatal("discovery changed manual edits, old grants, or disabled hosts")
	}
	if len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
		t.Fatalf("reactive UI issues: %v %v", tt.Untracked(), tt.StaticEffects())
	}
}

func TestBulkDiscoveryKeepsManualChoicesAndWaitsForSave(t *testing.T) {
	f := uitest.New(t)
	saved, draft := filepath.Join(f.Root, "existing"), filepath.Join(f.Root, "manual")
	if _, err := f.Svc.SetConfig("collector.root.codex", saved); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Svc.SetHostDisabled("cursor", true); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	paths := map[string]string{}
	for _, d := range app.Sources() {
		paths[d.ID] = filepath.Join(f.Root, "detected", d.ID)
	}
	old := findLocalSources
	findLocalSources = func(context.Context) (map[string]string, error) { return paths, nil }
	t.Cleanup(func() { findLocalSources = old })
	tt := sourceDialog(t, f, 920, 600)
	f.Model.OpenSourceSettings("hermes")
	uitest.Settle(tt)
	if err := tt.Focus("对话来源：Hermes"); err != nil {
		t.Fatal(err)
	}
	tt.Type(draft)
	clickOK(t, tt, "查找本机来源")
	expectSourceText(t, tt, "全部填入")
	if r, ok := tt.Find("发现的会话目录"); !ok || r.H > 155 || r.H < 80 || r.Y+r.H > 576 {
		t.Fatalf("discovery results not constrained to a scrollable area: %+v", r)
	}
	clickOK(t, tt, "全部填入")
	if len(f.Svc.Config().Collector.Roots) != 1 || !tt.HasText("待保存") {
		t.Fatal("bulk fill changed live grants")
	}
	if _, ok := tt.Find("对话来源：Hermes"); !ok {
		t.Fatal("bulk fill lost the user's active editor")
	}
	clickOK(t, tt, "保存设置")
	cfg := f.Svc.Config()
	if !cfg.IsHostDisabled("cursor") {
		t.Fatal("adding sources re-enabled the Cursor Hook")
	}
	for id, want := range paths {
		switch id {
		case "codex":
			want = saved
		case "hermes":
			want = draft
		}
		if cfg.Collector.Roots[id] != want {
			t.Fatalf("unexpected grant for %s: got %q, want %q", id, cfg.Collector.Roots[id], want)
		}
	}
	if len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
		t.Fatalf("reactive UI issues: %v %v", tt.Untracked(), tt.StaticEffects())
	}
}

func TestSourceExtractionIndependentOfHookAndCollection(t *testing.T) {
	f := uitest.New(t)
	dir := filepath.Join(f.Root, "codex")
	if _, err := f.Svc.SetConfigs([][2]string{{"collector.root.codex", dir}, {"collector.root.claude", filepath.Join(f.Root, "claude")}}); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	tt := sourceDialog(t, f, 920, 600)
	capture := func(name string) {
		t.Helper()
		if dir := os.Getenv("PRO_MEMORY_HISTORY_PREVIEW"); dir != "" {
			tt.Advance(6 * time.Second)
			uitest.Settle(tt)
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
	const label = "Codex 参与提炼"
	if !tt.Checked(label) || !tt.Checked("Claude Code 参与提炼") || !tt.HasExactText("Hook 已停用") {
		t.Fatalf("fresh defaults missing: %v", tt.Texts())
	}
	if r, ok := tt.Find(label); !ok || r.X+r.W > 896 || r.Y+r.H > 576 || r.W < 24 {
		t.Fatalf("switch outside the dialog: %+v", r)
	}
	clickOK(t, tt, label)
	if !tt.HasText("待保存") || !f.Svc.Config().Collector.ExtractEnabled("codex") {
		t.Fatal("an unsaved toggle changed the extraction policy")
	}
	clickOK(t, tt, "保存设置")
	cfg := f.Svc.Config()
	if cfg.Collector.ExtractEnabled("codex") || cfg.Collector.ActiveRoots()["codex"] != dir ||
		!cfg.Collector.ExtractEnabled("claude") || !cfg.IsHostDisabled("codex") {
		t.Fatal("saving an extraction preference changed other sources, the Hook or the collection root")
	}
	expectSourceText(t, tt, "1 个来源参与提炼")
	capture("source-extraction")
	clickOK(t, tt, "服务与宿主")
	capture("source-hooks")
	clickOK(t, tt, "启用 Codex Hook")
	clickOK(t, tt, "对话来源")
	if tt.Checked(label) || f.Svc.Config().IsHostDisabled("codex") {
		t.Fatal("switching the Hook changed extraction")
	}
	clickOK(t, tt, label)
	clickOK(t, tt, "保存设置")
	cfg = f.Svc.Config()
	if cfg.IsHostDisabled("codex") || cfg.Collector.ExtractRoots()["codex"] != dir {
		t.Fatal("resuming extraction changed the Hook or lost the selected directory")
	}
}
