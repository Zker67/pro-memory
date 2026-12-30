package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/history"
	"github.com/Zker67/pro-memory/internal/shared"
)

func runMemoryCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	return captureStdout(t, func() error { return run(append([]string{"memory"}, args...)) })
}

func readMemoryJSON[T any](t *testing.T, args ...string) T {
	t.Helper()
	out, err := runMemoryCLI(t, append(args, "--json")...)
	if err != nil {
		t.Fatalf("memory %s: %v", args[0], err)
	}
	var v T
	if err := json.Unmarshal([]byte(out), &v); err != nil || strings.Contains(out, "PRIVATE") || strings.Contains(out, "syntheticCredential") {
		t.Fatalf("memory %s returned unsafe or invalid JSON: %v", args[0], err)
	}
	return v
}

func rejectMemoryCLI(t *testing.T, args ...string) {
	t.Helper()
	out, err := runMemoryCLI(t, args...)
	if err == nil || out != "" || strings.Contains(err.Error(), "PRIVATE") {
		t.Fatalf("memory %s accepted or echoed rejected input: %v", args[0], err)
	}
}

func memoryCLIFixture(t *testing.T) (home, dir, path string) {
	t.Helper()
	isolateDiscoveryEnvironment(t, t.TempDir())
	home, dir = historyCLIFixture(t)
	t.Chdir(dir)
	path = filepath.Join(t.TempDir(), "PRIVATE", "MEMORY.md")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("# 约定\n导出文件使用 UTC。请保留字段名称。\npassword=syntheticCredential\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return home, dir, path
}

func TestMemoryCLIHelpAndInvalidFlags(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	for _, args := range [][]string{{}, {"--help"}, {"suggest", "--help"}} {
		out, err := runMemoryCLI(t, args...)
		if err != nil || !strings.Contains(out, "--target-version") || !strings.Contains(out, "native-read") {
			t.Fatalf("missing help: %v", err)
		}
	}
	for _, args := range [][]string{
		{"search", "PRIVATE", "--limit", "0"}, {"native-list", "PRIVATE", "--grant", " "}, {"native-read", "PRIVATE", "--grant", "abc", "--chars", "4097"},
		{"find"}, {"find", "PRIVATE", "--limit", "21"}, {"find", "PRIVATE", "--all", "--scope", "project"}, {"find", "PRIVATE", "--all-projects", "--all"},
		{"trace"}, {"trace", "--message-id", "1"}, {"trace", "--session", "PRIVATE", "--id", "PRIVATE"}, {"trace", "--id", "PRIVATE", "--message-id", "1"},
		{"trace", "--session", "PRIVATE", "--message-id", "0"}, {"trace", "--id", "PRIVATE", "--limit", "21"}, {"native-read", "PRIVATE"},
		{"native-list", "--scan-offset", "1"}, {"native-list", "--agent", "codex", "--scan-offset", "1"},
		{"native-list", "--grant", "PRIVATE", "--scan-offset", "0"}, {"native-list", "--grant", "PRIVATE", "--scan-offset", "-1"},
		{"suggest", "PRIVATE", "--project", " "}, {"suggest", "PRIVATE", "--message-id", "PRIVATE"}, {"suggest", "PRIVATE", "--approve"},
		{"enable", "PRIVATE"}, {"grant", "codex"}, {"revoke", "PRIVATE", "extra"}, {"approve"}, {"proposals", "--offset", "-1"},
		{"settings", "--scope", "PRIVATE"}, {"sources", "--grant", "PRIVATE"}, {"search", "PRIVATE", "--scope"},
		{"status", "--all"}, {"unhide"}, {"unhide", "PRIVATE", "extra"}, {"unhide", "PRIVATE", "--scope", "all"},
	} {
		rejectMemoryCLI(t, args...)
	}
	if files, err := os.ReadDir(home); err != nil || len(files) != 0 {
		t.Fatal("invalid options or help created application state")
	}
}

func TestMemoryCLINativeAuthorizationAndWindows(t *testing.T) {
	home, _, path := memoryCLIFixture(t)
	internalPath := filepath.Join(home, "MEMORY.md")
	if err := os.WriteFile(internalPath, []byte("PRIVATE"), 0600); err != nil {
		t.Fatal(err)
	}
	rejectMemoryCLI(t, "grant", "codex", internalPath)
	if page := readMemoryJSON[shared.SourcePage](t, "sources"); len(page.Items) != 0 {
		t.Fatal("history authorization reused as a memory grant")
	}
	src := readMemoryJSON[shared.Source](t, "grant", "codex", path)
	if src.ID == "" || src.ProjectKey == "" || src.Agent != "codex" {
		t.Fatal("unexpected source identity")
	}
	if g := readMemoryJSON[shared.Source](t, "grant", "codex", path); g != src {
		t.Fatal("grant replay changed identity")
	}
	settings := readMemoryJSON[shared.Settings](t, "settings")
	if settings.Enabled || len(settings.Grants) != 1 || settings.Grants[0].ID != src.ID || settings.Grants[0].Path != "" {
		t.Fatal("unexpected default settings or raw path")
	}
	if other := readMemoryJSON[shared.SourcePage](t, "sources", "--project", filepath.Join(home, "outside")); len(other.Items) != 0 {
		t.Fatal("project grant leaked")
	}
	page := readMemoryJSON[shared.NativePage](t, "native-list", "--grant", src.ID, "导出", "--limit", "1")
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].Ref == "" {
		t.Fatalf("missing native item: %+v", page)
	}
	ref := page.Items[0].Ref
	head := readMemoryJSON[shared.NativeDetail](t, "native-read", ref, "--grant", src.ID, "--chars", "4")
	tail := readMemoryJSON[shared.NativeDetail](t, "native-read", "--grant", src.ID, ref, "--char-offset", strconv.Itoa(head.NextChar))
	if head.NextChar != 4 || len([]rune(head.Body)) != 4 || tail.NextChar != 0 || !strings.Contains(head.Body+tail.Body, "导出文件使用 UTC") {
		t.Fatal("native document budget or continuation failed")
	}
	out, err := runMemoryCLI(t, "native-read", ref, "--grant", src.ID, "--chars", "4")
	if err != nil || !strings.Contains(out, "--char-offset 4") || strings.Contains(out, "PRIVATE") {
		t.Fatal("unsafe or incomplete native view")
	}
	readMemoryJSON[any](t, "revoke", src.ID)
	rejectMemoryCLI(t, "native-read", ref, "--grant", src.ID)
	if page := readMemoryJSON[shared.SourcePage](t, "sources"); len(page.Items) != 0 {
		t.Fatal("revoked grant still available")
	}
}

