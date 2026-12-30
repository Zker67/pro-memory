package main

import (
	"context"
	"encoding/json"
	"flag"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/history"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

// Exercise the CLI dispatcher through actual pipes. Exiting directly keeps
// the test runner's PASS banner off the MCP stream.
func TestMCPSubprocess(t *testing.T) {
	if os.Getenv("PRO_MEMORY_MCP_TEST_CHILD") != "1" {
		return
	}
	os.Args = append([]string{os.Args[0], "mcp"}, flag.Args()...)
	main()
	os.Exit(0)
}

func TestMCPRejectsInvalidOptions(t *testing.T) {
	home := t.TempDir()
	for _, args := range [][]string{{"--scope", " "}, {"--project", ""}, {"--scope", "PRIVATE"}, {"--access-token", "PRIVATE"}, {"PRIVATE"}} {
		if err := cmdMCP(home, args); err == nil || strings.Contains(err.Error(), "PRIVATE") {
			t.Fatalf("invalid startup option was accepted or echoed: %v", err)
		}
	}
}

func mcpClient(t *testing.T, home, dir, version string, args ...string) *mcp.ClientSession {
	t.Helper()
	return mcpClientWithProfile(t, home, home, dir, version, args...)
}

func mcpClientWithProfile(t *testing.T, home, profile, dir, version string, args ...string) *mcp.ClientSession {
	t.Helper()
	// Close the child's stdin before canceling its lifetime context.
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestMCPSubprocess$", "--"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PRO_MEMORY_MCP_TEST_CHILD=1", "PRO_MEMORY_HOME="+home, "HOME="+profile, "USERPROFILE="+profile, "APPDATA="+profile, "LOCALAPPDATA="+profile)
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, &mcp.ClientSessionOptions{ProtocolVersion: version})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := cs.Close(); err != nil || cmd.ProcessState == nil || !cmd.ProcessState.Success() {
			t.Errorf("MCP server did not exit cleanly on EOF: %v %v", err, cmd.ProcessState)
		}
	})
	return cs
}

type toolArgs = map[string]any

// Decode both representations. Older callers only consume the text fallback.
func callHistory(t *testing.T, cs *mcp.ClientSession, name string, args toolArgs, dest any) string {
	t.Helper()
	result, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Content) != 1 {
		t.Fatalf("%s returned %d content blocks", name, len(result.Content))
	}
	body, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("%s did not return text", name)
	}
	if dest == nil {
		if !result.IsError || result.StructuredContent != nil || body.Text == "" || strings.Contains(body.Text, "PRIVATE") || strings.Contains(body.Text, "导出") {
			t.Fatalf("%s expected a safe tool error, got %+v", name, result)
		}
		return body.Text
	}
	if result.IsError || result.StructuredContent == nil {
		t.Fatalf("%s: %s", name, body.Text)
	}
	var text any
	if err := json.Unmarshal([]byte(body.Text), &text); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	fallback, err := json.Marshal(text)
	if err != nil || string(fallback) != string(data) {
		t.Fatalf("%s returned inconsistent results", name)
	}
	if err := json.Unmarshal(data, dest); err != nil {
		t.Fatal(err)
	}
	return ""
}

