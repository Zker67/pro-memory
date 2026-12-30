package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/history"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/shared"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestMemoryFindBothTransportsAndScope(t *testing.T) {
	home, dir, path := memoryCLIFixture(t)
	if _, err := captureStdout(t, func() error { return run([]string{"add", "导出格式统一用 UTC"}) }); err != nil {
		t.Fatal(err)
	}
	if _, err := store.WriteBoundedMarkdown(store.GlobalProfilePath(home), "导出结果优先使用文字说明。", 10); err != nil {
		t.Fatal(err)
	}
	grant := readMemoryJSON[shared.Source](t, "grant", "codex", path)
	other := filepath.Join(home, "outside")
	foreign := readMemoryJSON[shared.Source](t, "grant", "codex", path, "--project", other)
	cs := mcpClient(t, home, dir, "2025-11-25", "--memory")
	var remote shared.FindPage
	callHistory(t, cs, "memory_find", toolArgs{"query": "导出"}, &remote)
	local := readMemoryJSON[shared.FindPage](t, "find", "导出")
	if !reflect.DeepEqual(local, remote) || len(remote.Unavailable) > 0 || remote.Scope != "project" {
		t.Fatalf("CLI/MCP mismatch, unavailable sources or wrong scope: %+v / %+v", local, remote)
	}
	sources := map[string]bool{}
	for _, hit := range remote.Items {
		sources[hit.Source] = true
		switch hit.Source {
		case "native":
			if hit.Grant != grant.ID || hit.Ref == "" || hit.Grant == foreign.ID || !strings.Contains(hit.Snippet, "导出") {
				t.Fatalf("wrong native hit: %+v", hit)
			}
		case "history":
			if hit.Agent == "gemini" || hit.MessageID <= 0 || hit.Session == "" {
				t.Fatalf("wrong history scope or missing reference: %+v", hit)
			}
		case "fact":
			if hit.ID == "" || hit.Version == "" {
				t.Fatalf("missing fact identity: %+v", hit)
			}
		}
	}
	for _, source := range []string{"profile", "fact", "native", "history"} {
		if !sources[source] {
			t.Fatalf("missing %s hits: %+v", source, remote)
		}
	}
	var own shared.FindPage
	callHistory(t, cs, "memory_find", toolArgs{"query": "导出", "source": "memory"}, &own)
	cliOwn := readMemoryJSON[shared.FindPage](t, "find", "导出", "--source", "memory")
	if !reflect.DeepEqual(own, cliOwn) || len(own.Items) != 2 || own.Items[0].Source != "fact" || own.Items[1].Source != "profile" {
		t.Fatalf("memory must return facts and profile only, consistently: %+v / %+v", own, cliOwn)
	}
	var combined []shared.FindHit
	for offset := 0; offset < len(local.Items); offset += 2 {
		var page shared.FindPage
		callHistory(t, cs, "memory_find", toolArgs{"query": "导出", "limit": 2, "offset": offset}, &page)
		combined = append(combined, page.Items...)
		if len(combined) < len(local.Items) && page.NextOffset != len(combined) || len(combined) == len(local.Items) && page.NextOffset != 0 {
			t.Fatalf("invalid continuation %d after %d", page.NextOffset, len(combined))
		}
	}
	if !reflect.DeepEqual(combined, local.Items) {
		t.Fatal("pagination changed the mixed hit ordering")
	}
	if page := readMemoryJSON[shared.FindPage](t, "find", "导出", "--offset", strconv.Itoa(int(^uint(0)>>1))); len(page.Items) != 0 || page.NextOffset != 0 {
		t.Fatal("large offset should yield an empty page")
	}
	if text, err := runMemoryCLI(t, "find", "导出"); err != nil || !strings.Contains(text, "history context") || !strings.Contains(text, "memory profile") || !strings.Contains(text, grant.ID) || !strings.Contains(text, "memory search --id") || strings.Contains(text, "PRIVATE") {
		t.Fatalf("missing continuation or unsafe output %q %v", text, err)
	}
	for _, args := range []toolArgs{{"query": "导出", "scope": "all"}, {"query": "导出", "scope": "realm"}, {"query": "导出", "project": other}, {"query": "导出", "source": "unknown"}, {"query": "导出", "limit": 21}, {"query": " "}, {}} {
		callHistory(t, cs, "memory_find", args, nil)
	}
	cross := mcpClient(t, home, dir, "2025-11-25", "--memory", "--scope", "all")
	var expanded shared.FindPage
	callHistory(t, cross, "memory_find", toolArgs{"query": "导出", "agent": "gemini"}, &expanded)
	if len(expanded.Items) != 1 || expanded.Items[0].Agent != "gemini" || expanded.Items[0].Source != "history" || !reflect.DeepEqual(expanded, readMemoryJSON[shared.FindPage](t, "find", "导出", "--agent", "gemini", "--all")) {
		t.Fatalf("explicit all history + agent filter: %+v", expanded)
	}
	var narrowed shared.FindPage
	callHistory(t, cross, "memory_find", toolArgs{"query": "导出", "scope": "project", "agent": "gemini"}, &narrowed)
	if len(narrowed.Items) != 0 {
		t.Fatal("project scope was ignored")
	}
	var native shared.FindPage
	callHistory(t, cross, "memory_find", toolArgs{"query": "导出", "source": "native", "scope": "project"}, &native)
	if len(native.Items) != 1 || native.Items[0].Grant != grant.ID {
		t.Fatal("narrower scope ignored for native grants")
	}
	readMemoryJSON[any](t, "revoke", grant.ID)
	var revoked shared.FindPage
	callHistory(t, cross, "memory_find", toolArgs{"query": "导出", "source": "native", "scope": "project"}, &revoked)
	if len(revoked.Items) != 0 {
		t.Fatal("revoked grant returned from long-lived MCP search")
	}
}

