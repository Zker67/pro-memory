package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/shared"
)

func TestMemoryNativeCapabilityFlags(t *testing.T) {
	home, dir, _ := memoryCLIFixture(t)
	for _, flag := range []string{"--discover", "--native-write"} {
		if err := cmdMCP(home, []string{"--suggest", flag}); err == nil {
			t.Fatalf("%s accepted without --memory", flag)
		}
		cs := mcpClient(t, home, dir, "2025-11-25", "--memory", flag)
		tools := memoryMCPNames(t, cs)
		if tools["memory_discover"] != (flag == "--discover") || tools["memory_native_edit"] != (flag == "--native-write") ||
			tools["memory_native_backups"] != (flag == "--native-write") || len(tools) != map[string]int{"--discover": 8, "--native-write": 9}[flag] {
			t.Fatalf("unexpected capabilities for %s: %v", flag, tools)
		}
	}
	for _, args := range [][]string{
		{"grant", "--candidate", "PRIVATE", "codex", "file"},
		{"grant", "--candidate", "PRIVATE", "--also-project", dir},
		{"discover", "--limit", "101"}, {"discover", "--offset", "-1"},
		{"native-access", "--grant", "PRIVATE"}, {"native-access", "--grant", "PRIVATE", "--write", "--read-only"},
		{"native-access", "--grant", "PRIVATE", "--write", "--all"}, {"native-read", "PRIVATE", "--grant", "x", "--scope", "global"},
		{"native-backups", "--grant", "PRIVATE"}, {"native-edit", "--grant", "PRIVATE", "--action", "append", "--text", "x"},
		{"native-adopt", "--grant", "PRIVATE", "--content", "x"}, {"sources", "--scope", "project", "--all"},
	} {
		rejectMemoryCLI(t, args...)
	}
}

func isolateDiscoveryEnvironment(t *testing.T, home string) {
	t.Helper()
	for _, key := range strings.Fields("HOME USERPROFILE APPDATA LOCALAPPDATA") {
		t.Setenv(key, home)
	}
	// Never inherit a host account override or alias every client to the
	// same profile root. Each simulated client uses its normal subdirectory.
	for _, key := range strings.Fields("XDG_DATA_HOME XDG_CONFIG_HOME OPENCLAW_HOME CODEX_HOME CLAUDE_CONFIG_DIR GEMINI_CLI_HOME HERMES_HOME OPENCLAW_STATE_DIR ZCODE_STORAGE_DIR PI_CODING_AGENT_DIR CODEBUDDY_CONFIG_DIR OPENCODE_CONFIG_DIR DSH_HOME KIMI_CODE_HOME QODER_CONFIG_DIR") {
		t.Setenv(key, "")
	}
}

func isolatedDiscovery(t *testing.T) (home, dir, path string) {
	t.Helper()
	home, _, _ = memoryCLIFixture(t)
	isolateDiscoveryEnvironment(t, home)
	dir = t.TempDir()
	t.Chdir(dir)
	path = filepath.Join(dir, ".cursorrules")
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("PRIVATE candidate body"), 0600); err != nil {
		t.Fatal(err)
	}
	return
}

