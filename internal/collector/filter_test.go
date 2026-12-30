package collector

import (
	"strings"
	"sync"
	"testing"
)

func TestConcurrentConsolidationFilters(t *testing.T) {
	cases := []struct{ role, input, want string }{
		{"user", "<system-reminder>internal</system-reminder>[image]\n别删表，改用软删除", "别删表，改用软删除"},
		{"user", "按你的建议直接动手做", ""},
		{"assistant", "Bash go test ./...\nRead C:\\work\\app.go\n测试已通过。", "测试已通过。"},
		{"assistant", "Bash test failed because the command timed out.", "Bash test failed because the command timed out."},
	}
	start := make(chan struct{})
	var workers sync.WaitGroup
	for range 8 {
		workers.Go(func() {
			<-start
			for _, tc := range cases {
				got, keep := CleanForConsolidation(tc.role, tc.input)
				if got != tc.want || keep != (tc.want != "") {
					t.Errorf("filter %q got (%q, %t), want %q", tc.input, got, keep, tc.want)
				}
			}
		})
	}
	close(start)
	workers.Wait()
}

func TestCleanForConsolidation(t *testing.T) {
	if _, ok := CleanForConsolidation("tool", "huge json output from tool call"); ok {
		t.Fatalf("expected tool role to be skipped")
	}
	if _, ok := CleanForConsolidation("user", "好的，继续"); ok {
		t.Fatalf("expected short confirmation chatter to be skipped")
	}
	if _, ok := CleanForConsolidation("user", "ok thanks!"); ok {
		t.Fatalf("expected english filler chatter to be skipped")
	}
	if _, ok := CleanForConsolidation("user", "<environment_context><cwd>/tmp</cwd></environment_context>"); ok {
		t.Fatalf("expected XML host wrapper recorded as user role to be skipped")
	}
	if _, ok := CleanForConsolidation("user", "The following is a <SYSTEM_MESSAGE>\ninternal task notice"); ok {
		t.Fatalf("expected SYSTEM_MESSAGE wrapper to be skipped")
	}

	longCode := "决定把端口固定在 8080。\n```go\n" + strings.Repeat("fmt.Println(\"line\")\n", 15) + "```\n请记住这个约定。"
	cleaned, ok := CleanForConsolidation("user", longCode)
	if !ok {
		t.Fatalf("expected substantive message with code block to pass")
	}
	if !strings.Contains(cleaned, "[code block omitted]") {
		t.Fatalf("expected long code block to be folded, got: %s", cleaned)
	}
	if !strings.Contains(cleaned, "8080") {
		t.Fatalf("expected decision text to be preserved, got: %s", cleaned)
	}

	// Paired IDE/host wrappers prepended to a real user prompt must be stripped while preserving the real question.
	ideWrapped := "<ide_opened_file>The user opened /src/app.go</ide_opened_file>\n<ide_selection>func main(){}</ide_selection>\n请把测试环境端口固定在 3020"
	cleanedIDE, ok := CleanForConsolidation("user", ideWrapped)
	if !ok {
		t.Fatalf("expected real user prompt after IDE XML wrappers to be preserved")
	}
	if strings.Contains(cleanedIDE, "ide_opened_file") || strings.Contains(cleanedIDE, "ide_selection") {
		t.Fatalf("expected IDE XML wrappers to be stripped, got: %s", cleanedIDE)
	}
	if !strings.Contains(cleanedIDE, "3020") {
		t.Fatalf("expected trailing user prompt to survive, got: %s", cleanedIDE)
	}

	// Standalone command stdout / task notifications must be dropped completely.
	if _, ok := CleanForConsolidation("user", "<local-command-stdout>Set model to sonnet</local-command-stdout>"); ok {
		t.Fatalf("expected standalone local-command-stdout to be skipped")
	}
	if _, ok := CleanForConsolidation("user", "<task-notification><status>completed</status></task-notification>"); ok {
		t.Fatalf("expected standalone task-notification to be skipped")
	}
}

