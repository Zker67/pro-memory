package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/shared"
)

func TestMemoryAutomaticSourcesAcrossTransports(t *testing.T) {
	home, dir, _ := memoryCLIFixture(t)
	profile := t.TempDir()
	isolateDiscoveryEnvironment(t, profile)
	path := filepath.Join(profile, ".hermes", "memories", "MEMORY.md")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	const body = "合成标记 账单使用北斗格式。"
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	// No discover call or explicit grant. The same server must observe
	// live changes to visibility without restarting or leaking local paths.
	cs := mcpClientWithProfile(t, home, profile, dir, "2025-11-25", "--memory")
	if names := memoryMCPNames(t, cs); names["memory_discover"] || names["memory_native_edit"] || names["memory_unhide"] {
		t.Fatal("unexpected native management capability")
	}
	var hits shared.FindPage
	find := toolArgs{"source": "native", "query": "北斗", "agent": "hermes"}
	callHistory(t, cs, "memory_find", find, &hits)
	if len(hits.Items) != 1 || hits.Items[0].Grant == "" || hits.Items[0].Ref == "" || !strings.Contains(hits.Items[0].Snippet, "北斗") {
		t.Fatalf("missing automatic match: %+v", hits)
	}
	if local := readMemoryJSON[shared.FindPage](t, "find", "北斗", "--source", "native", "--agent", "hermes"); !reflect.DeepEqual(local, hits) {
		t.Fatal("automatic CLI/MCP find mismatch")
	}
	grant, ref := hits.Items[0].Grant, hits.Items[0].Ref
	var remote shared.SourcePage
	callHistory(t, cs, "memory_sources", toolArgs{}, &remote)
	sources := readMemoryJSON[shared.SourcePage](t, "sources")
	if !reflect.DeepEqual(sources, remote) {
		t.Fatal("inconsistent automatic inventory")
	}
	var selected shared.SourcePage
	callHistory(t, cs, "memory_sources", toolArgs{"agent": "hermes"}, &selected)
	if local := readMemoryJSON[shared.SourcePage](t, "sources", "--agent", "hermes"); !reflect.DeepEqual(local, selected) || len(local.Items) != 1 || local.Items[0].ID != grant {
		t.Fatal("agent filter lost the source ID")
	}
	var source shared.Source
	for _, row := range sources.Items {
		if row.ID == grant {
			source = row
		}
	}
	if !source.Automatic || source.Writable || source.Agent != "hermes" {
		t.Fatalf("expected read-only automatic source: %+v", source)
	}
	if text, err := runMemoryCLI(t, "sources"); err != nil || !strings.Contains(text, "自动发现") || !strings.Contains(text, grant) || strings.Contains(text, ".hermes") {
		t.Fatal("missing or unsafe automatic source label")
	}
	var raw any
	callHistory(t, cs, "memory_sources", toolArgs{}, &raw)
	encoded, _ := json.Marshal(raw)
	if strings.Contains(string(encoded), `"path"`) || strings.Contains(string(encoded), ".hermes") || strings.Contains(string(encoded), body) {
		t.Fatal("source metadata exposed a path or body")
	}
	var listing shared.NativePage
	callHistory(t, cs, "memory_native_list", toolArgs{"agent": "hermes"}, &listing)
	if len(listing.Items) != 1 || listing.Items[0].Grant != grant || listing.Items[0].Ref != ref || listing.Items[0].Snippet != "" {
		t.Fatalf("expected metadata only: %+v", listing)
	}
	read := toolArgs{"grant": grant, "ref": ref, "chars": 4}
	var detail shared.NativeDetail
	callHistory(t, cs, "memory_native_read", read, &detail)
	if detail.Body != "合成标记" || detail.Editable || detail.NextChar != 4 || detail.Version == "" {
		t.Fatal("automatic read lost bounds or granted write")
	}
	if local := readMemoryJSON[shared.NativeDetail](t, "native-read", ref, "--grant", grant, "--chars", "4"); !reflect.DeepEqual(local, detail) {
		t.Fatal("native-read did not accept automatic reference")
	}
	// Even the explicitly enabled MCP edit capability cannot write a
	// source without the independent local write switch.
	writer := mcpClientWithProfile(t, home, profile, dir, "2025-11-25", "--memory", "--native-write", "--discover")
	edit := toolArgs{"grant": grant, "ref": ref, "version": detail.Version, "action": "append", "text": "未经确认"}
	callHistory(t, writer, "memory_native_edit", edit, nil)
	rejectMemoryCLI(t, "native-edit", "--grant", grant, "--ref", ref, "--version", detail.Version, "--action", "append", "--text", "未经确认")
	if enabled := readMemoryJSON[shared.Source](t, "native-access", "--grant", grant, "--write"); !enabled.Writable || enabled.ID != grant {
		t.Fatal("explicit write permission changed automatic identity or remained inactive")
	}
	var preview shared.EditResult
	callHistory(t, writer, "memory_native_edit", edit, &preview)
	if preview.Confirm == "" || preview.Applied {
		t.Fatal("expected preview only")
	}
	edit["confirm"] = preview.Confirm
	if !readMemoryJSON[memoryRevocation](t, "revoke", grant).Revoked {
		t.Fatal("missing revocation receipt")
	}
	callHistory(t, cs, "memory_native_read", read, nil)
	callHistory(t, cs, "memory_native_list", toolArgs{"grant": grant}, nil)
	callHistory(t, writer, "memory_native_edit", edit, nil)
	rejectMemoryCLI(t, "native-read", ref, "--grant", grant)
	var hidden shared.FindPage
	callHistory(t, cs, "memory_find", find, &hidden)
	if len(hidden.Items) != 0 {
		t.Fatal("hidden source reappeared in unified search")
	}
	var diagnostic publicDiscovery
	callHistory(t, writer, "memory_discover", toolArgs{"agent": "hermes"}, &diagnostic)
	if len(diagnostic.Items) != 1 || !diagnostic.Items[0].Hidden || diagnostic.Items[0].Grant != "" {
		t.Fatal("diagnostics did not distinguish a hidden source from a readable one")
	}
	status := readMemoryJSON[memorySettings](t, "status")
	if !reflect.DeepEqual(status, readMemoryJSON[memorySettings](t, "settings")) || len(status.Hidden) != 1 || status.Hidden[0].ID == "" {
		t.Fatalf("missing hidden source: %+v", status)
	}
	for _, s := range status.Grants {
		if s.ID == grant {
			t.Fatal("hidden ID still readable")
		}
	}
	text, err := runMemoryCLI(t, "status")
	if err != nil || !strings.Contains(text, status.Hidden[0].ID) || !strings.Contains(text, "memory unhide") || strings.Contains(text, ".hermes") {
		t.Fatal("missing or unsafe recovery hint")
	}
	rejectMemoryCLI(t, "unhide", "PRIVATE")
	if !readMemoryJSON[memoryRestoration](t, "unhide", status.Hidden[0].ID).Restored {
		t.Fatal("missing restoration receipt")
	}
	var restored shared.FindPage
	callHistory(t, cs, "memory_find", find, &restored)
	if len(restored.Items) != 1 || !strings.Contains(restored.Items[0].Snippet, "北斗") || restored.Items[0].Grant == grant || restored.Items[0].Ref == ref {
		t.Fatal("restored source did not reappear")
	}
	callHistory(t, cs, "memory_native_read", read, nil)
	callHistory(t, writer, "memory_native_edit", edit, nil)
	var restoredDetail shared.NativeDetail
	callHistory(t, cs, "memory_native_read", toolArgs{"grant": restored.Items[0].Grant, "ref": restored.Items[0].Ref, "chars": 4}, &restoredDetail)
	if restoredDetail.Editable || restoredDetail.Body != detail.Body {
		t.Fatal("restore revived write access or changed contents")
	}
	if after := readMemoryJSON[memorySettings](t, "status"); len(after.Hidden) != 0 {
		t.Fatal("restored source still hidden")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != body {
		t.Fatal("source management changed external contents")
	}
}

func TestMemoryDisconnectedWriteSwitch(t *testing.T) {
	home, dir, _ := memoryCLIFixture(t)
	profile := t.TempDir()
	isolateDiscoveryEnvironment(t, profile)
	path := filepath.Join(profile, ".hermes", "memories", "MEMORY.md")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("独立测试来源"), 0600); err != nil {
		t.Fatal(err)
	}
	page := readMemoryJSON[shared.SourcePage](t, "sources")
	if len(page.Items) != 1 || !page.Items[0].Automatic {
		t.Fatalf("unexpected synthetic inventory: %+v", page)
	}
	id := page.Items[0].ID
	readMemoryJSON[shared.Source](t, "native-access", "--grant", id, "--write")
	if err := os.Rename(path, path+".offline"); err != nil {
		t.Fatal(err)
	}
	status := readMemoryJSON[memorySettings](t, "status")
	if len(status.Grants) != 0 || len(status.Disconnected) != 1 || status.Disconnected[0].ID != id {
		t.Fatalf("missing disconnected write switch: %+v", status)
	}
	if text, err := runMemoryCLI(t, "status"); err != nil || !strings.Contains(text, id) || !strings.Contains(text, "--read-only") || strings.Contains(text, ".hermes") {
		t.Fatal("missing local read-only switch or exposed location")
	}
	cs := mcpClientWithProfile(t, home, profile, dir, "2025-11-25", "--memory", "--native-write")
	var result json.RawMessage
	callHistory(t, cs, "memory_sources", toolArgs{}, &result)
	if strings.Contains(string(result), id) || strings.Contains(string(result), "disconnected") {
		t.Fatal("MCP exposed disconnected settings")
	}
	rejectMemoryCLI(t, "native-access", "--grant", id, "--write")
	if disabled := readMemoryJSON[shared.Source](t, "native-access", "--grant", id, "--read-only"); disabled.Writable {
		t.Fatal("offline switch remained active")
	}
	if after := readMemoryJSON[memorySettings](t, "status"); len(after.Disconnected) != 0 {
		t.Fatal("disabled switch still listed as disconnected")
	}
	if err := os.Rename(path+".offline", path); err != nil {
		t.Fatal(err)
	}
	callHistory(t, cs, "memory_sources", toolArgs{}, &page)
	if len(page.Items) != 1 || page.Items[0].Writable {
		t.Fatal("reconnecting restored write access")
	}
}
