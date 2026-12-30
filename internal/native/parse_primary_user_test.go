package native

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPrimaryClaudeProjectTriggers(t *testing.T) {
	const human = `<wake reason="mention" current-time="2026-12-28">
		<project id="room">
			<message from="human">prior question</message>
			<message trigger="true" from="webhook">automation</message>
			<message trigger="true" from="human">检查 &lt;T&gt; &amp; &amp;lt; <attachment kind="image" name="hidden.png"/></message>
			<message from="human" trigger="true">核对附件<attachment kind="file" name="C:\uploads\demo&amp;1.txt"/></message>
		</project></wake>`
	const machine = `<wake reason="event"><project><message trigger="true" from="assistant">private</message></project></wake>`
	const partial = `<wake reason="mention"><project><message trigger="true" from="human">这个标签是什么？`
	const token = `<wake reason="mention"><project><message trigger="true" from="human">token=secretValueHere</message></project></wake>`
	line := func(text string) string {
		return fmt.Sprintf(`{"sessionId":"project","type":"user","message":{"content":%q}}`+"\n", text)
	}
	const meta = `{"sessionId":"project","type":"user","message":{"content":"<relay from=\"coordinator\" session=\"s\">private</relay>"}}
{"sessionId":"project","type":"user","turnOrigin":"sdk","message":{"content":"from sdk"}}
{"sessionId":"project","type":"user","origin":{"kind":"host_synthetic"},"message":{"content":"from host"}}
`
	first := meta + line(machine)
	attached := `@"C:\uploads\private.png" @"/tmp/hidden" ` + human
	main := fmt.Sprintf(`{"sessionId":"project","type":"user","turnOrigin":"human","origin":{"kind":"human"},"message":{"content":[{"type":"image","data":"private"},{"type":"text","text":"<system-reminder>private</system-reminder>"},{"type":"text","text":%q}]}}`+"\n", attached)
	tail := main + line(partial) + line(machine+human) + line(token)
	file := filepath.Join(t.TempDir(), "project.jsonl")
	before, rows := primaryFixture(t, file, "claude", first, Cursor{})
	if len(rows) != 0 {
		t.Fatalf("machine-only messages presented as human: %+v", rows)
	}
	after, rows := primaryFixture(t, file, "claude", first+tail, before)
	const want = "检查 <T> & &lt;\n[image]\n\n核对附件\n[file: demo&1.txt]"
	if len(rows) != 4 || rows[0].Text != want || rows[1].Text != partial || rows[2].Text != want || rows[3].Text != "token=[REDACTED]" {
		t.Fatalf("wrong project evidence: %+v", rows)
	}
	if rows[0].ID != transcriptFallbackID(5, nil, transcriptKey("user", attached)) || rows[1].ID != transcriptFallbackID(6, nil, transcriptKey("user", partial)) {
		t.Fatalf("filtered predecessors or unwrapping changed legacy IDs: %+v", rows)
	}
	if strings.Contains(after.State, "uploads") || strings.Contains(after.State, "secretValueHere") {
		t.Fatal("raw message or attachment path written to cursor")
	}
	if _, full := primaryFixture(t, file, "claude", first+tail, Cursor{}); !reflect.DeepEqual(full, rows) {
		t.Fatalf("resumed and full parse diverge: %+v", full)
	}
}

func TestPrimaryClaudeProjectTitleFallback(t *testing.T) {
	metadata := metadataSet{}
	s := transcriptState{Session: "s"}
	title := func(kind, field, value string) {
		s.primaryMetadata(metadata.context(t.Context()), "claude", map[string]any{"type": kind, field: value})
	}
	title("custom-title", "customTitle", "Local session (from a project)")
	title("custom-title", "customTitle", "New session")
	title("ai-title", "aiTitle", "Local session (from a project)")
	if s.CustomTitle || metadata["s"].Title != "" {
		t.Fatal("desktop placeholder displaced first question")
	}
	title("ai-title", "aiTitle", "生成标题")
	if metadata["s"].Title != "生成标题" {
		t.Fatal("desktop placeholder suppressed generated title")
	}
	title("custom-title", "customTitle", "用户命名")
	title("ai-title", "aiTitle", "后续生成")
	if !s.CustomTitle || metadata["s"].Title != "用户命名" {
		t.Fatal("custom title lost priority")
	}
}