func TestToolShellsHostWrappersAndShortCJKDirectives(t *testing.T) {
	// 1) pure tool-call assistant shells (leading whitespace + tool name) must be dropped.
	toolShells := []string{
		" Bash curl -s http://192.168.10.71:20065/api/healthz",
		" exec text(await tools.exec_command({cmd:`go test ./...`}))",
		" Edit C:\\Vibe_Coding\\Zker67\\pro-memory\\internal\\hook\\runtime.go",
		" Read C:\\Vibe_Coding\\Zker67\\pro-memory\\README.md",
		` wait {"cell_id":"17"}`,
		` update_steps {"steps":"[]"}`,
		` mcp__codeg-mcp__get_session_info {"session_id":2628}`,
	}
	for _, s := range toolShells {
		if got, ok := PrepareForConsolidation("assistant", s); ok {
			t.Fatalf("expected pure tool shell %q to be dropped, got %q", s, got)
		}
	}

	// User-facing assistant prose (including starting with "Agent " in natural Chinese or send_message_to_user_async) must be preserved.
	if got, ok := CleanForConsolidation("assistant", "Agent 输入框改成整页粘贴（不必先点进文字框）"); !ok || !strings.Contains(got, "整页粘贴") {
		t.Fatalf("expected natural prose starting with Agent to survive, got ok=%v %q", ok, got)
	}
	if got, ok := CleanForConsolidation("assistant", ` send_message_to_user_async {"message":"请关掉标签页后我会重试"}`); !ok || !strings.Contains(got, "请关掉标签页") {
		t.Fatalf("expected send_message_to_user_async to survive, got ok=%v %q", ok, got)
	}

	// 2) <codeg-now>, <skill>, and [image: ...] wrappers: strip wrapper while preserving real user text.
	codegWrapped := "<codeg-now>2026-12-07 Mon 09:03 (UTC+08:00)</codeg-now>\n别删表，改用软删除"
	if got, ok := CleanForConsolidation("user", codegWrapped); !ok || got != "别删表，改用软删除" {
		t.Fatalf("expected <codeg-now> stripped and user text preserved, got ok=%v %q", ok, got)
	}
	if _, ok := CleanForConsolidation("user", "<codeg-now>2026-12-07 Mon 09:03</codeg-now>\n继续"); ok {
		t.Fatalf("expected <codeg-now> + chatter '继续' to be dropped completely")
	}
	if _, ok := CleanForConsolidation("user", "<skill>\n<name>pro-struct</name>\nLong skill instructions...\n</skill>"); ok {
		t.Fatalf("expected standalone <skill> injection block to be dropped")
	}
	if _, ok := CleanForConsolidation("user", "[image]"); ok {
		t.Fatalf("expected standalone [image] placeholder to be dropped")
	}
	if got, ok := CleanForConsolidation("user", "[image: screenshot.png]\n\n怎么关闭自动同步"); !ok || got != "怎么关闭自动同步" {
		t.Fatalf("expected [image: ...] stripped while keeping question, got ok=%v %q", ok, got)
	}

	// 3) High-value short CJK directives (>=3 runes) survive, while observed low-signal acks & short ASCII stubs are dropped.
	for _, keep := range []string{"说中文", "别删表", "你只给方案", "不要这么做", "完成后不要推送"} {
		if got, ok := CleanForConsolidation("user", keep); !ok || got != keep {
			t.Fatalf("expected high-value short CJK directive %q to survive, got ok=%v %q", keep, ok, got)
		}
	}
	for _, drop := range []string{"好了", "现在呢", "过了", "改吧", "按第 2 种改", "可以，你都做好吧", "按你的建议直接动手做", "OK，按这个方案改吧", "就这么办", "fix it", "嗯？"} {
		if got, ok := CleanForConsolidation("user", drop); ok {
			t.Fatalf("expected low-signal prompt %q to be dropped, got %q", drop, got)
		}
	}
	// Substantive instruction that starts with a confirmation phrase must NOT be dropped.
	if got, ok := CleanForConsolidation("user", "按你的建议改，但是不要动数据库表结构"); !ok || !strings.Contains(got, "不要动数据库表结构") {
		t.Fatalf("expected substantive directive to survive, got ok=%v %q", ok, got)
	}
}

