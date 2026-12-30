package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/history"
	"github.com/Zker67/pro-memory/internal/shared"
	"github.com/Zker67/pro-memory/internal/store"
)

func memoryMCPNames(t *testing.T, cs *mcp.ClientSession) map[string]bool {
	t.Helper()
	list, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	history := 0
	for _, tool := range list.Tools {
		if strings.HasPrefix(tool.Name, "history_") {
			history++
			continue
		}
		if found[tool.Name] || tool.OutputSchema == nil || tool.InputSchema == nil || tool.Annotations == nil || tool.Annotations.OpenWorldHint == nil || *tool.Annotations.OpenWorldHint {
			t.Fatalf("invalid tool %q", tool.Name)
		}
		found[tool.Name] = true
		if tool.Name == "memory_discover" {
			output, err := json.Marshal(tool.OutputSchema)
			if err != nil || strings.Contains(string(output), `"path"`) || strings.Contains(string(output), `"label"`) {
				t.Fatal("discovery schema advertised local-only information")
			}
		}
		props, err := json.Marshal(tool.InputSchema)
		if err != nil || !strings.Contains(string(props), `"additionalProperties":false`) || strings.Contains(string(props), `"path":`) || strings.Contains(string(props), `"project":`) {
			t.Fatalf("bad tool scope: %s %s", tool.Name, props)
		}
		if tool.Name == "memory_suggest" {
			if tool.Annotations.ReadOnlyHint || tool.Annotations.DestructiveHint == nil || *tool.Annotations.DestructiveHint || !tool.Annotations.IdempotentHint {
				t.Fatal("incorrect submission annotations")
			}
		} else if tool.Name == "memory_native_edit" {
			if tool.Annotations.ReadOnlyHint || tool.Annotations.DestructiveHint == nil || !*tool.Annotations.DestructiveHint || tool.Annotations.IdempotentHint {
				t.Fatal("native write must be declared destructive")
			}
		} else if !tool.Annotations.ReadOnlyHint {
			t.Fatalf("unexpected write capability %s", tool.Name)
		}
	}
	if history != 6 {
		t.Fatalf("expected six history tools, got %d", history)
	}
	return found
}

func TestMCPMemoryCapabilities(t *testing.T) {
	home, dir, _ := memoryCLIFixture(t)
	for _, tc := range []struct {
		name          string
		args          []string
		read, suggest bool
	}{
		{"default", nil, false, false}, {"read", []string{"--memory"}, true, false}, {"submit", []string{"--suggest"}, false, true}, {"both", []string{"--memory", "--suggest"}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cs := mcpClient(t, home, dir, "2025-11-25", tc.args...)
			found := memoryMCPNames(t, cs)
			for _, name := range []string{"memory_find", "memory_trace", "memory_profile", "memory_search", "memory_sources", "memory_native_list", "memory_native_read"} {
				if found[name] != tc.read {
					t.Fatalf("unexpected read permission for %s", name)
				}
				delete(found, name)
			}
			if found["memory_suggest"] != tc.suggest {
				t.Fatal("unexpected submit permission")
			}
			delete(found, "memory_suggest")
			if len(found) != 0 {
				t.Fatalf("unrequested tools: %v", found)
			}
		})
	}
}