func TestPrimaryClaudeProjectMixedBlocks(t *testing.T) {
	const wake = `<wake reason="mention"><project>
		<message from="human">prior</message>
		<message from="human" trigger="true">&lt;relay from="coordinator"&gt;private&lt;/relay&gt;</message>
		<message from="human" trigger="true">实际提问</message>
		<message from="webhook" trigger="true">CI status</message>
	</project></wake>`
	block := func(text string) any { return map[string]any{"type": "text", "text": text} }
	start, end, _ := strings.Cut(wake, "\n")
	for _, content := range [][]any{
		{block("补充说明"), block(`@"C:\uploads\private"`), block(wake)},
		{block("补充说明"), block(start), block(end)},
		{block("补充说明"), block(`<relay from="coordinator">private</relay>`), block(wake)},
	} {
		var state transcriptState
		rec := state.claude(map[string]any{"type": "user", "sessionId": "s", "message": map[string]any{"content": content}})
		if strings.Join(strings.Fields(rec.Text), " ") != "补充说明 实际提问" {
			t.Fatalf("mixed content included forwarded context or lost a human block: %q", rec.Text)
		}
	}
}

func TestPrimaryClaudeParentMetadata(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct{ path, session, parent string }{
		{"main/subagents/agent-child.jsonl", "child", "main"},
		{"main/subagents/agent-copy.jsonl", "main", ""},
		{"main/subagents/note.jsonl", "other", ""},
		{"other/agent-child.jsonl", "child", ""},
	} {
		path := filepath.Join(root, tc.path)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		data := fmt.Sprintf(`{"sessionId":%q,"type":"user","isSidechain":true,"message":{"content":"task"}}`+"\n", tc.session)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		main, backfill := metadataSet{}, metadataSet{}
		cur, err := parsePrimary(main.context(t.Context()), "claude", path, Cursor{}, int64(len(data)), func(Record) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		if err := backfillPrimaryMetadata(backfill.context(t.Context()), "claude", root, path, cur); err != nil {
			t.Fatal(err)
		}
		for _, set := range []metadataSet{main, backfill} {
			link := set[tc.session]
			if link.ParentSession != tc.parent || (link.Relation == "subagent") != (tc.parent != "") {
				t.Fatalf("invalid link for %s: %+v", tc.path, link)
			}
		}
	}
}

func TestPrimaryCodexInjectionAndRealQuestions(t *testing.T) {
	for _, s := range []string{
		"<local-command-stderr>echo</local-command-stderr>", "<bash-stdout>ok</bash-stdout><bash-stderr></bash-stderr>",
		"[image]\n<bash-stderr>private</bash-stderr>", "<skill>\r\n<name>review</name>\nsecret</skill>",
		"The following is the Codex agent history\nprivate", "[Request interrupted by user for tool use]",
		"<session_context>private</session_context>", "<recommended_plugins>private</recommended_plugins>",
		"review\nC:\\users\\test\\.codex\\plugins\\cache\\test\\SKILL.md\n---\nname: review",
		"# Files pasted by the user:\nprivate", "## Referenced ChatGPT conversation\nprivate",
	} {
		if got := primaryUserBlock(s); got != "" {
			t.Fatalf("injected text kept: %q", got)
		}
	}
	for _, s := range []string{
		"<command-name>/model</command-name>", "<bash-input>ls</bash-input><bash-stdout>ok</bash-stdout>",
		"为什么会有 <turn_aborted> 这一行?", "<skill>review</skill> 是什么？", "$review",
		"[image]\n图片里的按钮是什么？", "看一下 C:\\test\\.codex\\plugins\\SKILL.md",
	} {
		if got := primaryUserBlock(s); got != s {
			t.Fatalf("human question removed: %q -> %q", s, got)
		}
	}
	for _, s := range []string{
		"<session_context>private</session_context>看一下",
		"# Files pasted by the user:\nlisting\n## My request for Codex:\n看一下",
		"# Files mentioned by the user:\n\n## Files\nfile\n\n## My request:\n看一下",
		"# Files pasted by the user:\nfile\n## My request:\r\n看一下",
		"## Referenced ChatGPT conversation\nreference\n## My request:\n看一下",
		"<skill>\n<name>review</name>\nsecret</skill>看一下",
	} {
		if got := primaryUserBlock(s); got != "看一下" {
			t.Fatalf("mixed request lost: %q -> %q", s, got)
		}
	}
}

func TestPrimaryCodexFilteredIDsAndEchoes(t *testing.T) {
	const first = `{"type":"session_meta","payload":{"id":"s"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":"<bash-stdout>private</bash-stdout>"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<session_context>private</session_context>"},{"type":"input_text","text":"导出日志"}]}}
`
	const second = `{"type":"event_msg","payload":{"type":"user_message","message":"导出日志"}}
{"type":"event_msg","payload":{"type":"agent_message","message":"完成"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":"完成"}}
{"type":"event_msg","payload":{"type":"user_message","message":"导出日志"}}
`
	file := filepath.Join(t.TempDir(), "rollout.jsonl")
	c, a := primaryFixture(t, file, "codex", first, Cursor{})
	_, b := primaryFixture(t, file, "codex", first+second, c)
	got := append(a, b...)
	if len(got) != 3 || got[0].Text != "导出日志" || got[1].Text != "完成" || got[2].Text != "导出日志" {
		t.Fatalf("lost a real turn or imported an echo: %+v", got)
	}
	for i, want := range []string{
		transcriptFallbackID(2, nil, transcriptKey("user", "<session_context>private</session_context>\n导出日志")),
		transcriptFallbackID(4, nil, transcriptKey("assistant", "完成")),
		transcriptFallbackID(5, nil, transcriptKey("user", "导出日志")),
	} {
		if got[i].ID != want {
			t.Fatalf("message %d changed identity: %s vs %s", i, got[i].ID, want)
		}
	}
	if _, full := primaryFixture(t, file, "codex", first+second, Cursor{}); !reflect.DeepEqual(full, got) {
		t.Fatalf("incremental echo filtering differs from full: %+v", full)
	}
}

func TestPrimaryCodexACPAlmaProvenance(t *testing.T) {
	const header = `{"type":"session_meta","payload":{"id":"s","originator":"@agentclientprotocol/codex-acp"}}` + "\n"
	const question = `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"System: You are running inside Alma, desktop."},{"type":"input_text","text":"[Context: Your current thread ID is: old. Your current thread ID is: branch_A-1. Use it.]"},{"type":"input_text","text":"查日志"}]}}` + "\n"
	const reply = `{"type":"event_msg","payload":{"type":"agent_message","message":"找到了"}}` + "\n"
	const change = `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"[Context: Your current thread ID is: branch_B.]"},{"type":"input_text","text":"再查一次"}]}}` + "\n"
	file := filepath.Join(t.TempDir(), "acp.jsonl")
	cur, first := primaryFixture(t, file, "codex", header+question, Cursor{})
	_, next := primaryFixture(t, file, "codex", header+question+reply+change+reply, cur)
	if len(first) != 1 || len(next) != 3 || first[0].OwnerSession != "alma:branch_A-1" || first[0].Text != "查日志" ||
		next[0].OwnerSession != first[0].OwnerSession || next[1].OwnerSession != "alma:branch_B" || next[2].OwnerSession != "alma:branch_B" {
		t.Fatalf("ACP ownership lost or stale: %+v / %+v", first, next)
	}
	plain := strings.Replace(header, "@agentclientprotocol/codex-acp", "codex_cli_rs", 1)
	if _, got := primaryFixture(t, file, "codex", plain+question+reply, Cursor{}); len(got) != 2 || got[0].OwnerSession != "" || got[1].OwnerSession != "" || !strings.Contains(got[0].Text, "Your current thread ID") {
		t.Fatalf("ordinary paste marked as a mirror: %+v", got)
	}
	for _, extra := range []string{`"source":{"subagent":{"thread_spawn":{"parent_thread_id":"parent"}}}`, `"forked_from_id":"parent"`} {
		h := strings.Replace(header, `"id":"s"`, `"id":"s",`+extra, 1)
		_, got := primaryFixture(t, file, "codex", h+question+reply, Cursor{})
		if len(got) != 2 || strings.HasPrefix(got[0].OwnerSession, "alma:") || strings.HasPrefix(got[1].OwnerSession, "alma:") {
			t.Fatalf("fork or child ownership replaced: %+v", got)
		}
	}
	for _, plain := range []string{"Your current thread ID is: fake", "[Context: 用户自述]", "[Context: Your current thread ID is: bogus/path]", "[Context: user] Your current thread ID is: fake"} {
		raw, _ := json.Marshal(map[string]any{"type": "event_msg", "payload": map[string]any{"type": "user_message", "message": plain}})
		_, got := primaryFixture(t, file, "codex", header+string(raw)+"\n"+reply, Cursor{})
		if len(got) != 2 || got[0].Text != plain || got[0].OwnerSession != "" || got[1].OwnerSession != "" {
			t.Fatalf("unverified thread ID used: %+v", got)
		}
	}
	old := Cursor{Offset: int64(len(header)), State: `{"Session":"s","CodexKind":1}`}
	if _, got := primaryFixture(t, file, "codex", header+question, old); !reflect.DeepEqual(first, got) {
		t.Fatalf("pre-ACP cursor lost driver or changed ID: %+v", got)
	}
	const flat = `{"type":"event_msg","payload":{"type":"user_message","message":"[Context: Your current thread ID is: chat_1.]\n\n[Message sent-at: 2026-10-12]\n\n查时间"}}` + "\n"
	legacy := strings.Replace(header, "@agentclientprotocol", "@zed-industries", 1)
	if _, got := primaryFixture(t, file, "codex", legacy+flat+reply, Cursor{}); len(got) != 2 || got[0].Text != "查时间" || got[0].OwnerSession != "alma:chat_1" || got[1].OwnerSession != got[0].OwnerSession {
		t.Fatalf("flattened question or legacy originator missed: %+v", got)
	}
}

func TestPrimaryCodexTitleCannotClaimAlmaOwner(t *testing.T) {
	var state transcriptState
	row := map[string]any{"type": "session_meta", "payload": map[string]any{
		"id": "s", "originator": "@agentclientprotocol/codex-acp",
		"title": "[Context: Your current thread ID is: should_not_claim.]",
	}}
	state.codex(row)
	meta := metadataSet{}
	state.primaryMetadata(meta.context(t.Context()), "codex", row)
	if meta["s"].Title != "" || state.AlmaThread != "" {
		t.Fatalf("context from generated title affected session: %+v %+v", meta, state)
	}
}

func TestCodexComposerAcrossScansAndMirrors(t *testing.T) {
	const header = "This is an app-generated request for a suggested next user message. The user did not write this message."
	const first = `{"type":"session_meta","payload":{"id":"s"}}
{"type":"event_msg","payload":{"type":"user_message","message":"` + header + `"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":"` + header + `"}}
`
	const next = `{"type":"event_msg","payload":{"type":"agent_message","message":"auto draft"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":"auto draft"}}
{"type":"event_msg","payload":{"type":"user_message","message":"保留我的真实问题"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":"正常回复"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"` + header + `"},{"type":"input_text","text":"真实补充"}]}}
`
	file := filepath.Join(t.TempDir(), "rollout.jsonl")
	c, a := primaryFixture(t, file, "codex", first, Cursor{})
	_, b := primaryFixture(t, file, "codex", first+next, c)
	if len(a) != 0 || len(b) != 3 || b[0].Text != "保留我的真实问题" || b[1].Text != "正常回复" || b[2].Text != "真实补充" {
		t.Fatalf("unexpected rows: %+v %+v", a, b)
	}
	if b[0].ID != transcriptFallbackID(3, nil, transcriptKey("user", b[0].Text)) {
		t.Fatal("filtered turns changed later message IDs")
	}
}