func TestMemoryNativeDiscovery(t *testing.T) {
	home, dir, path := isolatedDiscovery(t)
	local := readMemoryJSON[shared.DiscoveryPage](t, "discover", "--agent", "cursor", "--limit", "100")
	if len(local.Items) != 1 || local.Items[0].ID == "" || local.Items[0].Path != path || !local.Items[0].ProjectOnly {
		t.Fatalf("expected one project candidate: %+v", local)
	}
	id := local.Items[0].ID
	cs := mcpClient(t, home, dir, "2025-11-25", "--memory", "--discover")
	var public map[string]any
	callHistory(t, cs, "memory_discover", toolArgs{"agent": "cursor", "limit": 50}, &public)
	raw, _ := json.Marshal(public)
	if !strings.Contains(string(raw), id) || strings.Contains(string(raw), "PRIVATE") || strings.Contains(string(raw), ".cursorrules") ||
		strings.Contains(string(raw), `"path"`) || strings.Contains(string(raw), `"label"`) {
		t.Fatalf("unexpected candidate metadata: %s", raw)
	}
	callHistory(t, cs, "memory_discover", toolArgs{"agent": "cursor", "path": "PRIVATE"}, nil)
	callHistory(t, cs, "memory_discover", toolArgs{"agent": "cursor", "limit": 51}, nil)
	callHistory(t, cs, "memory_native_list", toolArgs{"grant": id}, nil)
	before := readMemoryJSON[shared.SourcePage](t, "sources")
	rejectMemoryCLI(t, "grant", "--candidate", id, "--scope", "global")
	if got := readMemoryJSON[shared.SourcePage](t, "sources"); !reflect.DeepEqual(got, before) {
		t.Fatal("invalid global grant changed visible sources")
	}
	for _, s := range before.Items {
		if !s.Automatic || s.Writable || s.ProjectKey == "" {
			t.Fatal("candidate became a manual, global or writable source without approval")
		}
	}
	grant := readMemoryJSON[shared.Source](t, "grant", "--candidate", id)
	if grant.ID == "" || grant.Writable || grant.Agent != "cursor" || grant.ProjectKey == "" {
		t.Fatalf("invalid grant: %+v", grant)
	}
	var entries shared.NativePage
	callHistory(t, cs, "memory_native_list", toolArgs{"grant": grant.ID}, &entries)
	if len(entries.Items) != 1 || entries.Items[0].Kind != "instruction" || entries.Items[0].Editable {
		t.Fatal("unexpected rule access")
	}
	readMemoryJSON[any](t, "revoke", grant.ID)
	claude := filepath.Join(dir, "CLAUDE.local.md")
	if err := os.WriteFile(claude, []byte("PRIVATE project rule"), 0600); err != nil {
		t.Fatal(err)
	}
	second := readMemoryJSON[shared.DiscoveryPage](t, "discover", "--agent", "claude")
	if len(second.Items) != 1 {
		t.Fatal("missing second project candidate")
	}
	before = readMemoryJSON[shared.SourcePage](t, "sources")
	rejectMemoryCLI(t, "grant", "--candidate", id, "--candidate", "PRIVATE")
	if got := readMemoryJSON[shared.SourcePage](t, "sources"); !reflect.DeepEqual(before, got) {
		t.Fatal("partial candidate selection was authorized")
	}
	many := readMemoryJSON[shared.SourcePage](t, "grant", "--candidate", id, "--candidate", second.Items[0].ID)
	if len(many.Items) != 2 || many.Items[0].ID == many.Items[1].ID {
		t.Fatal("bulk grant did not preserve independent grants")
	}
	for _, source := range many.Items {
		readMemoryJSON[any](t, "revoke", source.ID)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	rejectMemoryCLI(t, "grant", "--candidate", id)
}

func TestMemoryNativeCrossProject(t *testing.T) {
	home, dir, path := memoryCLIFixture(t)
	other := filepath.Join(home, "outside")
	grant := readMemoryJSON[shared.Source](t, "grant", "codex", path, "--project", other)
	if got := readMemoryJSON[shared.SourcePage](t, "sources", "--all-projects"); len(got.Items) != 0 {
		t.Fatal("realm included external project")
	}
	sources := readMemoryJSON[shared.SourcePage](t, "sources", "--all")
	if !slices.Equal(sources.Items, []shared.Source{grant}) {
		t.Fatal("all omitted authorized project")
	}
	items := readMemoryJSON[shared.NativePage](t, "native-list", "导出", "--all")
	if len(items.Items) != 1 || items.Items[0].Grant != grant.ID {
		t.Fatal("all omitted native result")
	}
	ref := items.Items[0].Ref
	read := []string{"native-read", ref, "--grant", grant.ID}
	rejectMemoryCLI(t, read...)
	detail := readMemoryJSON[shared.NativeDetail](t, append(read, "--scope", "all")...)
	found := readMemoryJSON[shared.FindPage](t, "find", "导出", "--source", "native", "--all")
	if len(found.Items) != 1 || found.Items[0].Ref != ref || found.Items[0].Grant != grant.ID {
		t.Fatal("unified search missed foreign source")
	}
	text, err := runMemoryCLI(t, "find", "导出", "--source", "native", "--all")
	if err != nil || detail.Reference == "" || !strings.Contains(text, detail.Reference) || !strings.Contains(text, "memory native-read "+ref+" --grant "+grant.ID+" --scope all") {
		t.Fatal("read hint lost scope")
	}
	cs := mcpClient(t, home, dir, "2025-11-25", "--memory", "--scope", "all", "--native-write")
	var remote shared.NativeDetail
	callHistory(t, cs, "memory_native_read", toolArgs{"grant": grant.ID, "ref": ref}, &remote)
	if !reflect.DeepEqual(remote, detail) {
		t.Fatal("CLI/MCP mismatch")
	}
	var matches shared.FindPage
	callHistory(t, cs, "memory_find", toolArgs{"source": "native", "query": "导出"}, &matches)
	if !reflect.DeepEqual(found, matches) {
		t.Fatal("CLI/MCP search mismatch")
	}
	callHistory(t, cs, "memory_native_read", toolArgs{"grant": grant.ID, "ref": ref, "scope": "realm"}, nil)
	callHistory(t, cs, "memory_native_list", toolArgs{"grant": grant.ID, "scope": "project"}, nil)
	narrow := mcpClient(t, home, dir, "2025-11-25", "--memory")
	callHistory(t, narrow, "memory_sources", toolArgs{"scope": "all"}, nil)
	callHistory(t, narrow, "memory_native_read", toolArgs{"grant": grant.ID, "ref": ref, "scope": "all"}, nil)
	callHistory(t, narrow, "memory_native_list", toolArgs{"scope": "all"}, nil)
	rejectMemoryCLI(t, "native-access", "--grant", grant.ID, "--write")
	readMemoryJSON[any](t, "revoke", grant.ID, "--project", other)
	callHistory(t, cs, "memory_native_read", toolArgs{"grant": grant.ID, "ref": ref}, nil)
}