func TestMemoryCLIReviewAndCorrection(t *testing.T) {
	home, _, _ := memoryCLIFixture(t)
	input := []string{"suggest", "导出文件使用 UTC", "--agent", "codex", "--evidence", "这个项目的导出文件使用 UTC", "--category", "decision"}
	rejectMemoryCLI(t, input...)
	readMemoryJSON[any](t, "enable")
	got := readMemoryJSON[shared.Receipt](t, input...)
	if got.ID == "" || got.Status != "pending" || readMemoryJSON[shared.Receipt](t, input...) != got {
		t.Fatal("suggestion did not stay pending or replay safely")
	}
	if readMemoryJSON[shared.FactPage](t, "search", "UTC").Total != 0 {
		t.Fatal("pending suggestion became effective")
	}
	if page := readMemoryJSON[shared.ProposalPage](t, "proposals", "--limit", "2"); page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != got.ID {
		t.Fatal("unexpected review queue")
	}
	rejectMemoryCLI(t, "approve", got.ID, "--project", filepath.Join(home, "outside"))
	p := readMemoryJSON[shared.Proposal](t, "approve", got.ID)
	if p.Status != "accepted" || p.FactID == "" {
		t.Fatal("approval did not produce an active fact")
	}
	page := readMemoryJSON[shared.FactPage](t, "search", "--id", p.FactID)
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].Version == "" {
		t.Fatal("missing active fact or version")
	}
	old := page.Items[0]
	correction := []string{"suggest", "导出文件使用本地时间", "--agent", "claude", "--evidence", "这个项目的导出文件使用本地时间", "--target-id", old.ID, "--target-version", old.Version}
	rejectMemoryCLI(t, correction[:len(correction)-2]...)
	next := readMemoryJSON[shared.Receipt](t, correction...)
	detail := readMemoryJSON[shared.Proposal](t, "proposal", next.ID)
	if detail.OldContent != old.Content || detail.Evidence == "" || detail.TargetVersion != old.Version || detail.Category != old.Category {
		t.Fatal("review lacks old value, version, category or evidence")
	}
	out, err := runMemoryCLI(t, "proposal", next.ID)
	if err != nil || !strings.Contains(out, detail.Evidence) || !strings.Contains(out, old.Content) || !strings.Contains(out, detail.Content) {
		t.Fatal("incomplete decision view")
	}
	newFact := readMemoryJSON[shared.Proposal](t, "approve", next.ID)
	if newFact.FactID == old.ID || readMemoryJSON[shared.FactPage](t, "search", "UTC").Total != 0 || readMemoryJSON[shared.FactPage](t, "search", "本地时间").Total != 1 {
		t.Fatal("supersession failed")
	}
	hit := readHistoryJSON[history.Results](t, "search", "导出格式", "--prompts-only", "--agent", "codex").Sessions[0]
	reject := readMemoryJSON[shared.Receipt](t, "suggest", "保留导出格式", "--session", hit.Ref, "--message-id", strconv.FormatInt(hit.MessageID, 10))
	if readMemoryJSON[shared.Proposal](t, "reject", reject.ID).Status != "rejected" || readMemoryJSON[shared.ProposalPage](t, "proposals", "--status", "rejected").Total != 1 {
		t.Fatal("missing rejected decision")
	}
	readMemoryJSON[any](t, "disable")
	rejectMemoryCLI(t, input...)
}

