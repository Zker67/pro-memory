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
	clickOK(t, tt, "宿主 Hook")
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
	if !tt.HasText("已安装") {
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
	clickOK(t, tt, "宿主 Hook")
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
	for _, want := range []string{"全局档案行数上限", "防复活墓碑（天）", "对话来源"} {
		if !tt.HasText(want) {
			t.Fatalf("policy field %q: %q", want, tt.Texts())
		}
	}
}
