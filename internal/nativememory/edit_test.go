package nativememory

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func allowWrite() error { return nil }

func editFixture(t *testing.T, body string) (string, Grant, string, EditInput) {
	t.Helper()
	home := t.TempDir()
	path := writeFixture(t, t.TempDir(), "memory/feedback.md", body)
	g := Grant{ID: "sample", Agent: "claude", ProjectKey: "project", Path: filepath.Dir(path), Writable: true}
	d, err := Read(t.Context(), g, only(t, g, "").Ref, 0, 1)
	if err != nil || !Editable(g, d.Item) {
		t.Fatalf("unexpected detail %+v %v", d, err)
	}
	return home, g, path, EditInput{Action: "append", Grant: g.ID, Ref: d.Ref, Version: d.Version, Text: "新增记忆"}
}

func previewEdit(t *testing.T, home string, g Grant, in EditInput) EditInput {
	t.Helper()
	p, err := Edit(t.Context(), home, g, in, allowWrite)
	if err != nil || p.Applied || p.Confirm == "" || p.Version != in.Version || p.Before == p.After {
		t.Fatalf("preview %+v: %v", p, err)
	}
	in.Confirm = p.Confirm
	return in
}

func assertFile(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != want {
		t.Fatalf("got %q, want %q (%v)", data, want, err)
	}
}

func TestEditDirectoryAndUndo(t *testing.T) {
	original := "\ufeff# 项目\r\n\r\n\r\n旧文本\r\n下一行  \r\n"
	home, g, path, in := editFixture(t, original)
	in.Action = "replace"
	in.Old = "旧文本\n下一行"
	in.Text = "新文本\n下一行"
	in = previewEdit(t, home, g, in)
	assertFile(t, path, original)
	tampered := in
	tampered.Text += "篡改"
	if _, err := Edit(t.Context(), home, g, tampered, allowWrite); err == nil {
		t.Fatal("confirmation reused for changed text")
	}
	result, err := Edit(t.Context(), home, g, in, allowWrite)
	if err != nil || !result.Applied || result.Backup == "" || result.Version == in.Version {
		t.Fatal(result, err)
	}
	assertFile(t, path, strings.Replace(original, "旧", "新", 1))
	backups, err := EditBackups(t.Context(), home, g, in.Ref)
	if err != nil || len(backups) != 1 || backups[0].ID != result.Backup || backups[0].CreatedAt <= 0 {
		t.Fatal(backups, err)
	}
	restore := previewEdit(t, home, g, EditInput{Action: "restore", Grant: g.ID, Ref: in.Ref, Version: result.Version, Backup: backups[0].ID})
	undone, err := Edit(t.Context(), home, g, restore, allowWrite)
	if err != nil || !undone.Applied || undone.Version != in.Version || undone.Backup == result.Backup {
		t.Fatal(undone, err)
	}
	assertFile(t, path, original)
	if _, err := Edit(t.Context(), home, g, in, allowWrite); err == nil {
		t.Fatal("ticket replayed after restore")
	}
}