func TestMemoryCLIStaleNativeEvidence(t *testing.T) {
	_, _, path := memoryCLIFixture(t)
	readMemoryJSON[any](t, "enable")
	src := readMemoryJSON[shared.Source](t, "grant", "codex", path)
	doc := readMemoryJSON[shared.NativePage](t, "native-list", "--grant", src.ID).Items[0]
	p := readMemoryJSON[shared.Receipt](t, "suggest", "导出字段使用 UTC", "--native-grant", src.ID, "--native-ref", doc.Ref)
	if queue := readMemoryJSON[shared.ProposalPage](t, "proposals"); len(queue.Items) != 1 || queue.Items[0].Evidence != "" || queue.Items[0].NativeRef != "" {
		t.Fatal("queue preview exposed source evidence")
	}
	if detail := readMemoryJSON[shared.Proposal](t, "proposal", p.ID); detail.NativeRef != doc.Ref || !strings.Contains(detail.Evidence, "保留字段名称") {
		t.Fatal("missing verified native evidence")
	}
	if err := os.WriteFile(path, []byte("PRIVATE changed source"), 0600); err != nil {
		t.Fatal(err)
	}
	rejectMemoryCLI(t, "approve", p.ID)
	if detail := readMemoryJSON[shared.Proposal](t, "proposal", p.ID); detail.NativeRef != "" || strings.Contains(detail.Evidence, "保留字段名称") {
		t.Fatal("stale evidence remained visible")
	}
	if page := readMemoryJSON[shared.FactPage](t, "search", "UTC"); page.Total != 0 {
		t.Fatal("changed evidence was applied")
	}
	if out, err := runMemoryCLI(t, "reject", p.ID); err != nil || !strings.Contains(out, "rejected") || strings.Contains(out, "外部自述") {
		t.Fatalf("unsafe rejection response: %q %v", out, err)
	}
}