func TestMCPHistoryStdio(t *testing.T) {
	home := filepath.Join(t.TempDir(), "PRIVATE")
	primary, other := testutil.TempProject(t), testutil.TempProject(t)
	cfg := config.Default()
	cfg.Collector.Roots = map[string]string{"codex": t.TempDir(), "claude": t.TempDir()}
	cfg.Sync.AutoTrigger = false
	cfg.LLM.Provider = "none"
	if err := config.Save(home, cfg); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for dir, realm := range map[string]string{primary: "one", other: "two"} {
		id := project.Resolve(dir)
		_, err = st.UpsertProjectRecord(store.ProjectRecord{Key: id.Key, Name: id.Name, Root: id.Root, Realm: realm})
		if err != nil {
			t.Fatal(err)
		}
	}
	turn := func(id, host, session, cwd, role, body string, ts int64) store.NativeMessage {
		status := "history"
		if cwd == "" {
			status = "unassigned"
		}
		return store.NativeMessage{UID: id, Host: host, Root: cfg.Collector.Roots[host], Session: session, CWD: cwd, Role: role, Body: body, TS: ts, Status: status}
	}
	for _, batch := range [][]store.NativeMessage{
		{turn("a", "codex", "same", primary, "user", "如何保存时间？", 1),
			turn("b", "codex", "same", primary, "assistant", "导出用 UTC", 2),
			turn("c", "codex", "same", primary, "user", "写个测试", 3)},
		{turn("d", "claude", "same", primary, "user", "导出用本地时间", 4),
			turn("g", "claude", "same", primary, "assistant", strings.Repeat("示例😀", 3200)+"测试尾段", 7)},
		{turn("e", "claude", "second", other, "user", "导出 PRIVATE archive", 5)},
		{turn("f", "codex", "orphan", "", "user", "导出 PRIVATE orphan", 6)},
	} {
		if _, _, err := st.CommitNative(t.Context(), store.NativeFile{Key: batch[0].UID, Stamp: "1"}, batch); err != nil {
			t.Fatal(err)
		}
	}

	// Cover initialize-based clients as well as the SDK's current protocol.
	cs := mcpClient(t, home, primary, "2025-11-25")
	tools, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{
		"history_list": true, "history_search": true, "history_show": true, "history_context": true,
		"history_clients": true, "history_inspect": true,
	}
	for _, tool := range tools.Tools {
		a := tool.Annotations
		if !names[tool.Name] || a == nil || !a.ReadOnlyHint || a.OpenWorldHint == nil || *a.OpenWorldHint || tool.InputSchema == nil || tool.OutputSchema == nil {
			t.Fatalf("unexpected tool contract: %+v", tool)
		}
		checkHistorySchemas(t, tool)
		delete(names, tool.Name)
	}
	if len(names) != 0 {
		t.Fatalf("missing MCP tools: %v", names)
	}
	if instructions := cs.InitializeResult().Instructions; !strings.Contains(instructions, "explicitly") || !strings.Contains(instructions, "resume") || !strings.Contains(instructions, "Never run") || !strings.Contains(instructions, "maximum scope: project") {
		t.Fatalf("missing read-only guidance: %s", instructions)
	}
	if _, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "PRIVATE"}); err == nil || strings.Contains(err.Error(), "PRIVATE") {
		t.Fatalf("unknown tool was accepted or echoed: %v", err)
	}

	for method, args := range map[string]toolArgs{
		"history_list":   {"metadata_only": true},
		"history_search": {"query": "导出", "metadata_only": true},
	} {
		var meta history.Results
		callHistory(t, cs, method, args, &meta)
		if len(meta.Sessions) != 2 {
			t.Fatalf("missing metadata results for %s", method)
		}
		for _, s := range meta.Sessions {
			if s.Ref == "" || s.Title != "" || s.Snippet != "" || (method == "history_search" && s.MessageID == 0) {
				t.Fatalf("unexpected metadata fields for %s", method)
			}
		}
	}
	var projects history.Results
	callHistory(t, cs, "history_search", toolArgs{"query": "导出", "exact": true}, &projects)
	if projects.Scope != "project" || projects.Total != 2 || len(projects.Sessions) != 2 || projects.Sessions[0].Agent == projects.Sessions[1].Agent {
		t.Fatalf("wrong client or project boundaries: %+v", projects)
	}
	checkMCPClientPages(t, cs, project.Resolve(primary).Key)
	checkMCPInvalidInspect(t, cs, projects.Sessions[0].Ref)
	for role, agent := range map[string]string{"user": "claude", "assistant": "codex"} {
		var result history.Results
		args := toolArgs{"query": "导出", "role": role, "include_duplicates": true}
		callHistory(t, cs, "history_search", args, &result)
		if result.Total != 1 || len(result.Sessions) != 1 || result.Sessions[0].Agent != agent || result.Sessions[0].MatchRole != role {
			t.Fatalf("incorrect role filtering: %+v", result)
		}
		hit := result.Sessions[0]
		args["session"] = hit.Ref
		var turns history.Results
		callHistory(t, cs, "history_search", args, &turns)
		if len(turns.Matches) != 1 || turns.Matches[0].MatchRole != role || turns.Matches[0].MessageID != hit.MessageID {
			t.Fatalf("incorrect in-session evidence: %+v", turns)
		}
	}
	callHistory(t, cs, "history_search", toolArgs{"query": "导出", "role": "PRIVATE"}, nil)
	callHistory(t, cs, "history_search", toolArgs{"query": "导出", "include_duplicates": "PRIVATE"}, nil)
	if msg := callHistory(t, cs, "history_list", toolArgs{"scope": "all"}, nil); !strings.Contains(msg, "授权范围") {
		t.Fatalf("authorization failure reported as invalid arguments: %s", msg)
	}
	callHistory(t, cs, "history_list", toolArgs{"agent": "PRIVATE"}, nil)
	callHistory(t, cs, "history_list", toolArgs{"limit": 51}, nil)
	callHistory(t, cs, "history_search", toolArgs{"query": "导出", "limit": "PRIVATE"}, nil)
	callHistory(t, cs, "history_search", toolArgs{"query": "导出", "PRIVATE": true}, nil)
	callHistory(t, cs, "history_search", toolArgs{}, nil)
	callHistory(t, cs, "history_show", toolArgs{"session": "same"}, nil)
	var long history.Results
	callHistory(t, cs, "history_search", toolArgs{"query": "测试尾段"}, &long)
	if len(long.Sessions) != 1 || long.Sessions[0].CharOffset <= 0 {
		t.Fatalf("no offset for late hit: %+v", long)
	}
	late := long.Sessions[0]
	var within history.Results
	callHistory(t, cs, "history_search", toolArgs{"query": "测试尾段", "session": late.Ref}, &within)
	if within.Conversation == nil || within.Conversation.Ref != late.Ref || len(within.Matches) != 1 || within.Matches[0].MessageID != late.MessageID {
		t.Fatal("focused search lost the anchor")
	}
	var short history.Page
	callHistory(t, cs, "history_context", toolArgs{"message_id": late.MessageID, "session": late.Ref, "max_chars": 200, "message_chars": 100}, &short)
	if len(short.Messages) != 1 || short.Messages[0].NextChar != 100 || short.Messages[0].CharOffset != 0 {
		t.Fatal("default context included extra messages or ignored character budget")
	}
	callHistory(t, cs, "history_show", toolArgs{"session": late.Ref, "max_chars": 99999}, nil)
	var tail history.Page
	callHistory(t, cs, "history_context", toolArgs{
		"session": late.Ref, "message_id": late.MessageID, "char_offset": late.CharOffset, "before": 0, "after": 0,
	}, &tail)
	if len(tail.Messages) != 1 || !tail.Messages[0].Target || !strings.HasSuffix(tail.Messages[0].Body, "测试尾段") {
		t.Fatal("context lost a match near the end of a long Unicode message")
	}

	all := mcpClient(t, home, other, "", "--project", primary, "--scope", "all")
	var pages history.Results
	callHistory(t, all, "history_list", toolArgs{"limit": 1}, &pages)
	if pages.Total != 4 || pages.NextOffset != 1 || len(pages.Sessions) != 1 {
		t.Fatalf("full scope: %+v", pages)
	}
	var next history.Results
	callHistory(t, all, "history_list", toolArgs{"limit": 1, "offset": pages.NextOffset}, &next)
	if next.Offset != 1 || len(next.Sessions) != 1 || pages.Sessions[0].Ref == next.Sessions[0].Ref {
		t.Fatalf("pagination repeated first session: %+v", next)
	}
	var global history.Results
	callHistory(t, all, "history_search", toolArgs{"query": "导出"}, &global)
	if global.Total != 4 {
		t.Fatalf("incomplete owner search: %+v", global)
	}
	// A valid reference from a broader session is not a read capability.
	foreign := 0
	localKey := project.Resolve(primary).Key
	for _, result := range global.Sessions {
		if result.Project != localKey {
			foreign++
			callHistory(t, cs, "history_show", toolArgs{"session": result.Ref}, nil)
			callHistory(t, cs, "history_context", toolArgs{"message_id": result.MessageID}, nil)
			for _, section := range inspectSections {
				callHistory(t, cs, "history_inspect", toolArgs{"session": result.Ref, "section": section}, nil)
				callHistory(t, all, "history_inspect", toolArgs{"session": result.Ref, "section": section, "scope": "project"}, nil)
			}
		}
	}
	if foreign != 2 {
		t.Fatalf("wrong project classification: %+v", global.Sessions)
	}
	var missing history.Results
	callHistory(t, cs, "history_search", toolArgs{"query": "PRIVATE"}, &missing)
	if missing.Total != 0 || len(missing.Sessions) != 0 {
		t.Fatal("out-of-scope result leaked through search")
	}
	var matches history.Results
	callHistory(t, all, "history_search", toolArgs{"query": "导出", "agent": "codex", "scope": "realm"}, &matches)
	if matches.Total != 1 || len(matches.Sessions) != 1 {
		t.Fatalf("realm filter: %+v", matches)
	}
	hit := matches.Sessions[0]
	if hit.Agent != "codex" || hit.MessageID == 0 || hit.Ref == "" {
		t.Fatalf("unusable hit: %+v", hit)
	}
	var page history.Page
	callHistory(t, all, "history_show", toolArgs{"session": hit.Ref, "limit": 1, "offset": 1}, &page)
	if page.NextOffset != 2 || len(page.Messages) != 1 || page.Messages[0].Body != "导出用 UTC" || page.Messages[0].MessageID != hit.MessageID {
		t.Fatalf("wrong transcript page: %+v", page)
	}
	args := toolArgs{"session": hit.Ref, "message_id": hit.MessageID, "before": 1, "after": 0}
	var around history.Page
	callHistory(t, all, "history_context", args, &around)
	if len(around.Messages) != 2 || !around.Messages[1].Target || around.Messages[0].Body != "如何保存时间？" || around.Messages[1].Body != "导出用 UTC" {
		t.Fatalf("wrong context: %+v", around)
	}
	delete(cfg.Collector.Roots, "codex")
	if err := config.Save(home, cfg); err != nil {
		t.Fatal(err)
	}
	if msg := callHistory(t, all, "history_context", args, nil); !strings.Contains(msg, "重新检索") {
		t.Fatalf("revoked grant reported as invalid arguments: %s", msg)
	}
	callHistory(t, all, "history_show", toolArgs{"session": hit.Ref}, nil)
	for _, section := range inspectSections {
		callHistory(t, all, "history_inspect", toolArgs{"session": hit.Ref, "section": section}, nil)
	}
	var visible history.ClientPage
	callHistory(t, all, "history_clients", toolArgs{}, &visible)
	if visible.Total != 1 || len(visible.Clients) != 1 || visible.Clients[0].Agent != "claude" || visible.Clients[0].Sessions != 2 {
		t.Fatalf("stale client counts after revocation: %+v", visible)
	}
	var after history.Results
	callHistory(t, all, "history_search", toolArgs{"query": "导出"}, &after)
	if after.Total != 2 {
		t.Fatalf("revoked client still visible: %+v", after)
	}
	if err := os.WriteFile(config.ConfigPath(home), []byte(`{"collector": "PRIVATE"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	callHistory(t, all, "history_list", toolArgs{}, nil)
	callHistory(t, all, "history_clients", toolArgs{}, nil)
	callHistory(t, all, "history_inspect", toolArgs{"session": late.Ref}, nil)
}

func TestMCPAndCLIHistoryEvidence(t *testing.T) {
	home, dir := historyCLIFixture(t)
	t.Chdir(dir)
	cfg, err := config.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	root := cfg.Collector.ActiveRoots()["codex"]
	turn := func(id, session, role, body string, ts int64) store.NativeMessage {
		return store.NativeMessage{UID: id, Host: "codex", Root: root, Session: session, CWD: dir,
			Role: role, Body: body, TS: ts, Status: "history", Subagent: session == "child"}
	}
	const shared = "请帮我核对归档目录的备份清单和校验记录，确保所有文件都有对应的副本。"
	messages := []store.NativeMessage{
		turn("parent-turn", "parent", "user", shared, 1),
		turn("child-turn", "child", "user", shared, 2),
		turn("child-reply", "child", "assistant", "清单多了一份独有附件。", 3),
		turn("pair-question", "pair", "user", "怎么导出日志", 4),
		turn("pair-reply", "pair", "assistant", "时间戳请用 UTC", 5),
		turn("negative", "answer", "assistant", "Hook 保留注入和召回功能，不参与会话采集。", 6),
	}
	if _, _, err := st.CommitNative(t.Context(), store.NativeFile{Key: "more", Stamp: "ok"}, messages); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveHistoryMetadata(t.Context(), "codex", root, []store.SessionMetadata{
		{Session: "child", ParentSession: "parent", Relation: "subagent"},
		{Session: "pair", ParentSession: "parent", Relation: "fork"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.RefreshHistoryIndex(t.Context()); err != nil {
		t.Fatal(err)
	}
	cs := mcpClient(t, home, dir, "")
	search := func(q string, options toolArgs, flags ...string) history.Results {
		t.Helper()
		cli := readHistoryJSON[history.Results](t, append([]string{"search", q}, flags...)...)
		args := toolArgs{"query": q}
		maps.Copy(args, options)
		var got history.Results
		callHistory(t, cs, "history_search", args, &got)
		if !reflect.DeepEqual(cli, got) {
			t.Fatalf("inconsistent search results: CLI %+v, MCP %+v", cli, got)
		}
		return got
	}
	const q = "归档目录的备份清单"
	folded := search(q, nil)
	if folded.Total != 1 || len(folded.Sessions) != 1 || folded.Sessions[0].Collapsed != 1 {
		t.Fatalf("expected a folded copy: %+v", folded)
	}
	day := history.LocalTime(1).Format(time.DateOnly)
	onDay := search(q, toolArgs{"on": day, "role": "user"}, "--on", day, "--role", "user")
	if onDay.Total != 1 || len(onDay.Sessions) != 1 || onDay.Sessions[0].MessageID != folded.Sessions[0].MessageID {
		t.Fatalf("date filter changed message anchor: %+v", onDay)
	}
	if other := search(q, toolArgs{"on": "2024-02-29"}, "--on=2024-02-29"); other.Total != 0 {
		t.Fatalf("date filter ignored: %+v", other)
	}
	callHistory(t, cs, "history_list", toolArgs{"on": day}, nil)
	callHistory(t, cs, "history_search", toolArgs{"query": q, "on": day, "since": "7d"}, nil)
	for _, invalid := range []any{"PRIVATE", "", "2025-02-29", 4, nil} {
		callHistory(t, cs, "history_search", toolArgs{"query": q, "on": invalid}, nil)
	}
	expanded := search(q, toolArgs{"include_duplicates": true}, "--include-duplicates")
	if expanded.Total != 2 || len(expanded.Sessions) != 2 || expanded.Sessions[0].Collapsed != 0 {
		t.Fatalf("did not expand both matches: %+v", expanded)
	}
	role := search(q, toolArgs{"role": "user", "include_duplicates": true}, "--role", "user", "--include-duplicates")
	direct := search(q, toolArgs{"prompts_only": true, "include_duplicates": true}, "--prompts-only", "--include-duplicates")
	if role.Total != 2 || direct.Total != 1 || len(direct.Sessions) != 1 || direct.Sessions[0].Ref != folded.Sessions[0].Ref {
		t.Fatalf("user-role messages and direct prompts were conflated: %+v / %+v", role, direct)
	}
	parent := direct.Sessions[0].Ref
	var first, last history.Inspection
	callHistory(t, cs, "history_inspect", toolArgs{"session": parent, "section": "relations", "limit": 1}, &first)
	if first.Relations == nil || first.Relations.Total != 2 || len(first.Relations.Items) != 1 || first.Relations.NextOffset != 1 {
		t.Fatalf("first relations page: %+v", first.Relations)
	}
	callHistory(t, cs, "history_inspect", toolArgs{"session": parent, "section": "relations", "limit": 1, "offset": first.Relations.NextOffset}, &last)
	if last.Relations == nil || last.Relations.Offset != 1 || len(last.Relations.Items) != 1 || last.Relations.NextOffset != 0 ||
		last.Relations.Items[0].Session == first.Relations.Items[0].Session || last.Relations.Items[0].Kind == first.Relations.Items[0].Kind {
		t.Fatalf("last relations page: %+v", last.Relations)
	}
	for _, link := range []history.Relation{first.Relations.Items[0], last.Relations.Items[0]} {
		var child history.Inspection
		callHistory(t, cs, "history_inspect", toolArgs{"session": link.Session, "section": "relations"}, &child)
		if child.Relations == nil || len(child.Relations.Items) != 1 || !child.Relations.Items[0].Parent || child.Relations.Items[0].Session != parent {
			t.Fatalf("unusable relation reference: %+v", child.Relations)
		}
	}
	callHistory(t, cs, "history_search", toolArgs{"query": q, "prompts_only": true, "role": "assistant"}, nil)
	unique := search("独有附件", nil)
	if unique.Total != 1 || len(unique.Sessions) != 1 || unique.Sessions[0].Ref == folded.Sessions[0].Ref {
		t.Fatalf("child's unique evidence is inaccessible or main hit is a copy: %+v", unique)
	}
	relaxed := search("为什么不用 Hook 采集？", nil)
	if relaxed.Total != 1 || len(relaxed.Sessions) != 1 || !relaxed.Sessions[0].Relaxed {
		t.Fatalf("missing warning for relaxed evidence: %+v", relaxed)
	}
	const question = "之前怎么导出 时间戳？"
	pair := search(question, nil)
	if pair.Total != 1 || len(pair.Sessions) != 1 || pair.Sessions[0].RelatedID == 0 {
		t.Fatalf("missing adjacent message reference: %+v", pair)
	}
	h := pair.Sessions[0]
	inPair := search(question, toolArgs{"session": h.Ref}, "--session", h.Ref)
	if len(inPair.Matches) != 1 || inPair.Matches[0].MessageID != h.MessageID ||
		inPair.Matches[0].RelatedID != h.RelatedID || inPair.Matches[0].MatchRole != h.MatchRole {
		t.Fatalf("session search changed adjacent message anchors: %+v", inPair)
	}
	var a, b history.Page
	callHistory(t, cs, "history_context", toolArgs{"session": h.Ref, "message_id": h.MessageID}, &a)
	callHistory(t, cs, "history_context", toolArgs{"session": h.Ref, "message_id": h.RelatedID}, &b)
	if len(a.Messages) != 1 || len(b.Messages) != 1 || a.Messages[0].Role == b.Messages[0].Role ||
		a.Messages[0].Role != h.MatchRole || a.Messages[0].MessageID != h.MessageID || b.Messages[0].MessageID != h.RelatedID {
		t.Fatalf("adjacent evidence could not be read individually: %+v, %+v", a, b)
	}
	for _, role := range []string{"user", "assistant"} {
		if res := search(question, toolArgs{"role": role}, "--role", role); res.Total != 0 {
			t.Fatalf("cross-role evidence returned with role filter: %+v", res)
		}
	}
	if res := search(question, toolArgs{"exact": true}, "--exact"); res.Total != 0 {
		t.Fatalf("adjacent evidence returned for literal search: %+v", res)
	}
}