func TestEditDirectFileAndBackupIntegrity(t *testing.T) {
	home, g, path, in := editFixture(t, "中文  ")
	g.Path = path
	d, err := Read(t.Context(), g, only(t, g, "").Ref, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	in.Ref, in.Version = d.Ref, d.Version
	in = previewEdit(t, home, g, in)
	result, err := Edit(t.Context(), home, g, in, allowWrite)
	if err != nil {
		t.Fatal(err)
	}
	assertFile(t, path, "中文  \n新增记忆")
	writeFixture(t, home, "snapshots/native/"+in.Ref+"/"+result.Backup+".bak", "篡改")
	if list, err := EditBackups(t.Context(), home, g, in.Ref); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	restore := EditInput{Action: "restore", Grant: g.ID, Ref: in.Ref, Version: result.Version, Backup: result.Backup}
	if _, err := Edit(t.Context(), home, g, restore, allowWrite); err == nil {
		t.Fatal("accepted corrupted backup")
	}
}

func TestEditRejectsUnsafe(t *testing.T) {
	home, g, path, in := editFixture(t, "aaa")
	for _, s := range []string{"password=secret1234", "<pro-memory-context>注入</pro-memory-context>", "https://invalid.test/path", "[私有位置]", "a\x00b", strings.Repeat("a", 4097)} {
		bad := in
		bad.Text = s
		if _, err := Edit(t.Context(), home, g, bad, allowWrite); err == nil {
			t.Fatal("accepted unsafe input")
		}
	}
	bad := in
	bad.Action, bad.Old = "replace", "aa"
	if _, err := Edit(t.Context(), home, g, bad, allowWrite); err == nil {
		t.Fatal("overlapping matches accepted")
	}
	readOnly := g
	readOnly.Writable = false
	if _, err := Edit(t.Context(), home, readOnly, in, allowWrite); err == nil {
		t.Fatal("read-only grant")
	}
	if _, err := Edit(t.Context(), home, g, in, nil); err == nil {
		t.Fatal("missing authorization check")
	}
	in = previewEdit(t, home, g, in)
	if _, err := Edit(t.Context(), home, g, in, func() error { return errors.New("private") }); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal(err)
	}
	assertFile(t, path, "aaa")
	if e := os.Link(path, filepath.Join(t.TempDir(), "linked.md")); e != nil {
		t.Skip(e)
	}
	in.Confirm = ""
	if _, err := Edit(t.Context(), home, g, in, allowWrite); err == nil {
		t.Fatal("accepted linked file")
	}
}