func TestMCPMemoryCurrentProjectAndLivePolicy(t *testing.T) {
	home, dir, path := memoryCLIFixture(t)
	cs := mcpClient(t, home, dir, "2025-11-25", "--scope", "all", "--memory")
	submit := mcpClient(t, home, dir, "2025-11-25", "--suggest")
	var sources shared.SourcePage
	callHistory(t, cs, "memory_sources", toolArgs{}, &sources)
	if len(sources.Items) != 0 {
		t.Fatal("unexpected implicit native access")
	}
	input := toolArgs{"content": "导出文件使用 UTC", "agent": "codex", "evidence": "这个项目的导出文件使用 UTC"}
	callHistory(t, submit, "memory_suggest", input, nil)
	readMemoryJSON[any](t, "enable")
	other := filepath.Join(home, "outside")
	outside := mcpClient(t, home, dir, "2025-11-25", "--project", other, "--scope", "all", "--memory")
	otherGrant := readMemoryJSON[shared.Source](t, "grant", "codex", path, "--project", other)
	src := readMemoryJSON[shared.Source](t, "grant", "codex", path)
	callHistory(t, cs, "memory_sources", toolArgs{"scope": "project"}, &sources)
	if len(sources.Items) != 1 || sources.Items[0] != src {
		t.Fatal("project scope expanded native memory authorization")
	}
	callHistory(t, cs, "memory_native_list", toolArgs{"grant": otherGrant.ID, "scope": "project"}, nil)
	callHistory(t, cs, "memory_search", toolArgs{"query": "PRIVATE", "scope": "all"}, nil)
	callHistory(t, cs, "memory_search", toolArgs{"project": "PRIVATE"}, nil)
	callHistory(t, cs, "memory_search", toolArgs{"query": "   "}, nil)
	callHistory(t, submit, "memory_suggest", toolArgs{"content": "PRIVATE", "approve": true}, nil)
	callHistory(t, submit, "memory_suggest", toolArgs{"scope": "global", "category": "preference", "content": "PRIVATE", "agent": "codex", "evidence": "PRIVATE"}, nil)
	var native shared.NativePage
	callHistory(t, cs, "memory_native_list", toolArgs{"grant": src.ID}, &native)
	if len(native.Items) != 1 {
		t.Fatal("missing native entry")
	}
	ref := native.Items[0].Ref
	callHistory(t, cs, "memory_native_read", toolArgs{"grant": src.ID, "ref": ref, "chars": 0}, nil)
	callHistory(t, cs, "memory_native_read", toolArgs{"grant": src.ID, "ref": ref, "chars": 4097}, nil)
	var detail shared.NativeDetail
	callHistory(t, cs, "memory_native_read", toolArgs{"grant": src.ID, "ref": ref, "chars": 4}, &detail)
	if len([]rune(detail.Body)) != 4 || detail.NextChar != 4 {
		t.Fatal("excerpt budget ignored")
	}
	var receipt, again shared.Receipt
	callHistory(t, submit, "memory_suggest", input, &receipt)
	callHistory(t, submit, "memory_suggest", input, &again)
	if receipt.ID == "" || receipt != again || receipt.Status != "pending" {
		t.Fatal("MCP changed facts or duplicated proposal")
	}
	var facts shared.FactPage
	callHistory(t, cs, "memory_search", toolArgs{"query": "UTC"}, &facts)
	if facts.Total != 0 {
		t.Fatal("pending proposal became active")
	}
	readMemoryJSON[shared.Proposal](t, "approve", receipt.ID)
	callHistory(t, cs, "memory_search", toolArgs{"query": "UTC"}, &facts)
	if facts.Total != 1 || len(facts.Items) != 1 || facts.Items[0].Origin != "reviewed" {
		t.Fatal("stale fact after local review")
	}
	var foreign shared.FactPage
	callHistory(t, outside, "memory_search", toolArgs{"id": facts.Items[0].ID}, &foreign)
	if foreign.Total != 0 || len(foreign.Items) != 0 {
		t.Fatal("history scope expanded memory search to a second project")
	}
	if _, err := captureStdout(t, func() error {
		return run([]string{"add", "--global", "--category", "preference", "所有项目默认用简体中文回复"})
	}); err != nil {
		t.Fatal(err)
	}
	for _, client := range []*mcp.ClientSession{cs, outside} {
		var global shared.FactPage
		callHistory(t, client, "memory_search", toolArgs{"scope": "global", "query": "简体中文"}, &global)
		if global.Total != 1 || len(global.Items) != 1 || global.Items[0].Origin != "manual" || global.Items[0].ProjectKey != "" {
			t.Fatal("missing trusted cross-project preference")
		}
	}
	readMemoryJSON[any](t, "disable")
	input["content"] = "新项目约定"
	callHistory(t, submit, "memory_suggest", input, nil)
	readMemoryJSON[any](t, "revoke", src.ID)
	callHistory(t, cs, "memory_native_read", toolArgs{"grant": src.ID, "ref": ref}, nil)
}