func TestMemoryFindPagesAndProjectSource(t *testing.T) {
	home, _, path := memoryCLIFixture(t)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	const pattern = "<project>/CODEBUDDY.md"
	if err := os.WriteFile(filepath.Join(dir, "CODEBUDDY.md"), []byte("项目约束：导出后检查 PDF。"), 0600); err != nil {
		t.Fatal(err)
	}
	rejectMemoryCLI(t, "grant", "codebuddy", pattern, "--scope", "global")
	rejectMemoryCLI(t, "grant", "codebuddy", "<project>/../PRIVATE/MEMORY.md")
	grant := readMemoryJSON[shared.Source](t, "grant", "codebuddy", pattern)
	second := readMemoryJSON[shared.Source](t, "grant", "codex", path)
	all := readMemoryJSON[shared.NativePage](t, "native-list", "导出")
	if len(all.Items) != 2 || all.Total != 2 {
		t.Fatalf("missing aggregate entries: %+v", all)
	}
	byAgent := readMemoryJSON[shared.NativePage](t, "native-list", "导出", "--agent", "codebuddy")
	if len(byAgent.Items) != 1 || byAgent.Items[0].Grant != grant.ID || !strings.Contains(byAgent.Items[0].Snippet, "导出") {
		t.Fatalf("missing agent filter or snippet: %+v", byAgent)
	}
	cs := mcpClient(t, home, dir, "2025-11-25", "--memory")
	callHistory(t, cs, "memory_native_list", toolArgs{"agent": "codex", "grant": grant.ID}, nil)
	callHistory(t, cs, "memory_native_list", toolArgs{"agent": "PRIVATE"}, nil)
	rejectMemoryCLI(t, "native-list", "--agent", "codex", "--grant", grant.ID)
	var remote shared.NativePage
	callHistory(t, cs, "memory_native_list", toolArgs{"agent": "codebuddy", "query": "导出"}, &remote)
	if !reflect.DeepEqual(byAgent, remote) {
		t.Fatal("native list differs across transports")
	}
	withText, err := runMemoryCLI(t, "native-list", "导出")
	if err != nil || !strings.Contains(withText, grant.ID) || !strings.Contains(withText, second.ID) || !strings.Contains(withText, "检查 PDF") {
		t.Fatalf("missing grant or excerpt: %s %v", withText, err)
	}
	got := map[string]bool{}
	for i := 0; i < 2; i++ {
		var page shared.FindPage
		callHistory(t, cs, "memory_find", toolArgs{"query": "导出", "source": "native", "limit": 1, "offset": i}, &page)
		if !reflect.DeepEqual(page, readMemoryJSON[shared.FindPage](t, "find", "导出", "--source", "native", "--limit", "1", "--offset", strconv.Itoa(i))) || len(page.Items) != 1 || page.NextOffset != 1-i {
			t.Fatalf("page %d: %+v", i, page)
		}
		got[page.Items[0].Grant] = true
	}
	if !got[grant.ID] || !got[second.ID] {
		t.Fatal("duplicate or missing grant across pages")
	}
	if err := os.Rename(path, path+".hidden"); err != nil {
		t.Fatal(err)
	}
	var partial shared.FindPage
	callHistory(t, cs, "memory_find", toolArgs{"query": "导出", "source": "native"}, &partial)
	if len(partial.Unavailable) != 1 || partial.Unavailable[0] != "native" || len(partial.Items) != 1 || partial.Items[0].Grant != grant.ID {
		t.Fatalf("one missing file hid another grant or produced a silent miss: %+v", partial)
	}
}

