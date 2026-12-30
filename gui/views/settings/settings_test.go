package settings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/uitest"
)

func mount(t *testing.T, f *uitest.Fixture) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(func() {
		kit.Install(ui.Current())
		View(f.Model)
	}, 1160, 760)
	uitest.Settle(tt)
	return tt
}

func clickOK(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("click %q: %v\ntexts: %q", label, err, tt.Texts())
	}
	uitest.Settle(tt)
}

func TestKeysAreWrittenButNeverShown(t *testing.T) {
	f := uitest.New(t)
	tt := mount(t, f)
	if !tt.HasText("未配置") {
		t.Fatalf("the missing key is reported: %q", tt.Texts())
	}
	secret := "sk-live-" + strings.Repeat("Q7w", 10)
	if err := tt.Focus("新密钥"); err != nil {
		t.Fatal(err)
	}
	tt.Type(secret)
	uitest.Settle(tt)
	clickOK(t, tt, "保存密钥")
	if !tt.HasText("已保存在本机凭据文件") {
		t.Fatalf("the key's source is shown: %q", tt.Texts())
	}
	for _, text := range tt.Texts() {
		if strings.Contains(text, secret) || strings.Contains(text, "Q7wQ7w") {
			t.Fatalf("the key reached the screen: %q", text)
		}
	}
	raw, _ := os.ReadFile(filepath.Join(f.Svc.Home(), "config.json"))
	if strings.Contains(string(raw), secret) {
		t.Fatal("config.json must not hold the key")
	}
	if ks := f.Svc.LLMKeyStatus(); ks.Source != "credentials" {
		t.Fatalf("saved to credentials.json: %+v", ks)
	}
	clickOK(t, tt, "清除本机密钥")
	if f.Svc.LLMKeyStatus().Source != "" {
		t.Fatal("clearing removes the local key")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked reads: %v", u)
	}
}

