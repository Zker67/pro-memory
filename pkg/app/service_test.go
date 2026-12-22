package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/syncer"
)

func openTest(t *testing.T) (*Service, string) {
	t.Helper()
	root := t.TempDir()
	svc, err := Open(Options{
		Home:      filepath.Join(root, "home"),
		HooksHome: filepath.Join(root, "user"),
		CLIPath:   filepath.Join(root, "bin", "pro-memory.exe"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	return svc, root
}

// gitRepo makes dir look like a Git repository, which is what a scan registers.
func gitRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func registerProject(t *testing.T, svc *Service, dir string) ProjectRecord {
	t.Helper()
	gitRepo(t, dir)
	rep, err := svc.ScanProjects(ScanRequest{Root: filepath.Dir(dir), Depth: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range rep.Discovered {
		if filepath.Base(it.Root) == filepath.Base(dir) {
			rec, err := svc.st.GetProjectByKey(it.Key)
			if err != nil {
				t.Fatal(err)
			}
			return rec
		}
	}
	t.Fatalf("project %s not discovered: %+v", dir, rep.Discovered)
	return ProjectRecord{}
}

func TestSaveNotesDetectsConflictsAndSnapshotsEveryWrite(t *testing.T) {
	svc, _ := openTest(t)
	doc, err := svc.Notes(GlobalKey)
	if err != nil || doc.SHA256 != "" || doc.Content != "" {
		t.Fatalf("empty profile: %+v %v", doc, err)
	}
	first, err := svc.SaveNotes(GlobalKey, "# Global Profile\n- likes tea", doc.SHA256, false)
	if err != nil {
		t.Fatal(err)
	}
	// A background sync rewrites the file while the user edits.
	if err := os.WriteFile(first.Path, []byte("# Global Profile\n- likes coffee\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = svc.SaveNotes(GlobalKey, "# Global Profile\n- likes water", first.SHA256, false)
	var conflict *ConflictError
	if !errors.As(err, &conflict) || !strings.Contains(conflict.Latest.Content, "coffee") {
		t.Fatalf("want conflict carrying the disk version, got %v", err)
	}
	if got, _ := svc.Notes(GlobalKey); !strings.Contains(got.Content, "coffee") {
		t.Fatalf("a conflicting save must not write: %q", got.Content)
	}
	saved, err := svc.SaveNotes(GlobalKey, "# Global Profile\n- likes water", first.SHA256, true)
	if err != nil || !strings.Contains(saved.Content, "water") {
		t.Fatalf("forced save: %+v %v", saved, err)
	}
	saved, err = svc.SaveNotes(GlobalKey, "# Global Profile\n- likes juice", saved.SHA256, false)
	if err != nil {
		t.Fatal(err)
	}
	// Each save snapshots the version it replaces: coffee, then water.
	snaps, err := svc.Snapshots(GlobalKey)
	if err != nil || len(snaps) != 2 {
		t.Fatalf("want 2 snapshots, got %d %v", len(snaps), err)
	}
	if text, _ := svc.ReadSnapshot(GlobalKey, snaps[0].Name); !strings.Contains(text, "water") {
		t.Fatalf("newest snapshot should hold water: %q", text)
	}
	restored, err := svc.RestoreSnapshot(GlobalKey, snaps[1].Name, saved.SHA256)
	if err != nil || !strings.Contains(restored.Content, "coffee") {
		t.Fatalf("restore: %+v %v", restored, err)
	}
	if snaps, _ := svc.Snapshots(GlobalKey); len(snaps) != 3 {
		t.Fatalf("restoring must snapshot the version it replaces, got %d", len(snaps))
	}
	if _, err := svc.ReadSnapshot(GlobalKey, "../config.json"); err == nil {
		t.Fatal("a name outside the note's snapshots must be refused")
	}
}

func TestNotesBudgetMeasureMatchesTheWriterAndRedactsSecrets(t *testing.T) {
	svc, _ := openTest(t)
	var b strings.Builder
	b.WriteString("# Global Profile\n")
	for i := 0; i < 40; i++ {
		b.WriteString("- line\n\n\n")
	}
	m := svc.MeasureNotes(GlobalKey, b.String())
	if m.Lines <= m.MaxLines || !m.Truncated {
		t.Fatalf("draft over budget must report truncation: %+v", m)
	}
	saved, err := svc.SaveNotes(GlobalKey, b.String(), "", false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(saved.Content) != strings.TrimSpace(m.Kept) {
		t.Fatalf("measure.Kept must equal what was written:\n%q\n%q", m.Kept, saved.Content)
	}
	secret := "sk-proj-" + strings.Repeat("a1B2", 10)
	saved, err = svc.SaveNotes(GlobalKey, "# P\n- key "+secret, saved.SHA256, false)
	if err != nil || strings.Contains(saved.Content, secret) {
		t.Fatalf("secrets must be redacted on save: %q %v", saved.Content, err)
	}
}

func TestRepoModeNotesHideTheManagedHeader(t *testing.T) {
	svc, root := openTest(t)
	rec := registerProject(t, svc, filepath.Join(root, "ws", "alpha"))
	if _, err := svc.AddFact(rec.Key, "decision", "", "use sqlite wal mode"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RepoEnable(rec.Key); err != nil {
		t.Fatal(err)
	}
	doc, err := svc.Notes(rec.Key)
	if err != nil || doc.Mode != "repo" {
		t.Fatalf("repo mode: %+v %v", doc, err)
	}
	if strings.Contains(doc.Content, store.NotesManagedHeader) {
		t.Fatal("the managed header must not reach the editor")
	}
	saved, err := svc.SaveNotes(rec.Key, "# Project Notes\n- edited in the GUI", doc.SHA256, false)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(saved.Path)
	if !strings.HasPrefix(string(raw), store.NotesManagedHeader) || !strings.Contains(string(raw), "edited in the GUI") {
		t.Fatalf("repo notes must keep the header on disk: %q", raw)
	}
	local, _ := os.ReadFile(store.ProjectNotesPath(svc.Home(), rec.Key))
	if !strings.Contains(string(local), "edited in the GUI") {
		t.Fatal("repo mode mirrors the local copy")
	}
	if err := svc.RepoDisable(rec.Key); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(rec.Root, ".pro-memory")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(".pro-memory should be removed")
	}
	after, _ := svc.Notes(rec.Key)
	if after.Mode != "local" || !strings.Contains(after.Content, "edited in the GUI") {
		t.Fatalf("notes must survive leaving repo mode: %+v", after)
	}
	if facts, _ := svc.Facts(FactFilter{Key: rec.Key}); len(facts) != 1 {
		t.Fatalf("facts must survive leaving repo mode: %d", len(facts))
	}
}

func TestFactsExactSearchForgetAndVerify(t *testing.T) {
	svc, root := openTest(t)
	rec := registerProject(t, svc, filepath.Join(root, "ws", "beta"))
	keep, err := svc.AddFact(rec.Key, "fact", "ops", "staging api listens on 10.0.0.5:8080")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := svc.AddFact(rec.Key, "planned", "", "migrate to postgres 17")
	if err != nil || plan.ExpiresAt == 0 {
		t.Fatalf("planned facts get a TTL: %+v %v", plan, err)
	}
	if _, err := svc.AddFact(GlobalKey, "preference", "", "answers in Chinese"); err != nil {
		t.Fatal(err)
	}

	res, err := svc.ExactSearch(context.Background(), rec.Key, "10.0.0.5:8080", false, 0, 10)
	if err != nil || res.Total != 1 || res.Hits[0].Fact.ID != keep.ID {
		t.Fatalf("exact search: %+v %v", res, err)
	}
	if res, _ := svc.ExactSearch(context.Background(), rec.Key, "50%_off", false, 0, 10); res.Total != 0 {
		t.Fatal("LIKE wildcards must match literally")
	}
	if ExactQueryProblem("a") != "too_short" || ExactQueryProblem(" ") != "empty" || ExactQueryProblem("ip") != "" {
		t.Fatal("exact query validation")
	}
	if global, _ := svc.Facts(FactFilter{Key: GlobalKey}); len(global) != 1 {
		t.Fatalf("global facts: %d", len(global))
	}

	if _, err := svc.ForgetFact(keep.ID); err != nil {
		t.Fatal(err)
	}
	active, _ := svc.Facts(FactFilter{Key: rec.Key})
	deleted, _ := svc.Facts(FactFilter{Key: rec.Key, Status: StatusDeleted})
	if len(active) != 1 || len(deleted) != 1 || deleted[0].ID != keep.ID {
		t.Fatalf("forget moves the fact to tombstones: active=%d deleted=%d", len(active), len(deleted))
	}
	if notes, _ := svc.Notes(rec.Key); strings.Contains(notes.Content, "10.0.0.5") {
		t.Fatal("forget refreshes the project's notes")
	}

	// Age the plan past its TTL, then verify it back.
	if _, err := svc.st.VerifyFact(plan.ID, 0); err != nil {
		t.Fatal(err)
	}
	expired, _ := svc.Facts(FactFilter{Key: rec.Key, Status: "expired"})
	if len(expired) != 0 {
		t.Fatalf("a fresh plan is not expired: %d", len(expired))
	}
	verified, err := svc.VerifyFact(plan.ID)
	if err != nil || len(verified) != 1 || verified[0].ExpiresAt < time.Now().Add(time.Duration(config.DefaultPlannedTTLDays)*24*time.Hour-time.Hour).Unix() {
		t.Fatalf("verify extends the TTL: %+v %v", verified, err)
	}
}

func TestSecretsNeverReachConfigOrStatus(t *testing.T) {
	svc, _ := openTest(t)
	if ks := svc.LLMKeyStatus(); ks.Source != "" || !ks.Required {
		t.Fatalf("no key yet: %+v", ks)
	}
	secret := "sk-test-" + strings.Repeat("Zz9", 12)
	if err := svc.SetLLMKey(secret); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetConfig("llm.model", "deepseek-chat"); err != nil {
		t.Fatal(err)
	}
	if ks := svc.LLMKeyStatus(); ks.Source != "credentials" {
		t.Fatalf("key source: %+v", ks)
	}
	raw, _ := os.ReadFile(config.ConfigPath(svc.Home()))
	if strings.Contains(string(raw), secret) || !strings.Contains(string(raw), "deepseek-chat") {
		t.Fatalf("config.json must hold settings, never the key: %s", raw)
	}
	if _, err := svc.SetConfig("limits.project_notes_max_lines", "2"); err == nil {
		t.Fatal("SetConfig must validate like the CLI")
	}
	if svc.Config().LLM.Model != "deepseek-chat" {
		t.Fatal("SetConfig refreshes the cached config")
	}
	if err := svc.SetLLMKey(""); err != nil || svc.LLMKeyStatus().Source != "" {
		t.Fatal("clearing the key")
	}
}

func TestHookPreviewWritesNothingAndMatchesApply(t *testing.T) {
	svc, root := openTest(t)
	settings := filepath.Join(root, "user", ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o700); err != nil {
		t.Fatal(err)
	}
	orig := "{\n  \"theme\": \"dark\"\n}\n"
	if err := os.WriteFile(settings, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	pv, err := svc.PreviewHook("claude", true)
	if err != nil || !pv.Changed || pv.Before != orig || !strings.Contains(pv.After, "hook --host claude --event session-start") {
		t.Fatalf("install preview: %+v %v", pv, err)
	}
	if raw, _ := os.ReadFile(settings); string(raw) != orig {
		t.Fatal("previewing must not write the host config")
	}
	if err := svc.ApplyHook("claude", true); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(settings); string(raw) != pv.After {
		t.Fatalf("apply must write exactly the preview:\n%s\n---\n%s", raw, pv.After)
	}
	baks, _ := filepath.Glob(settings + ".pro-memory-*.bak")
	if len(baks) != 1 {
		t.Fatalf("apply keeps a .bak of the previous file, got %v", baks)
	}
	var installed bool
	for _, h := range svc.HookStatus() {
		if h.Host == "claude" {
			installed = h.Installed
		}
	}
	if !installed {
		t.Fatal("status should report the hooks")
	}
	un, err := svc.PreviewHook("claude", false)
	if err != nil || !un.Changed || strings.Contains(un.After, "pro-memory") || !strings.Contains(un.After, "\"theme\"") {
		t.Fatalf("uninstall preview keeps the user's settings only: %+v %v", un, err)
	}
	if pv, err := svc.PreviewHook("cursor", false); err != nil || pv.Changed || pv.Before != "" {
		t.Fatalf("removing from a missing config changes nothing: %+v %v", pv, err)
	}
}

func TestHubRealmImpactAndUpdate(t *testing.T) {
	svc, root := openTest(t)
	ws := filepath.Join(root, "ws")
	for _, d := range []string{"a", "b", "c"} {
		gitRepo(t, filepath.Join(ws, d))
	}
	rep, err := svc.ScanProjects(ScanRequest{Root: ws, Depth: 1, MarkHub: true, Realm: "personal"})
	if err != nil || rep.Count != 3 {
		t.Fatalf("scan: %+v %v", rep, err)
	}
	projects, _ := svc.Projects()
	var hub ProjectInfo
	var childC ProjectRecord
	for _, p := range projects {
		if p.Role == RoleHub {
			hub = p
		}
		if p.Name == "c" {
			childC = p.ProjectRecord
		}
	}
	if hub.Key == "" || hub.Realm != "personal" {
		t.Fatalf("hub: %+v", hub)
	}
	// c chooses a realm of its own and stays there when the hub moves.
	if _, err := svc.UpdateProject(childC.Key, ProjectChange{Role: RoleProject, Realm: "work", Status: ProjectActive}); err != nil {
		t.Fatal(err)
	}
	n, err := svc.RealmImpact(hub.Key, "indieark")
	if err != nil || n != 2 {
		t.Fatalf("2 children inherit the hub's realm, got %d %v", n, err)
	}
	if _, err := svc.UpdateProject(hub.Key, ProjectChange{Role: RoleHub, Realm: "indieark", Status: ProjectActive, Aliases: "ws, workspace"}); err != nil {
		t.Fatal(err)
	}
	projects, _ = svc.Projects()
	moved := 0
	for _, p := range projects {
		switch {
		case p.Name == "c" && p.Realm != "work":
			t.Fatalf("c kept its own realm: %+v", p)
		case p.ParentKey == hub.Key && p.Realm == "indieark":
			moved++
		}
	}
	if moved != 2 {
		t.Fatalf("children moved along: %d", moved)
	}
	if _, err := svc.UpdateProject(hub.Key, ProjectChange{Role: RoleHub, Realm: "Bad Realm!", Status: ProjectActive}); err == nil {
		t.Fatal("invalid realm must be refused")
	}
}

func TestInspectAndSyncLog(t *testing.T) {
	svc, root := openTest(t)
	rec := registerProject(t, svc, filepath.Join(root, "ws", "gamma"))
	for _, c := range []string{"deploy with docker compose on the vps", "deploy with docker compose on the vps host"} {
		if _, err := svc.st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: rec.Key, Category: "workflow", Content: c, Source: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	rep, err := svc.Inspect(TidyScope{Key: rec.Key})
	if err != nil || len(rep.NearDuplicates) != 1 {
		t.Fatalf("near duplicates: %+v %v", rep, err)
	}
	if err := svc.LLMReady(); err == nil {
		t.Fatal("no model is configured in a fresh home")
	}
	if _, err := svc.PlanTidy(context.Background(), TidyScope{Key: rec.Key}, rep); err == nil {
		t.Fatal("planning without a model must fail without writing")
	}

	syncer.AppendSyncLog(svc.Home(), syncer.SyncLogEntry{Level: "info", Kind: "batch_ok", Detail: "first"})
	syncer.AppendSyncLog(svc.Home(), syncer.SyncLogEntry{Level: "error", Kind: "llm_error", Detail: "second"})
	entries, err := svc.SyncLog(10)
	if err != nil || len(entries) != 2 || entries[0].Detail != "second" {
		t.Fatalf("sync log newest first: %+v %v", entries, err)
	}
	st, err := svc.SyncStatus()
	if err != nil || st.Running || st.LLMError == "" {
		t.Fatalf("sync status: %+v %v", st, err)
	}
	if _, err := svc.RunSync(context.Background(), false); err == nil {
		t.Fatal("a missing CLI must be reported")
	}
}

func TestFingerprintFollowsWrites(t *testing.T) {
	svc, _ := openTest(t)
	before := svc.Fingerprint()
	time.Sleep(20 * time.Millisecond)
	if _, err := svc.AddFact(GlobalKey, "fact", "", "fingerprint probe"); err != nil {
		t.Fatal(err)
	}
	if svc.Fingerprint() == before {
		t.Fatal("a write must change the fingerprint")
	}
}

func TestFingerprintSeesAnotherProcessesCommit(t *testing.T) {
	svc, _ := openTest(t)
	before := svc.Fingerprint()
	if again := svc.Fingerprint(); again != before {
		t.Fatalf("the fingerprint is stable without writes: %q then %q", before, again)
	}
	cli, err := store.Open(svc.Home(), config.StateDBPath(svc.Home()))
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	if _, err := cli.AddFact(store.Fact{Scope: store.ScopeGlobal, Category: "fact", Content: "written by the CLI"}); err != nil {
		t.Fatal(err)
	}
	if svc.Fingerprint() == before {
		t.Fatal("a commit by another connection changes the fingerprint")
	}
}

func TestSetConfigsIsAllOrNone(t *testing.T) {
	svc, _ := openTest(t)
	path := config.ConfigPath(svc.Home())
	if _, err := svc.SetConfig("llm.model", "before"); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	_, err := svc.SetConfigs([][2]string{{"llm.model", "after"}, {"llm.thinking", "sometimes"}})
	var ke *ConfigKeyError
	if !errors.As(err, &ke) || ke.Key != "llm.thinking" {
		t.Fatalf("the rejected key is named: %v", err)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) || svc.Config().LLM.Model != "before" {
		t.Fatal("a rejected value writes none of the batch")
	}
	if _, err := svc.SetConfigs([][2]string{{"llm.model", "after"}, {"llm.thinking", "disabled"}}); err != nil {
		t.Fatal(err)
	}
	if c := svc.Config(); c.LLM.Model != "after" || c.LLM.Thinking != "disabled" {
		t.Fatalf("a valid batch is saved together: %+v", c.LLM)
	}
}

func TestServiceAndHostDisableFacade(t *testing.T) {
	svc, _ := openTest(t)
	if st := svc.ServiceStatus(); !st.Enabled {
		t.Fatalf("expected service enabled by default: %+v", st)
	}
	if st, err := svc.SetServiceEnabled(false); err != nil || st.Enabled {
		t.Fatalf("SetServiceEnabled(false): st=%+v err=%v", st, err)
	}
	if st, err := svc.SetServiceEnabled(true); err != nil || !st.Enabled {
		t.Fatalf("SetServiceEnabled(true): st=%+v err=%v", st, err)
	}
	if _, err := svc.SetHostDisabled("claude", true); err != nil {
		t.Fatalf("SetHostDisabled(claude, true): %v", err)
	}
	foundDisabled := false
	for _, h := range svc.HookStatus() {
		if h.Host == "claude" {
			foundDisabled = h.Disabled
		} else if h.Disabled {
			t.Fatalf("unexpected disabled host: %+v", h)
		}
	}
	if !foundDisabled {
		t.Fatal("expected claude to be marked Disabled in HookStatus")
	}
	if _, err := svc.SetHostDisabled("claude", false); err != nil {
		t.Fatalf("SetHostDisabled(claude, false): %v", err)
	}
	for _, h := range svc.HookStatus() {
		if h.Disabled {
			t.Fatalf("expected all hosts enabled again: %+v", h)
		}
	}
}
