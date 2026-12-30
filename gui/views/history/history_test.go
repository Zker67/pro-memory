package history_test

import (
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/gui/uitest"
	"github.com/Zker67/pro-memory/gui/views/history"
	"github.com/Zker67/pro-memory/pkg/app"
)

// Exercise the public scanner against synthetic transcripts, including an
// archived rollout and two clients with the same session ID.
func sample(t *testing.T) *uitest.Fixture {
	t.Helper()
	f := uitest.New(t)
	root := filepath.Join(f.Root, ".codex")
	claude := filepath.Join(f.Root, ".claude", "projects")
	now := time.Now().UTC().Add(-time.Hour)
	write := func(folder, id string, ts time.Time, messages ...string) {
		t.Helper()
		if err := os.MkdirAll(folder, 0700); err != nil {
			t.Fatal(err)
		}
		file, err := os.Create(filepath.Join(folder, id+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		enc := json.NewEncoder(file)
		row := func(data map[string]any) {
			if err := enc.Encode(data); err != nil {
				t.Fatal(err)
			}
		}
		if folder != claude {
			row(map[string]any{"type": "session_meta", "payload": map[string]any{"id": id, "cwd": f.Alpha.Root}})
		}
		for i, body := range messages {
			role, kind := "user", "user_message"
			if i%2 != 0 {
				role, kind = "assistant", "agent_message"
			}
			at := ts.Add(time.Duration(i) * time.Minute).Format(time.RFC3339)
			if folder == claude {
				row(map[string]any{"type": role, "sessionId": id, "cwd": f.Beta.Root, "timestamp": at, "uuid": fmt.Sprintf("%s-%d", id, i),
					"message": map[string]any{"role": role, "content": body}})
				continue
			}
			row(map[string]any{"type": "event_msg", "timestamp": at, "payload": map[string]any{"type": kind, "message": body}})
		}
	}
	messages := []string{
		"如何在导出时保留原始时间？",
		"可以把原始时间和显示时间分开。**存储时使用 UTC**，展示时再按本地时区转换。" +
			"\n\n1. 保留原始时间戳，便于去重。\n2. 只在界面里格式化日期，避免跨时区重复计算。",
		"那旧文件里的空日期怎么处理？",
		"遇到缺失值时保留空字段，避免生成错误的日期。可以在 export.go 里单独检查。",
		"给我一个能直接复用的 Go 函数，导出结果要带时区。",
		"可以用标准库处理，空时间会保留为空字符串。\n\n```go\nfunc formatTime(t time.Time) string {\n    if t.IsZero() {\n        return \"\"\n    }\n    return t.UTC().Format(time.RFC3339Nano)\n}\n```",
		"需要兼容只写到秒的旧记录吗？",
		"需要。解析时可以同时接受带小数秒和不带小数秒的时间。",
		"如果时区也丢了呢？",
		"将原始值保留下来，标明缺少时区，等确认来源后再做转换。",
		"我们还要处理跨年吗？",
		"只要按完整时间排序，跨年的先后顺序也能保留。",
	}
	for i := len(messages); i < 38; i++ {
		text := fmt.Sprintf("讨论记录 %d", i)
		if i == 20 {
			text = "只导出归档后的记录。"
		}
		if i == 34 {
			text = "归档字段与文件名在 export.go 中定义。"
		}
		messages = append(messages, text)
	}
	messages = append(messages, "需要针对时间戳补一个测试吗？", "增加跨时区的回归测试，覆盖缺失时间与重复时间。")
	write(filepath.Join(root, "sessions"), "studio", now, messages...)
	write(claude, "studio", now.Add(-time.Hour), "把命令行的输出改成更好读的格式", "保留简短摘要，完整明细通过 --verbose 查看。")
	write(filepath.Join(root, "archived_sessions"), "archive", now.Add(-48*time.Hour), "整理旧版导出脚本", "旧脚本已经停用。")
	if _, err := f.Svc.SetConfigs([][2]string{{"collector.root.codex", root}, {"collector.root.claude", claude}}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"codex", "claude"} {
		if err := f.Svc.RescanSource(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
	f.Model.Reload()
	return f
}

func mount(t *testing.T, f *uitest.Fixture, width, height float32) *ui.Tester {
	t.Helper()
	f.Model.Page.Set(model.PageHistory)
	tt := ui.NewTester(func() {
		c := ui.Current()
		ui.Effect(func() { theme.Apply(c, f.Model.Mode.Get()) })
		kit.Install(c)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Font(theme.Font), s.Background(theme.Ground), s.TextColor(theme.Ink)).
			Children(func() { history.View(f.Model) })
	}, width, height)
	t.Cleanup(func() {
		tt.Close()
		if x := tt.Untracked(); len(x) != 0 {
			t.Error(x)
		}
		if x := tt.StaticEffects(); len(x) != 0 {
			t.Error(x)
		}
	})
	uitest.Settle(tt)
	return tt
}

func click(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("%s: %v\n%q", label, err, tt.Texts())
	}
	uitest.Settle(tt)
}

func check(t *testing.T, tt *ui.Tester, labels ...string) {
	t.Helper()
	// The tester's clock advances independently of the real SQLite worker,
	// especially when the full module is being built and tested in parallel.
	deadline := time.Now().Add(5 * time.Second)
	for {
		missing := ""
		for _, label := range labels {
			if !tt.HasExactText(label) {
				missing = label
				break
			}
		}
		if missing == "" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%q missing from %q", missing, tt.Texts())
		}
		uitest.Settle(tt)
	}
}

func TestBrowseAndFind(t *testing.T) {
	f := sample(t)
	before := f.Model.SyncStatus.Peek()
	tt := mount(t, f, 1440, 860)
	check(t, tt, "3 个会话", "40 条消息", "你", "25–40 / 40", "Claude Code", "整理旧版导出脚本", "增加跨时区的回归测试，覆盖缺失时间与重复时间。")
	click(t, tt, "会话开头")
	check(t, tt, "1–16 / 40", "那旧文件里的空日期怎么处理？")
	click(t, tt, "复制会话 ID")
	if tt.Clipboard() != "studio" {
		t.Fatal("copy session id failed")
	}
	click(t, tt, "下文")
	check(t, tt, "17–32 / 40", "讨论记录 16")
	f.Model.Reload()
	uitest.Settle(tt)
	check(t, tt, "17–32 / 40")
	click(t, tt, "把命令行的输出改成更好读的格式")
	check(t, tt, "2 条消息", "保留简短摘要，完整明细通过 --verbose 查看。")
	click(t, tt, "如何在导出时保留原始时间？")
	check(t, tt, "17–32 / 40")
	if err := tt.Focus("搜索会话原文…"); err != nil {
		t.Fatal(err)
	}
	tt.Type("归档")
	uitest.Settle(tt)
	check(t, tt, "1 个会话", "1 / 2", "21–36 / 40")
	click(t, tt, "下一条命中")
	check(t, tt, "2 / 2", "25–40 / 40")
	click(t, tt, "上一条命中")
	check(t, tt, "1 / 2", "21–36 / 40")
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("讨论记录 12")
	uitest.Settle(tt)
	check(t, tt, "1 / 1", "13–28 / 40")
	click(t, tt, "全屏阅读")
	check(t, tt, "退出全屏")
	click(t, tt, "退出全屏")
	after, err := f.Svc.SyncStatus()
	if err != nil || after.PendingCaptures != before.PendingCaptures || after.PendingJobs != before.PendingJobs {
		t.Fatal("reading history changed the queue", err)
	}
	click(t, tt, "查看项目记忆")
	if f.Model.Page.Peek() != model.PageMemories || f.Model.Nav.Peek().Project != f.Alpha.Key {
		t.Fatal("history must open only the matching project's memory")
	}
}

func TestNarrowScopeAndRevocation(t *testing.T) {
	f := sample(t)
	tt := mount(t, f, 920, 552)
	click(t, tt, "目录")
	click(t, tt, "Claude Code")
	check(t, tt, "1 个会话", "2 条消息")
	click(t, tt, "目录")
	click(t, tt, "全部客户端")
	click(t, tt, "已归档")
	check(t, tt, "1 个会话", "整理旧版导出脚本")
	// Cancel a debounced search when authorization changes, even while
	// another page is visible. Neither title nor detail may outlive it.
	if err := tt.Focus("搜索会话原文…"); err != nil {
		t.Fatal(err)
	}
	tt.Type("旧版")
	f.Model.Page.Set(model.PageProjects)
	if _, err := f.Svc.SetConfig("collector.root.codex", ""); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	tt.Advance(time.Second)
	f.Model.Page.Set(model.PageHistory)
	uitest.Settle(tt)
	if tt.HasText("旧版导出脚本") || tt.HasText("旧脚本已经停用") || tt.HasText("Codex") {
		t.Fatalf("revoked data still visible: %q", tt.Texts())
	}
	check(t, tt, "没有匹配的会话")
	click(t, tt, "清除筛选")
	check(t, tt, "1 个会话", "2 条消息")
}

func TestNoGrant(t *testing.T) {
	f := uitest.New(t)
	tt := mount(t, f, 920, 552)
	check(t, tt, "还没有启用对话来源")
	click(t, tt, "设置对话来源")
	if target := f.Model.SourceSettings.Peek(); !f.Model.SettingsOpen.Peek() || f.Model.SettingsTab.Peek() != model.SettingsSources || target == nil || *target != "" {
		t.Fatal("source settings not open")
	}
}

func TestClientDiscovery(t *testing.T) {
	f := sample(t)
	tt := mount(t, f, 1400, 820)
	count := func(n int) string { return fmt.Sprintf("已接入 %d / %d", n, len(app.Sources())) }
	check(t, tt, count(2), "Codex", "Claude Code")
	if tt.HasExactText("Hermes") {
		t.Fatal("unconfigured clients should appear only after expanding the directory")
	}
	click(t, tt, "查看支持的客户端")
	check(t, tt, "未接入", "Hermes", "全部项目")
	if _, err := f.Svc.SetHostDisabled("claude", true); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	uitest.Settle(tt)
	check(t, tt, count(2), "3 个会话")
	click(t, tt, "Claude Code")
	check(t, tt, "1 个会话", "保留简短摘要，完整明细通过 --verbose 查看。")
	if _, err := f.Svc.SetConfig("collector.root.claude", ""); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	check(t, tt, count(1), "未接入", "2 个会话")
	if err := tt.Focus("搜索其他客户端"); err != nil {
		t.Fatal(err)
	}
	tt.Type("cLaUdE")
	uitest.Settle(tt)
	check(t, tt, "Claude Code", "未接入", "Codex")
	if tt.HasExactText("Hermes") {
		t.Fatal("search did not restrict other clients")
	}
	click(t, tt, "Claude Code")
	if target := f.Model.SourceSettings.Peek(); target == nil || *target != "claude" || !f.Svc.Config().IsHostDisabled("claude") {
		t.Fatal("an unselected client should open source settings without enabling its Hook")
	}
	f.Model.SettingsOpen.Set(false)
	click(t, tt, "查看支持的客户端")
	click(t, tt, "管理对话来源")
	if target := f.Model.SourceSettings.Peek(); target == nil || *target != "" {
		t.Fatal("manage should show all clients")
	}
	f.Model.SettingsOpen.Set(false)
	tt.Resize(920, 552)
	tt.SetScale(1.5)
	uitest.Settle(tt)
	click(t, tt, count(1))
	if err := tt.Focus("搜索其他客户端"); err != nil {
		t.Fatal(err)
	}
	tt.Type("hermes")
	uitest.Settle(tt)
	check(t, tt, "Hermes", "未接入")
	click(t, tt, "Hermes")
	if target := f.Model.SourceSettings.Peek(); target == nil || *target != "hermes" || !f.Model.SettingsOpen.Peek() || f.Svc.Config().Collector.Roots["hermes"] != "" {
		t.Fatal("a new client should open its own settings without being authorized")
	}
}

func TestUnverifiedSourcesHideHistory(t *testing.T) {
	f := sample(t)
	tt := mount(t, f, 1400, 820)
	check(t, tt, "3 个会话", "40 条消息")
	f.Model.SyncStatus.Set(app.SyncStatus{LoadError: "来源状态暂不可用"})
	uitest.Settle(tt)
	check(t, tt, "接入状态未知", "无法确认来源授权")
	if tt.HasText("原始时间") || tt.HasText("旧版导出脚本") || tt.HasText("Codex") {
		t.Fatal("cached content visible after failing to verify grants")
	}
	f.Model.Reload()
	uitest.Settle(tt)
	check(t, tt, "3 个会话", "40 条消息")
}

func TestFullDirectory(t *testing.T) {
	f := sample(t)
	var grants [][2]string
	all := app.Sources()
	for _, source := range all {
		if source.ID == "codex" || source.ID == "claude" {
			continue
		}
		grants = append(grants, [2]string{"collector.root." + source.ID, filepath.Join(f.Root, "other", source.ID)})
	}
	if _, err := f.Svc.SetConfigs(grants); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	tt := mount(t, f, 1400, 820)
	count := fmt.Sprintf("已接入 %d / %d", len(all), len(all))
	check(t, tt, count, "搜索客户端", "管理")
	if tt.HasExactText("搜索其他客户端") || tt.HasExactText("查看全部") {
		t.Fatal("all sources already active")
	}
	for _, label := range []string{count, "全部项目", "alpha", "beta"} {
		if box, ok := tt.Find(label); !ok || box.Y+box.H > 740 {
			t.Fatalf("source list pushed %s below the fold: %+v", label, box)
		}
	}
	if err := tt.Focus("搜索客户端"); err != nil {
		t.Fatal(err)
	}
	tt.Type("hermes")
	uitest.Settle(tt)
	check(t, tt, "Hermes", "待扫描")
	click(t, tt, "Hermes")
	check(t, tt, "移除 Hermes", "0 个会话")
	if f.Model.SettingsOpen.Peek() {
		t.Fatal("selecting an active client opened settings")
	}
	tt.Resize(920, 552)
	uitest.Settle(tt)
	click(t, tt, count)
	if box, ok := tt.Find("全部项目"); !ok || box.Y+box.H > 470 {
		t.Fatalf("projects not visible in the compact drawer: %+v", box)
	}
	if err := tt.Focus("搜索客户端"); err != nil {
		t.Fatal(err)
	}
	tt.Type("Codex")
	uitest.Settle(tt)
	click(t, tt, "Codex")
	check(t, tt, "移除 Codex", "2 个会话")
}

func TestHistoryFiltersAndOrder(t *testing.T) {
	f := sample(t)
	tt := mount(t, f, 1320, 700)
	click(t, tt, "beta")
	check(t, tt, "1 个会话", "2 条消息")
	click(t, tt, "全部项目")
	click(t, tt, "排序")
	click(t, tt, "升序")
	check(t, tt, "3 个会话", "40 条消息", "25–40 / 40")
	arch, ok := tt.Find("整理旧版导出脚本")
	other, found := tt.Find("把命令行的输出改成更好读的格式")
	if !ok || !found || arch.Y >= other.Y {
		t.Fatalf("ascending order should move the archive first and keep the Codex detail open: %+v %+v", arch, other)
	}
	click(t, tt, "全部时间")
	click(t, tt, "近 24 小时")
	check(t, tt, "2 个会话", "2 条消息")
	click(t, tt, "未归档")
	check(t, tt, "2 个会话")
	// A palette query must clear a previously restrictive time window.
	f.Model.Navigate(model.Target{Page: model.PageHistory, Query: "旧版导出"})
	uitest.Settle(tt)
	check(t, tt, "1 个会话", "旧脚本已经停用。")
}

// Opt-in renders use the same isolated fixtures as the interaction tests.
func TestPreview(t *testing.T) {
	out := os.Getenv("PRO_MEMORY_HISTORY_PREVIEW")
	if out == "" {
		t.Skip("optional local render")
	}
	f := sample(t)
	tt := mount(t, f, 1400, 820)
	save := func(name string) {
		file, err := os.Create(filepath.Join(out, "history-preview"+name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if err := png.Encode(file, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	save("")
	click(t, tt, "查看支持的客户端")
	save("-clients")
	click(t, tt, "查看支持的客户端")
	if err := tt.Focus("搜索会话原文…"); err != nil {
		t.Fatal(err)
	}
	tt.Type("export.go")
	uitest.Settle(tt)
	save("-find")
	click(t, tt, "只看我的提问")
	check(t, tt, "1 / 1", "5–20 / 20", "归档字段与文件名在 export.go 中定义。")
	save("-prompts")
	click(t, tt, "完整会话")
	check(t, tt, "1 / 2", "4–19 / 40")
	f.Model.Mode.Set(theme.ModeDark)
	tt.Resize(920, 552)
	uitest.Settle(tt)
	save("-compact")
	click(t, tt, fmt.Sprintf("已接入 2 / %d", len(app.Sources())))
	save("-compact-clients")
}