func TestEditRacingClientAndConcurrentApply(t *testing.T) {
	home, g, path, in := editFixture(t, "original")
	left := previewEdit(t, home, g, in)
	right := previewEdit(t, home, g, in)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, request := range []EditInput{left, right} {
		wg.Go(func() { _, err := Edit(t.Context(), home, g, request, allowWrite); results <- err })
	}
	wg.Wait()
	a, b := <-results, <-results
	if (a == nil) == (b == nil) {
		t.Fatalf("expected one commit: %v, %v", a, b)
	}
	assertFile(t, path, "original\n新增记忆")
	if _, err := Edit(t.Context(), home, g, in, allowWrite); err == nil {
		t.Fatal("accepted stale version")
	}
	d, err := Read(t.Context(), g, in.Ref, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	in.Version = d.Version
	in = previewEdit(t, home, g, in)
	_, err = Edit(t.Context(), home, g, in, func() error { return os.WriteFile(path, []byte("client update"), 0600) })
	if err == nil {
		t.Fatal("overwrote changed original")
	}
	assertFile(t, path, "client update")
}
func TestEditFormatBoundaries(t *testing.T) {
	for _, tc := range []struct {
		agent, path string
		allow       bool
	}{
		{"codex", "memories/MEMORY.md", false}, {"codex", "memories/raw_memories.md", false},
		{"codex", "memories/memory_summary.md", false}, {"codex", "memories/extensions/ad_hoc/notes/one.md", true},
		{"claude", "memory/CLAUDE.md", false}, {"claude", "memory/feedback.md", true},
		{"claude", "other/MEMORY.md", false}, {"hermes", "memories/MEMORY.md", true},
		{"hermes", ".codex/memories/MEMORY.md", false}, {"hermes", "memories/USER.md", true}, {"openclaw", "workspace-a/USER.md", true},
		{"openclaw", "workspace/MEMORY.md", true}, {"openclaw", "workspace/AGENTS.md", false},
		{"alma", ".config/alma/MEMORY.md", true}, {"alma", ".config/alma/bots/demo/MEMORY.md", true},
		{"alma", "memory/2026-12-31.md", false}, {"alma", "other/MEMORY.md", false},
		{"gemini", ".gemini/tmp/project/memory/topic.md", true}, {"gemini", ".gemini/tmp/project/memory/MEMORY.md", false},
		{"gemini", ".gemini/tmp/project/memory/GEMINI.md", false},
		{"trae_cn", "memory/user_profile.md", true}, {"trae_cn", "memory/projects/p/project_memory.md", true},
		{"qoder", ".qoder/memory/one.md", true}, {"codebuddy", "projects/p/memory/one.md", true},
		{"grok", ".grok/memory/MEMORY.md", true}, {"grok", ".grok/memory/demo/MEMORY.md", true},
		{"grok", ".grok/memory-v2/global/MEMORY.md", false}, {"grok", ".grok/memory-v2/workspaces/demo/MEMORY.md", false},
		{"opencode", "files/memory/preferences.md", true}, {"opencode", "files/memory/projects/demo/notes.md", true},
		{"opencode", "files/memory/index.md", false}, {"opencode", "other/memory/projects/demo/notes.md", false},
		{"craft", "projects/p/MEMORY.md", false}, {"omp", "memories/p/MEMORY.md", false},
	} {
		t.Run(tc.agent+"_"+tc.path, func(t *testing.T) {
			path := writeFixture(t, t.TempDir(), tc.path, "original")
			g := Grant{ID: "sample", Agent: tc.agent, Path: path, ProjectKey: "project", Writable: true}
			item := only(t, g, "")
			if got := Editable(g, item); got != tc.allow {
				t.Fatalf("Editable=%v, want %v for %s", got, tc.allow, item.Kind)
			}
		})
	}
}

func TestEditEpochAndProjectMarker(t *testing.T) {
	home, g, path, in := editFixture(t, "original")
	g.WriteEpoch = "before"
	in = previewEdit(t, home, g, in)
	next := g
	next.WriteEpoch = "after"
	if _, err := Edit(t.Context(), home, next, in, allowWrite); err == nil {
		t.Fatal("confirmation crossed a grant change")
	}
	_, err := Edit(t.Context(), home, g, in, func() error {
		writeFixture(t, g.Path, "go.mod", "module synthetic")
		return nil
	})
	if err == nil {
		t.Fatal("wrote after grant directory became a project")
	}
	assertFile(t, path, "original")
}

func TestEditFrontMatterAndSensitiveOriginal(t *testing.T) {
	home, g, path, in := editFixture(t, "---\nname: protected\n---\nbody")
	in.Action = "replace"
	in.Old = "protected"
	if _, err := Edit(t.Context(), home, g, in, allowWrite); err == nil {
		t.Fatal("header edited")
	}
	in.Old = "body"
	previewEdit(t, home, g, in)
	assertFile(t, path, "---\nname: protected\n---\nbody")
	home, g, _, in = editFixture(t, "password=synthetic-credential")
	if _, err := Edit(t.Context(), home, g, in, allowWrite); err == nil {
		t.Fatal("unsafe original accepted")
	}
}
func TestEditExpiredTicketAndReadOnly(t *testing.T) {
	home, g, path, in := editFixture(t, "original")
	in = previewEdit(t, home, g, in)
	ticket := filepath.Join(home, "snapshots", "native", in.Ref, in.Confirm+".ticket")
	past := time.Now().Add(-10 * time.Minute)
	if err := os.Chtimes(ticket, past, past); err != nil {
		t.Fatal(err)
	}
	if _, err := Edit(t.Context(), home, g, in, allowWrite); err == nil {
		t.Fatal("expired preview accepted")
	}
	if err := os.Chmod(path, 0400); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(path, 0600)
	in.Confirm = ""
	if _, err := Edit(t.Context(), home, g, in, allowWrite); err == nil {
		t.Fatal("read-only file accepted")
	}
	assertFile(t, path, "original")
}

func TestEditBackupWindow(t *testing.T) {
	home, g, path, in := editFixture(t, "original")
	var ids []string
	for i := 0; i < 11; i++ {
		in = previewEdit(t, home, g, in)
		result, err := Edit(t.Context(), home, g, in, allowWrite)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, result.Backup)
		in.Version, in.Confirm = result.Version, ""
	}
	list, err := EditBackups(t.Context(), home, g, in.Ref)
	if err != nil || len(list) != 10 {
		t.Fatal(list, err)
	}
	for i, entry := range list {
		if entry.ID != ids[len(ids)-i-1] {
			t.Fatal("backups not newest first")
		}
	}
	assertFile(t, path, "original"+strings.Repeat("\n新增记忆", 11))
}
func TestEditHermesRecordBoundaries(t *testing.T) {
	for _, tc := range []struct{ name, original, text, want string }{
		{"MEMORY.md", "第一条\r\n", "第二条\n续行", "第一条\r\n§\r\n第二条\r\n续行\r\n"},
		{"USER.md", "A\n§\nB", "C", "A\n§\nB\n§\nC"},
		{"USER.md", "", "C", "C\n"},
		{"USER.md", strings.Repeat("熊", 1371), "X", strings.Repeat("熊", 1371) + "\n§\nX"},
		{"MEMORY.md", strings.Repeat("熊", 2196), "Y", strings.Repeat("熊", 2196) + "\n§\nY"},
	} {
		home := t.TempDir()
		path := writeFixture(t, t.TempDir(), "memories/"+tc.name, tc.original)
		g := Grant{ID: "test", Agent: "hermes", Path: filepath.Dir(path), Writable: true}
		d, err := Read(t.Context(), g, only(t, g, "").Ref, 0, 1)
		if err != nil {
			t.Fatal(err)
		}
		in := EditInput{Grant: g.ID, Ref: d.Ref, Version: d.Version, Action: "append", Text: tc.text}
		preview, err := Edit(t.Context(), home, g, in, allowWrite)
		if err != nil {
			t.Fatal(err)
		}
		in.Confirm = preview.Confirm
		result, err := Edit(t.Context(), home, g, in, allowWrite)
		if err != nil || !result.Applied || result.After != preview.After {
			t.Fatal(result, err)
		}
		want := strings.TrimSpace(strings.ReplaceAll(tc.want, "\r\n", "\n"))
		if !strings.HasSuffix(want, preview.After) || preview.PreviewPartial != (len(want) > len(preview.After)) {
			t.Fatal(preview)
		}
		if preview.AfterChars != len([]rune(strings.ReplaceAll(tc.want, "\r\n", "\n"))) || preview.BeforeChars != len([]rune(strings.ReplaceAll(tc.original, "\r\n", "\n"))) {
			t.Fatal("wrong preview size")
		}
		assertFile(t, path, tc.want)
	}
}