func TestMCPMemoryProfileReadOnly(t *testing.T) {
	home, dir, _ := memoryCLIFixture(t)
	cs := mcpClient(t, home, dir, "2025-11-25", "--memory")
	path := store.GlobalProfilePath(home)
	var absent shared.ProfilePage
	callHistory(t, cs, "memory_profile", toolArgs{}, &absent)
	if absent.Available || absent.Body != "" || absent.TotalChars != 0 || absent.NextChar != 0 {
		t.Fatal("unexpected profile before first write")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("read created missing profile")
	}
	const profile = "每次回复先写结论😀，随后列出本机验证结果。"
	if _, err := store.WriteBoundedMarkdown(path, profile, 20); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var first shared.ProfilePage
	callHistory(t, cs, "memory_profile", toolArgs{"chars": 9}, &first)
	head := readMemoryJSON[shared.ProfilePage](t, "profile", "--chars", "9")
	if first != head || !first.Available || len([]rune(first.Body)) != 9 || first.NextChar != 9 || first.TotalChars != len([]rune(profile)) {
		t.Fatalf("profile window differs: %+v %+v", first, head)
	}
	out, err := runMemoryCLI(t, "profile", "--chars", "9")
	if err != nil || !strings.Contains(out, "--char-offset 9") || strings.Contains(out, "随后") {
		t.Fatalf("unsafe profile hint: %q %v", out, err)
	}
	tail := readMemoryJSON[shared.ProfilePage](t, "profile", "--char-offset", "9")
	var remaining shared.ProfilePage
	callHistory(t, cs, "memory_profile", toolArgs{"char_offset": first.NextChar}, &remaining)
	if tail != remaining || tail.NextChar != 0 || head.Body+tail.Body != profile {
		t.Fatal("bad continuation or unrelated content")
	}
	cfg, err := config.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Injection.Enabled = false
	if err := config.Save(home, cfg); err != nil {
		t.Fatal(err)
	}
	var disabled shared.ProfilePage
	callHistory(t, cs, "memory_profile", toolArgs{}, &disabled)
	if disabled.InjectionEnabled || !disabled.Available || disabled.Body != profile {
		t.Fatal("profile availability confused with injection switch")
	}
	if view, err := runMemoryCLI(t, "profile"); err != nil || !strings.Contains(view, "开场注入已关闭") || !strings.Contains(view, profile) {
		t.Fatal("missing disabled injection notice")
	}
	for _, args := range []toolArgs{{"chars": 0}, {"chars": 4097}, {"char_offset": -1}, {"project": "PRIVATE"}, {"scope": "all"}} {
		callHistory(t, cs, "memory_profile", args, nil)
	}
	for _, args := range [][]string{{"profile", "--chars", "0"}, {"profile", "--chars", "4097"}, {"profile", "--char-offset", "-1"}, {"profile", "PRIVATE"}, {"profile", "--grant", "PRIVATE"}} {
		rejectMemoryCLI(t, args...)
	}
	if after, err := os.ReadFile(path); err != nil || string(before) != string(after) {
		t.Fatal("profile changed during read")
	}
}

func TestMCPMemoryVerifiedPreference(t *testing.T) {
	home, dir, _ := memoryCLIFixture(t)
	cfg, err := config.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	const quote = "我希望所有项目默认用中文回复。"
	var turns []store.NativeMessage
	for i, role := range []string{"user", "assistant"} {
		turns = append(turns, store.NativeMessage{UID: "language-" + role, Host: "codex", Root: cfg.Collector.Roots["codex"], Session: "language", CWD: dir, Role: role, Body: quote, Status: "history", TS: int64(i + 1)})
	}
	if _, _, err = st.CommitNative(t.Context(), store.NativeFile{Key: "language", Stamp: "1"}, turns); err != nil {
		t.Fatal(err)
	}
	if err = st.RefreshHistoryIndex(t.Context()); err != nil {
		t.Fatal(err)
	}
	readMemoryJSON[any](t, "enable")
	submit := mcpClient(t, home, dir, "2025-11-25", "--suggest")
	outside := mcpClient(t, home, filepath.Join(home, "outside"), "2025-11-25", "--memory")
	var receipt shared.Receipt
	for _, role := range []string{"assistant", "user"} {
		var hits history.Results
		callHistory(t, submit, "history_search", toolArgs{"query": "所有项目默认用中文", "role": role}, &hits)
		if len(hits.Sessions) != 1 || hits.Sessions[0].MatchRole != role {
			t.Fatalf("wrong source for %s", role)
		}
		hit := hits.Sessions[0]
		args := toolArgs{"scope": "global", "category": "preference", "content": "默认使用中文回答", "session": hit.Ref, "message_id": hit.MessageID}
		if role == "assistant" {
			callHistory(t, submit, "memory_suggest", args, nil)
		} else {
			callHistory(t, submit, "memory_suggest", args, &receipt)
		}
	}
	if receipt.Status != "pending" || receipt.ID == "" {
		t.Fatal("verified proposal not pending")
	}
	var before shared.ProfilePage
	callHistory(t, outside, "memory_profile", toolArgs{}, &before)
	if strings.Contains(before.Body, "默认使用中文回答") {
		t.Fatal("pending preference reached the profile")
	}
	readMemoryJSON[shared.Proposal](t, "approve", receipt.ID)
	var after shared.ProfilePage
	callHistory(t, outside, "memory_profile", toolArgs{}, &after)
	if !strings.Contains(after.Body, "默认使用中文回答") || strings.Contains(after.Body, quote) {
		t.Fatal("approved preference missing or private source shared")
	}
}