func TestMemoryGrantMultipleProjects(t *testing.T) {
	home, _, _ := memoryCLIFixture(t)
	projects := t.TempDir()
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	makeProject := func(name, role, realm string) string {
		root := filepath.Join(projects, name)
		if err := os.MkdirAll(filepath.Join(root, ".git"), 0700); err != nil {
			t.Fatal(err)
		}
		if role != "" {
			id := project.Resolve(root)
			if _, err := st.UpsertProjectRecord(store.ProjectRecord{Key: id.Key, Name: id.Name, Root: id.Root, Role: role, Realm: realm}); err != nil {
				t.Fatal(err)
			}
		}
		return root
	}
	dir := makeProject("main", "project", "studio")
	t.Chdir(dir)
	first := makeProject("first", "project", "studio")
	second := makeProject("second", "project", "studio")
	foreign := makeProject("foreign", "project", "other")
	ref := makeProject("docs", "reference", "studio")
	unknown := makeProject("not-registered", "", "")
	missing := makeProject("unavailable", "project", "studio")
	for _, root := range []string{dir, first, second, foreign, ref, unknown} {
		if err := os.WriteFile(filepath.Join(root, "CODEBUDDY.md"), []byte("导出为 UTF-8"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Known project instructions can already be visible automatically.
	// A failed multi-project grant must leave those identities and the
	// per-project write policies untouched.
	before := map[string]shared.SourcePage{}
	for _, root := range []string{dir, first, second} {
		before[root] = readMemoryJSON[shared.SourcePage](t, "sources", "--project", root)
		for _, s := range before[root].Items {
			if !s.Automatic || s.Writable || s.ProjectKey != project.Resolve(root).Key {
				t.Fatal("unexpected initial project source")
			}
		}
	}
	base := []string{"grant", "codebuddy", "<project>/CODEBUDDY.md", "--project", dir, "--also-project", first}
	for _, dst := range []string{foreign, ref, unknown, missing, "relative"} {
		rejectMemoryCLI(t, append(base, "--also-project", dst)...)
	}
	rejectMemoryCLI(t, append(base, "--scope", "global")...)
	rejectMemoryCLI(t, "grant", "codebuddy", filepath.Join(dir, "CODEBUDDY.md"), "--also-project", first)
	for root, original := range before {
		if p := readMemoryJSON[shared.SourcePage](t, "sources", "--project", root); !reflect.DeepEqual(p, original) {
			t.Fatal("invalid batch partially applied")
		}
	}
	groups := readMemoryJSON[shared.SourcePage](t, append(base, "--also-project", second)...)
	if len(groups.Items) != 3 {
		t.Fatal("missing one or more grants")
	}
	ids := map[string]bool{}
	for _, root := range []string{dir, first, second} {
		p := readMemoryJSON[shared.SourcePage](t, "sources", "--project", root)
		if len(p.Items) != 1 || p.Items[0].ProjectKey != project.Resolve(root).Key || ids[p.Items[0].ID] {
			t.Fatalf("wrong project ownership or duplicate grant: %+v", p)
		}
		ids[p.Items[0].ID] = true
	}
	for _, item := range groups.Items {
		if !ids[item.ID] {
			t.Fatal("unrelated grant in multi-project receipt")
		}
	}
	readMemoryJSON[any](t, "revoke", readMemoryJSON[shared.SourcePage](t, "sources").Items[0].ID)
	if p := readMemoryJSON[shared.NativePage](t, "native-list", "--agent", "workbuddy"); len(p.Items) != 0 {
		t.Fatal("hidden project instructions reappeared through another client")
	}
	if p := readMemoryJSON[shared.NativePage](t, "native-list", "--project", first); len(p.Items) != 1 {
		t.Fatal("revocation propagated across projects")
	}
}

func TestMemoryNativeTraceStaleSource(t *testing.T) {
	home, dir, path := memoryCLIFixture(t)
	readMemoryJSON[any](t, "enable")
	g := readMemoryJSON[shared.Source](t, "grant", "codex", path)
	item := readMemoryJSON[shared.NativePage](t, "native-list", "--agent", "codex").Items[0]
	r := readMemoryJSON[shared.Receipt](t, "suggest", "导出使用 UTC", "--native-grant", g.ID, "--native-ref", item.Ref)
	f := readMemoryJSON[shared.Proposal](t, "approve", r.ID)
	cs := mcpClient(t, home, dir, "2025-11-25", "--memory")
	var evidence shared.TracePage
	callHistory(t, cs, "memory_trace", toolArgs{"id": f.FactID}, &evidence)
	if len(evidence.Items) != 1 || evidence.Items[0].Grant != g.ID || evidence.Items[0].Ref != item.Ref || evidence.Items[0].Kind != "native" {
		t.Fatalf("missing native evidence: %+v", evidence)
	}
	other := mcpClient(t, home, filepath.Join(home, "outside"), "2025-11-25", "--scope", "all", "--memory")
	var private shared.TracePage
	callHistory(t, other, "memory_trace", toolArgs{"id": f.FactID}, &private)
	if len(private.Items) != 0 || private.Unavailable != 0 {
		t.Fatal("evidence leaked to another project")
	}
	if err := os.WriteFile(path, []byte("PRIVATE replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	var stale shared.TracePage
	callHistory(t, cs, "memory_trace", toolArgs{"id": f.FactID}, &stale)
	if len(stale.Items) != 0 || stale.Unavailable != 1 {
		t.Fatal("changed source still presented as current evidence")
	}
	readMemoryJSON[any](t, "revoke", g.ID)
	if p := readMemoryJSON[shared.TracePage](t, "trace", "--id", f.FactID); len(p.Items) != 0 {
		t.Fatal("revoked evidence still visible")
	}
}

func TestMemoryTraceBothDirections(t *testing.T) {
	home, dir, _ := memoryCLIFixture(t)
	readMemoryJSON[any](t, "enable")
	hit := readHistoryJSON[history.Results](t, "search", "导出格式", "--agent", "codex", "--prompts-only").Sessions[0]
	msg := strconv.FormatInt(hit.MessageID, 10)
	submitted := readMemoryJSON[shared.Receipt](t, "suggest", "保留导出格式", "--session", hit.Ref, "--message-id", msg)
	if got := readMemoryJSON[shared.TracePage](t, "trace", "--session", hit.Ref, "--message-id", msg); len(got.Items) != 0 {
		t.Fatal("pending suggestion leaked")
	}
	fact := readMemoryJSON[shared.Proposal](t, "approve", submitted.ID)
	client := mcpClient(t, home, dir, "2025-11-25", "--memory", "--scope", "all")
	for _, tc := range []struct {
		args []string
		tool toolArgs
	}{
		{[]string{"trace", "--id", fact.FactID}, toolArgs{"id": fact.FactID}},
		{[]string{"trace", "--session", hit.Ref, "--message-id", msg}, toolArgs{"session": hit.Ref, "message_id": hit.MessageID}},
		{[]string{"trace", "--session", hit.Ref}, toolArgs{"session": hit.Ref}},
	} {
		local := readMemoryJSON[shared.TracePage](t, tc.args...)
		var remote shared.TracePage
		callHistory(t, client, "memory_trace", tc.tool, &remote)
		if len(local.Items) != 1 || !reflect.DeepEqual(local, remote) {
			t.Fatalf("trace mismatch %+v %+v", local, remote)
		}
		item := local.Items[0]
		if item.ID != fact.FactID || item.Session != hit.Ref || item.MessageID != hit.MessageID || item.Kind != "history" {
			t.Fatalf("incorrect evidence %+v", item)
		}
		text, err := runMemoryCLI(t, tc.args...)
		if err != nil || !strings.Contains(text, fact.FactID) || !strings.Contains(text, hit.Ref) {
			t.Fatalf("missing links: %s %v", text, err)
		}
	}
	for _, args := range []toolArgs{{}, {"id": fact.FactID, "session": hit.Ref}, {"message_id": hit.MessageID}, {"session": hit.Ref, "message_id": 0}, {"id": fact.FactID, "limit": 21}, {"id": fact.FactID, "scope": "all"}} {
		callHistory(t, client, "memory_trace", args, nil)
	}
}

func TestMemoryTraceContinuation(t *testing.T) {
	var text strings.Builder
	page := shared.TracePage{Items: []shared.TraceHit{
		{Kind: "history", ID: "example", Session: "h1_sample", MessageID: 17, CharOffset: 355, Snippet: "保留格式\x1b[31m"},
		{Kind: "batch", ID: "another", Session: "h1_next", MessageID: 23},
	}}
	if err := printMemory(&text, page); err != nil {
		t.Fatal(err)
	}
	got := text.String()
	if strings.Count(got, "--char-offset") != 1 || strings.Contains(got, "\x1b") {
		t.Fatalf("unsafe or incomplete evidence hint: %q", got)
	}
	for _, want := range []string{"history context 17", "--session h1_sample", "--scope project", "--char-offset 355"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in evidence hint: %q", want, got)
		}
	}
}
