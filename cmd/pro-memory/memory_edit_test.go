package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/shared"
)

func editableFixture(t *testing.T) (home, dir, path string, source shared.Source, detail shared.NativeDetail) {
	t.Helper()
	home, dir, _ = memoryCLIFixture(t)
	path = filepath.Join(t.TempDir(), "memory", "MEMORY.md")
	if err := os.Mkdir(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("导出记录使用 UTC。\n"), 0600); err != nil {
		t.Fatal(err)
	}
	source = readMemoryJSON[shared.Source](t, "grant", "claude", path)
	list := readMemoryJSON[shared.NativePage](t, "native-list", "--grant", source.ID)
	if len(list.Items) != 1 {
		t.Fatal("missing document")
	}
	detail = readMemoryJSON[shared.NativeDetail](t, "native-read", list.Items[0].Ref, "--grant", source.ID)
	if source.Writable || detail.Editable || !detail.CanEdit || detail.Version == "" {
		t.Fatal("unexpected initial grant or version")
	}
	return
}

func TestMemoryNativeEditAndRestore(t *testing.T) {
	home, dir, path, g, d := editableFixture(t)
	cs := mcpClient(t, home, dir, "2025-11-25", "--memory", "--native-write")
	other := mcpClient(t, home, filepath.Join(home, "outside"), "2025-11-25", "--memory", "--scope", "all", "--native-write")
	base := []string{"--grant", g.ID, "--ref", d.Ref}
	edit := append([]string{"native-edit"}, base...)
	args := append(edit, "--action", "replace", "--old", "UTC", "--text", "北京时间", "--version", d.Version)
	req := toolArgs{"grant": g.ID, "ref": d.Ref, "version": d.Version, "action": "replace", "old": "UTC", "text": "北京时间"}
	list := toolArgs{"grant": g.ID, "ref": d.Ref}
	assertFile := func(want string) {
		t.Helper()
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("unexpected external document update: %v", err)
		}
	}
	const original = "导出记录使用 UTC。\n"
	rejectMemoryCLI(t, args...)
	callHistory(t, cs, "memory_native_edit", req, nil)
	callHistory(t, cs, "memory_native_backups", list, nil)
	if src := readMemoryJSON[shared.Source](t, "native-access", "--grant", g.ID, "--write"); !src.Writable {
		t.Fatal("write not granted")
	}
	callHistory(t, other, "memory_native_edit", req, nil)
	callHistory(t, other, "memory_native_backups", list, nil)
	var current shared.NativeDetail
	callHistory(t, cs, "memory_native_read", list, &current)
	if !current.Editable || current.Version != d.Version {
		t.Fatal("MCP did not observe write policy change")
	}
	preview := readMemoryJSON[shared.EditResult](t, args...)
	if preview.Applied || preview.Confirm == "" || preview.BeforeChars <= 0 || preview.AfterChars <= preview.BeforeChars || !strings.Contains(preview.After, "北京时间") {
		t.Fatal("incomplete preview")
	}
	assertFile(original)
	req["confirm"] = preview.Confirm
	var applied shared.EditResult
	callHistory(t, cs, "memory_native_edit", req, &applied)
	if !applied.Applied || applied.Backup == "" || applied.Version == d.Version {
		t.Fatal("cross-transport confirmation failed")
	}
	assertFile("导出记录使用 北京时间。\n")
	callHistory(t, cs, "memory_native_edit", req, nil)
	rejectMemoryCLI(t, args...)
	var backups shared.BackupPage
	callHistory(t, cs, "memory_native_backups", list, &backups)
	if len(backups.Items) != 1 || backups.Items[0].ID != applied.Backup {
		t.Fatal("backup missing")
	}
	local := readMemoryJSON[shared.BackupPage](t, append([]string{"native-backups"}, base...)...)
	if len(local.Items) != 1 || local.Items[0].ID != applied.Backup {
		t.Fatal("CLI backup mismatch")
	}
	restore := toolArgs{"grant": g.ID, "ref": d.Ref, "version": applied.Version, "action": "restore", "backup": applied.Backup}
	var restorePreview shared.EditResult
	callHistory(t, cs, "memory_native_edit", restore, &restorePreview)
	if restorePreview.Applied || restorePreview.Confirm == "" {
		t.Fatal("restore must be confirmed")
	}
	assertFile("导出记录使用 北京时间。\n")
	restored := readMemoryJSON[shared.EditResult](t, append(edit, "--version", applied.Version, "--action", "restore", "--backup", applied.Backup, "--confirm", restorePreview.Confirm)...)
	if !restored.Applied || restored.Version != d.Version {
		t.Fatal("restore failed")
	}
	assertFile(original)
	req = toolArgs{"grant": g.ID, "ref": d.Ref, "version": restored.Version, "action": "append", "text": "时间格式为 ISO。"}
	var pending shared.EditResult
	callHistory(t, cs, "memory_native_edit", req, &pending)
	req["confirm"] = pending.Confirm
	if src := readMemoryJSON[shared.Source](t, "native-access", "--grant", g.ID, "--read-only"); src.Writable {
		t.Fatal("failed to disable write")
	}
	callHistory(t, cs, "memory_native_edit", req, nil)
	callHistory(t, cs, "memory_native_backups", list, nil)
	assertFile(original)
	readMemoryJSON[shared.Source](t, "native-access", "--grant", g.ID, "--write")
	callHistory(t, cs, "memory_native_edit", req, nil)
	assertFile(original)
	if facts := readMemoryJSON[shared.FactPage](t, "search", "UTC"); facts.Total != 0 {
		t.Fatal("native write silently adopted a fact")
	}
}

func TestMemoryNativeRestoreWarning(t *testing.T) {
	var out strings.Builder
	result := shared.EditResult{Action: "restore", BeforeChars: 705, AfterChars: 920, PreviewPartial: true}
	if err := printMemory(&out, result); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"705", "920", "整份文件", "部分内容", "尚未写入"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing restore warning: %s", want)
		}
	}
}

func TestMemoryNativeAdopt(t *testing.T) {
	_, _, path, g, d := editableFixture(t)
	args := []string{"native-adopt", "--grant", g.ID, "--ref", d.Ref, "--scope", "project", "--category", "fact", "--content", "导出记录使用 UTC。", "--version"}
	rejectMemoryCLI(t, append(args, "PRIVATE")...)
	got := readMemoryJSON[shared.Entry](t, append(args, d.Version)...)
	if got.ID == "" || got.Scope != "project" || got.Content != "导出记录使用 UTC。" {
		t.Fatal("adoption missing")
	}
	if facts := readMemoryJSON[shared.FactPage](t, "search", "--id", got.ID); facts.Total != 1 {
		t.Fatal("adoption not visible in search")
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "导出记录使用 UTC。\n" {
		t.Fatal("adoption changed native document")
	}
}