func TestConfigFormSavesThroughTheCLIValidation(t *testing.T) {
	f := uitest.New(t)
	tt := mount(t, f)
	if err := tt.Focus("整理模型：模型"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("deepseek-chat")
	uitest.Settle(tt)
	clickOK(t, tt, "保存设置")
	if got := f.Svc.Config().LLM.Model; got != "deepseek-chat" {
		t.Fatalf("model saved: %q", got)
	}
	if !tt.HasText("设置已保存") {
		t.Fatalf("saving reports: %q", tt.Texts())
	}
}

func TestHookChangesArePreviewedBeforeTheyAreWritten(t *testing.T) {
	f := uitest.New(t)
	settings := filepath.Join(f.Root, "user", ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o700); err != nil {
		t.Fatal(err)
	}
	orig := "{\n  \"model\": \"opus\"\n}\n"
	if err := os.WriteFile(settings, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	tt := mount(t, f)
	clickOK(t, tt, "服务与宿主")
	if !tt.HasText("Claude Code") || !tt.HasText("Hook 将调用：") {
		t.Fatalf("hosts listed: %q", tt.Texts())
	}
	clickOK(t, tt, "预览安装")
	if !tt.HasText("确认修改宿主配置") {
		t.Fatalf("a diff is shown first: %q", tt.Texts())
	}
	if raw, _ := os.ReadFile(settings); string(raw) != orig {
		t.Fatal("previewing writes nothing")
	}
	clickOK(t, tt, "确认写入配置")
	raw, _ := os.ReadFile(settings)
	if !strings.Contains(string(raw), "hook --host claude") || !strings.Contains(string(raw), "\"model\": \"opus\"") {
		t.Fatalf("hooks merged into the user's settings: %s", raw)
	}
	if baks, _ := filepath.Glob(settings + ".pro-memory-*.bak"); len(baks) != 1 {
		t.Fatalf("a .bak is kept: %v", baks)
	}
	if !tt.HasText("已安装") || !f.Svc.Config().IsHostDisabled("claude") {
		t.Fatalf("status refreshes: %q", tt.Texts())
	}
	clickOK(t, tt, "预览卸载")
	clickOK(t, tt, "确认移除 Hook")
	if raw, _ := os.ReadFile(settings); strings.Contains(string(raw), "pro-memory") {
		t.Fatalf("hooks removed: %s", raw)
	}
}

func TestCodexHookNeedsReviewAfterInstall(t *testing.T) {
	f := uitest.New(t)
	if err := f.Svc.ApplyHook("codex", true); err != nil {
		t.Fatal(err)
	}
	tt := mount(t, f)
	clickOK(t, tt, "服务与宿主")
	if !tt.HasText("需检查信任设置") || !tt.HasText("预览卸载") {
		t.Fatalf("installed Codex hooks without trust must show a warning: %q", tt.Texts())
	}
}

func TestDoctorAndPolicyTabsRender(t *testing.T) {
	f := uitest.New(t)
	tt := mount(t, f)
	clickOK(t, tt, "健康诊断")
	for i := 0; i < 10 && !tt.HasText("本地数据库"); i++ {
		uitest.Settle(tt)
	}
	if !tt.HasText("本地数据库") || !tt.HasText("复制诊断信息") || !tt.HasText("Hook 会话覆盖率") {
		t.Fatalf("doctor checks: %q", tt.Texts())
	}
	clickOK(t, tt, "预算与策略")
	for _, want := range []string{"全局档案行数上限", "防复活墓碑（天）", "对话结束后自动整理"} {
		if !tt.HasText(want) {
			t.Fatalf("policy field %q: %q", want, tt.Texts())
		}
	}
}

func TestServiceToggleAutostartAndHostDisable(t *testing.T) {
	f := uitest.New(t)
	loginState := false
	f.Model.CanOpenAtLoginFn = func() bool { return true }
	f.Model.GetOpenAtLoginFn = func() bool { return loginState }
	f.Model.SetOpenAtLoginFn = func(on bool) error {
		loginState = on
		return nil
	}
	f.Model.RefreshOpenAtLogin()

	tt := mount(t, f)
	clickOK(t, tt, "服务与宿主")
	if !tt.HasText("运行中") || !tt.HasText("关闭服务") {
		t.Fatalf("service running controls expected: %q", tt.Texts())
	}

	// Stop service
	clickOK(t, tt, "关闭服务")
	for i := 0; i < 10 && !tt.HasText("启动服务"); i++ {
		uitest.Settle(tt)
	}
	if f.Svc.Config().Service.Enabled {
		t.Fatal("expected service.enabled to become false")
	}
	if !tt.HasText("已关闭") || !tt.HasText("启动服务") {
		t.Fatalf("expected stopped UI state: %q", tt.Texts())
	}

	// Start service back
	clickOK(t, tt, "启动服务")
	for i := 0; i < 10 && !tt.HasText("关闭服务"); i++ {
		uitest.Settle(tt)
	}
	if !f.Svc.Config().Service.Enabled {
		t.Fatal("expected service.enabled to become true")
	}

	// Toggle autostart
	clickOK(t, tt, "开机自动启动")
	if !loginState || !f.Model.OpenAtLogin.Peek() {
		t.Fatalf("expected autostart enabled, loginState=%v signal=%v", loginState, f.Model.OpenAtLogin.Peek())
	}

	// A fresh installation starts with each Hook off. Switching one on
	// must not enable any other host or change conversation collection.
	if !f.Svc.Config().IsHostDisabled("claude") || tt.Checked("启用 Claude Code Hook") {
		t.Fatal("a fresh install should have the Claude Hook off")
	}
	clickOK(t, tt, "启用 Claude Code Hook")
	if f.Svc.Config().IsHostDisabled("claude") || !f.Svc.Config().IsHostDisabled("codex") || !tt.Checked("启用 Claude Code Hook") {
		t.Fatal("enabling Claude should affect only that Hook")
	}
	// Disable Claude Code specifically
	clickOK(t, tt, "启用 Claude Code Hook")
	if !f.Svc.Config().IsHostDisabled("claude") {
		t.Fatal("expected claude to be disabled")
	}
	if !tt.HasExactText("Hook 已停用") {
		t.Fatalf("expected disabled chip for Claude Code: %q", tt.Texts())
	}

	// Re-enable Claude Code
	clickOK(t, tt, "启用 Claude Code Hook")
	if f.Svc.Config().IsHostDisabled("claude") {
		t.Fatal("expected claude to be re-enabled")
	}
}

func TestNativeSourcesRequireExplicitSaving(t *testing.T) {
	f := uitest.New(t)
	tt := mount(t, f)
	clickOK(t, tt, "服务与宿主")
	clickOK(t, tt, "设置对话来源")
	if f.Model.SettingsTab.Peek() != TabSources || !tt.HasText("收起未启用") || !tt.HasExactText("未启用") {
		t.Fatal("did not open the source manager")
	}
	root := filepath.Join(f.Root, "sessions")
	if err := tt.Focus("对话来源：Codex"); err != nil {
		t.Fatal(err)
	}
	tt.Type(root)
	uitest.Settle(tt)
	clickOK(t, tt, "预算与策略")
	if !tt.HasText("全局档案行数上限") || tt.HasText("查找本机来源") {
		t.Fatal("budget and source forms were not separated")
	}
	clickOK(t, tt, "对话来源")
	if !tt.HasText("待保存") || f.Model.SettingsTab.Peek() != TabSources {
		t.Fatal("switching tabs lost the unsaved source")
	}
	if len(f.Svc.Config().Collector.ActiveRoots()) != 0 {
		t.Fatal("typing a path must not grant access")
	}
	clickOK(t, tt, "保存设置")
	if got := f.Svc.Config().Collector.ActiveRoots()["codex"]; got != root {
		t.Fatalf("expected %q after save, got %q", root, got)
	}
	if !tt.HasText("已启用 1 个来源 · 待整理 0 条 · 仅整理新增消息") {
		t.Fatal("saved source count did not update")
	}
	if err := tt.Focus("对话来源：Codex"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(0, ui.KeyBackspace)
	uitest.Settle(tt)
	clickOK(t, tt, "保存设置")
	if len(f.Svc.Config().Collector.ActiveRoots()) != 0 {
		t.Fatal("clearing a path must revoke access")
	}
}