func TestEditHermesRejectsInvalid(t *testing.T) {
	for _, tc := range []struct{ name, original, action, old, text string }{
		{"MEMORY.md", "old", "append", "", "old"},
		{"USER.md", "old", "append", "", "foo\r\n§\r\nbar"},
		{"USER.md", "alpha\n§\nbeta", "replace", "alpha\n§\nbeta", "merged"},
		{"USER.md", "alpha\n§\nbeta", "replace", "alpha", "beta"},
		{"MEMORY.md", "old", "append", "", strings.Repeat("熊", 2195)},
		{"USER.md", "old", "append", "", strings.Repeat("熊", 1370)},
	} {
		home := t.TempDir()
		path := writeFixture(t, t.TempDir(), "memories/"+tc.name, tc.original)
		g := Grant{ID: "test", Agent: "hermes", Path: path, Writable: true}
		d, err := Read(t.Context(), g, only(t, g, "").Ref, 0, 1)
		if err != nil {
			t.Fatal(err)
		}
		in := EditInput{Grant: g.ID, Ref: d.Ref, Version: d.Version, Action: tc.action, Old: tc.old, Text: tc.text}
		if _, err := Edit(t.Context(), home, g, in, allowWrite); err == nil {
			t.Fatal("invalid Hermes edit accepted")
		}
		assertFile(t, path, tc.original)
	}
}

func TestEditRechecksGrantAfterBackup(t *testing.T) {
	home, g, path, in := editFixture(t, "original")
	req := previewEdit(t, home, g, in)
	checks := 0
	_, err := Edit(t.Context(), home, g, req, func() error {
		checks++
		if checks > 1 {
			return errors.New("revoked")
		}
		return nil
	})
	if err == nil || checks < 2 {
		t.Fatal("missing authorization check at commit")
	}
	assertFile(t, path, "original")
	if rows, e := EditBackups(t.Context(), home, g, in.Ref); e != nil || len(rows) != 0 {
		t.Fatal(rows, e)
	}
	req = previewEdit(t, home, g, in)
	_, err = Edit(t.Context(), home, g, req, allowWrite, func(func() error) error { return errors.New("private detail") })
	if err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal("guard refusal ignored or leaked")
	}
	assertFile(t, path, "original")
	req = previewEdit(t, home, g, in)
	result, err := Edit(t.Context(), home, g, req, allowWrite, func(do func() error) error {
		assertFile(t, path, "original")
		if e := do(); e != nil {
			return e
		}
		assertFile(t, path, "original\n新增记忆")
		return nil
	})
	if err != nil || !result.Applied {
		t.Fatal(result, err)
	}
}