func TestUnindentedAndEmbeddedToolCalls(t *testing.T) {
	// Whole-row tool calls without leading spaces (some rows start with an empty line).
	pure := []string{
		"Bash ego-browser nodejs <<'EOF'\nconst task = await browser.newTask()\nawait task.goto(url)\nEOF",
		"\nBash sed -n 60,286p updates_test.go",
		"\nBash cd /c/work/app && npx vitest run src/settings 2>&1 | grep -E \"FAIL|PASS\"",
		"\nBash D=~/.cache/app; ls -la $D",
		"\nBash for f in a.go b.go; do gofmt -l $f; done",
		`wait {"cell_id":"g3:1335","yield_time_ms":1000}`,
		"\n" + `exec // @exec: {"yield_time_ms":1} await eval(load("cua"))(["a"],"b")`,
		"\nexec store(\"resize\",`(w,h)=>w*h`)",
		"\nRead C:\\work\\app\\internal\\store\\projects.go",
		"\nGlob tools/scripts/steam/*.py",
		"\nrun_command Run go vet and full test suite",
		"\nToolSearch select:TaskStop",
		"\nTodoWrite {\"todos\":[\n{\"content\":\"a\",\"status\":\"pending\"}\n]}",
		"\nmcp_codeg-mcp_get_session_info Read session 3009 info",
	}
	for _, s := range pure {
		if got, ok := PrepareForConsolidation("assistant", s); ok {
			t.Fatalf("expected pure tool row %q to be dropped, got %q", s, got)
		}
	}

	// Prose followed by tool-call rows: keep the prose, strip every tool line.
	embedded := []struct{ in, want string }{
		{"先查到一个明确差别：渠道没有透传 max_tokens。\n" + `exec // @exec: {"yield_time_ms": 15000} await tools.exec_command({cmd:"rg -n max_tokens"})`,
			"先查到一个明确差别：渠道没有透传 max_tokens。"},
		{"Build and vet pass. Next I'll add tests.\nBash sed -n 1,60p uitest/*.go | grep -n \"Beta\"",
			"Build and vet pass. Next I'll add tests."},
		{"删除入口已经接上了，取消不会改动账号。\n\nwait {\"cell_id\":\"g3:1335\",\"yield_time_ms\":1000}\nRead C:\\work\\app\\README.md",
			"删除入口已经接上了，取消不会改动账号。"},
		{"改写测试以匹配新行为：\nBash python - <<'PY'\np='a.txt'\nprint(open(p).read())\nPY\n测试已经全部通过。",
			"改写测试以匹配新行为：\n测试已经全部通过。"},
	}
	for _, c := range embedded {
		got, ok := PrepareForConsolidation("assistant", c.in)
		if !ok || got != c.want {
			t.Fatalf("expected embedded tool calls stripped from %q\nwant %q\ngot ok=%v %q", c.in, c.want, ok, got)
		}
	}

	// Natural prose that starts with a tool word must survive untouched.
	prose := []string{
		"Bash 脚本在 Windows PowerShell 5.1 下须用 Git Bash 调用。",
		"Bash script failed because the PATH lacks git.",
		"Bash is not installed on the build agent.",
		"Bash test failed because the fixture is stale.",
		"Read the AGENTS.md before editing files.",
		"Read 中文版 `[id].astro` 做对称修改：",
		"Write the migration test first:",
		"shell 转义问题，换个方式：",
		"Task A 完成。现在开始 Task B：密钥持久化。",
		"Skill 已分发，各处副本和源头一致。",
		"wait for the deploy to finish before retrying.",
		"run_command 调用失败是因为工作目录不对。",
	}
	for _, s := range prose {
		if got, ok := PrepareForConsolidation("assistant", s); !ok || got != s {
			t.Fatalf("expected prose %q to survive, got ok=%v %q", s, ok, got)
		}
		multi := "结论如下：\n" + s
		if got, ok := PrepareForConsolidation("assistant", multi); !ok || got != multi {
			t.Fatalf("expected prose line %q after prose to survive, got ok=%v %q", s, ok, got)
		}
	}

	// Commands shown to the user inside fenced blocks are not tool rows.
	fenced := "在终端运行：\n```bash\nBash sed -n 1,5p README.md\n```"
	if got, ok := PrepareForConsolidation("assistant", fenced); !ok || got != fenced {
		t.Fatalf("expected fenced example to survive, got ok=%v %q", ok, got)
	}

	// User text is never stripped, even when it quotes a tool row.
	userText := "为什么日志里有这一行：\nBash sed -n 1,60p uitest/*.go"
	if got, ok := PrepareForConsolidation("user", userText); !ok || got != userText {
		t.Fatalf("expected user text untouched, got ok=%v %q", ok, got)
	}
}
