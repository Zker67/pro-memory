package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/redact"
	"github.com/Zker67/pro-memory/internal/testutil"
)

func TestStoreIsolationSearchAndSupersede(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	projA := project.Identity{Key: "alpha-11111111", Name: "alpha", Root: "/tmp/alpha"}
	projB := project.Identity{Key: "beta-22222222", Name: "beta", Root: "/tmp/beta"}

	if _, err := st.AddFact(Fact{
		Scope:    ScopeGlobal,
		Category: "preference",
		Content:  "默认使用简体中文回答，先给结论再给依据",
		Tags:     "language,style",
	}); err != nil {
		t.Fatalf("add global fact: %v", err)
	}

	oldA, err := st.AddFact(Fact{
		Scope:      ScopeProject,
		ProjectKey: projA.Key,
		Category:   "decision",
		Content:    "数据库端口使用 5432，采用 PostgreSQL",
		Tags:       "db,port",
	})
	if err != nil {
		t.Fatalf("add oldA: %v", err)
	}

	if _, err := st.AddFact(Fact{
		Scope:      ScopeProject,
		ProjectKey: projB.Key,
		Category:   "decision",
		Content:    "beta 项目专用数据库端口 6432，千万不要串台",
		Tags:       "db,port",
	}); err != nil {
		t.Fatalf("add projB: %v", err)
	}

	newA, err := st.AddFact(Fact{
		Scope:      ScopeProject,
		ProjectKey: projA.Key,
		Category:   "decision",
		Content:    "数据库已改用 SQLite WAL 模式，不再需要 5432 端口",
		Tags:       "db,sqlite",
	})
	if err != nil {
		t.Fatalf("add newA: %v", err)
	}
	if err := st.SupersedeFact(oldA.ID, newA.ID); err != nil {
		t.Fatalf("supersede: %v", err)
	}

	results, err := st.Search(context.Background(), projA.Key, "数据库怎么配置的", 5)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(results) == 0 {
		t.Fatalf("expected search results for Chinese query, got none")
	}
	for _, f := range results {
		if f.ID == oldA.ID {
			t.Fatalf("superseded fact %s should never be recalled", oldA.ID)
		}
		if f.ProjectKey == projB.Key {
			t.Fatalf("project B fact leaked into project A search: %+v", f)
		}
	}
	if results[0].ID != newA.ID {
		t.Fatalf("expected newest project A fact %s first, got %s", newA.ID, results[0].ID)
	}
}

func TestWriteBoundedMarkdownAndRedaction(t *testing.T) {
	home := t.TempDir()
	path := GlobalProfilePath(home)

	var lines []string
	lines = append(lines, "# Global Profile")
	lines = append(lines, redact.InjectOpenTag+"\ninjected loop noise\n"+redact.InjectCloseTag)
	lines = append(lines, "- secret test: sk-1234567890abcdefghijklmnop")
	for i := 0; i < 40; i++ {
		lines = append(lines, "- durable rule line")
	}

	n, err := WriteBoundedMarkdown(path, strings.Join(lines, "\n"), 10)
	if err != nil {
		t.Fatalf("write bounded markdown: %v", err)
	}
	if n > 10 {
		t.Fatalf("expected <= 10 lines, got %d", n)
	}
	got, err := ReadMarkdown(path)
	if err != nil {
		t.Fatalf("read markdown: %v", err)
	}
	if strings.Contains(got, "injected loop noise") {
		t.Fatalf("injected block was not stripped: %s", got)
	}
	if strings.Contains(got, "sk-1234567890") {
		t.Fatalf("secret was not redacted: %s", got)
	}
}

func TestCrossMachineRepoSyncAndFingerprintDedup(t *testing.T) {
	// Machine A exports project memories into <repo>/.pro-memory/
	homeA := t.TempDir()
	repoA := testutil.TempProject(t)
	projA := project.Resolve(repoA)

	stA, err := Open(homeA, filepath.Join(homeA, "state.db"))
	if err != nil {
		t.Fatalf("open store A: %v", err)
	}
	defer stA.Close()

	if _, err := stA.AddFact(Fact{
		Scope:      ScopeProject,
		ProjectKey: projA.Key,
		Category:   "workflow",
		Content:    "发布前必须执行 go test ./... 并校验跨平台编译",
		Tags:       "release,test",
	}); err != nil {
		t.Fatalf("add fact on A: %v", err)
	}

	expRes, err := stA.ExportProjectToRepo(projA, 40)
	if err != nil {
		t.Fatalf("export to repo: %v", err)
	}
	if expRes.ExportedFacts != 1 {
		t.Fatalf("expected 1 exported fact, got %d", expRes.ExportedFacts)
	}
	notesBody, err := ReadMarkdown(RepoNotesPath(repoA))
	if err != nil {
		t.Fatalf("read repo notes: %v", err)
	}
	if !strings.Contains(notesBody, NotesManagedHeader) {
		t.Fatalf("expected anti-reread managed header in repo notes.md, got: %s", notesBody)
	}

	// Simulate cloning the same repo to a different path on Machine B
	homeB := t.TempDir()
	repoB := testutil.ProjectDir(t, filepath.Join(t.TempDir(), "cloned-different-path"))
	if err := os.MkdirAll(RepoMemoryDir(repoB), 0o755); err != nil {
		t.Fatal(err)
	}
	rawFacts, err := os.ReadFile(RepoFactsPath(repoA))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(RepoFactsPath(repoB), rawFacts, 0o644); err != nil {
		t.Fatal(err)
	}
	rawNotes, err := os.ReadFile(RepoNotesPath(repoA))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(RepoNotesPath(repoB), rawNotes, 0o644); err != nil {
		t.Fatal(err)
	}

	projB := project.Resolve(repoB)
	stB, err := Open(homeB, filepath.Join(homeB, "state.db"))
	if err != nil {
		t.Fatalf("open store B: %v", err)
	}
	defer stB.Close()

	// First pull on Machine B must detect hash change and import fact into Machine B's local FTS5
	pull1, err := stB.PullRepoIntoStore(projB)
	if err != nil {
		t.Fatalf("pull1 err: %v", err)
	}
	if !pull1.Changed || pull1.ImportedFacts != 1 {
		t.Fatalf("expected Changed=true and ImportedFacts=1, got %+v", pull1)
	}

	// Second pull without file changes must be skipped via SHA-256 fingerprint
	pull2, err := stB.PullRepoIntoStore(projB)
	if err != nil {
		t.Fatalf("pull2 err: %v", err)
	}
	if pull2.Changed || pull2.ImportedFacts != 0 {
		t.Fatalf("expected second pull to skip via fingerprint, got %+v", pull2)
	}

	// Search on Machine B immediately recalls the imported fact
	hits, err := stB.Search(context.Background(), projB.Key, "跨平台编译发布", 3)
	if err != nil {
		t.Fatalf("search on B: %v", err)
	}
	if len(hits) != 1 || !strings.Contains(hits[0].Content, "go test") {
		t.Fatalf("expected imported fact on Machine B, got %+v", hits)
	}
}

func TestExtractQueryTokensColloquialChineseAndTechPriority(t *testing.T) {
	// 1) English/model identifiers at the end of a long Chinese sentence must never be crowded out.
	toks1 := extractQueryTokens("我们检查了信息一致性吗，还有我们pro-memory是怎么调用ai的，有地址和api-key和模型号可以配置吗 deepseek-v4.1-flash合适吗")
	joined1 := " " + strings.Join(toks1, " ") + " "
	for _, want := range []string{"pro-memory", "api-key", "deepseek-v4.1-flash", "信息", "一致", "配置"} {
		if !strings.Contains(joined1, " "+want+" ") {
			t.Fatalf("expected token %q in %v", want, toks1)
		}
	}

	// 2) Two-character Chinese verbs/nouns must stay intact rather than split with particles.
	toks2 := extractQueryTokens("OK，是需要提交推送分发的都")
	joined2 := " " + strings.Join(toks2, " ") + " "
	for _, want := range []string{"提交", "推送", "分发"} {
		if !strings.Contains(joined2, " "+want+" ") {
			t.Fatalf("expected clean 2-char token %q in %v", want, toks2)
		}
	}
}

func TestSnapshotFileRollsBackupsUnderHomeDir(t *testing.T) {
	home := t.TempDir()
	notePath := filepath.Join(home, "memory", "global", "profile.md")

	// Missing file is a no-op
	if err := SnapshotFile(home, "global-profile", notePath, 3); err != nil {
		t.Fatalf("snapshot missing file: %v", err)
	}

	// Create 5 sequential snapshots with maxKeep=3 -> only 3 newest remain
	for i := 0; i < 5; i++ {
		if _, err := WriteBoundedMarkdown(notePath, "# Global Profile\n- version", 25); err != nil {
			t.Fatalf("write note: %v", err)
		}
		if err := SnapshotFile(home, "global-profile", notePath, 3); err != nil {
			t.Fatalf("snapshot %d: %v", i, err)
		}
	}

	entries, err := os.ReadDir(SnapshotsDir(home))
	if err != nil {
		t.Fatalf("read snapshots dir: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("expected rolling maxKeep=3 snapshots, got %d", len(entries))
	}
}

func TestLexicalScorePreventsGenericWordInflation(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	proj := project.Identity{Key: "demo-12345678", Name: "demo", Root: "/tmp/demo"}
	_, _ = st.AddFact(Fact{
		Scope:      ScopeProject,
		ProjectKey: proj.Key,
		Category:   "decision",
		Content:    "本项目默认配置采用 JSON 文件保存，正式服 20045 走 Stack 350 部署",
		Tags:       "config,deploy,20045",
	})

	// 1) Pure generic query ("项目", "配置", "问题") must stay below min_score=2.2 on LexicalScore
	// even though project locality (+1.5) and recency (+1.0) push total Score higher.
	genericHits, err := st.Search(context.Background(), proj.Key, "帮我看下这个项目的配置有没有问题", 3)
	if err != nil {
		t.Fatalf("generic search: %v", err)
	}
	for _, h := range genericHits {
		if h.LexicalScore >= 2.2 {
			t.Fatalf("expected generic query LexicalScore < 2.2, got lexical=%.2f total=%.2f (%s)", h.LexicalScore, h.Score, h.Content)
		}
	}

	// 2) Specific port/service query must easily pass LexicalScore >= 2.2.
	specificHits, err := st.Search(context.Background(), proj.Key, "正式服 20045 怎么部署", 3)
	if err != nil {
		t.Fatalf("specific search: %v", err)
	}
	if len(specificHits) == 0 || specificHits[0].LexicalScore < 2.2 {
		t.Fatalf("expected specific query LexicalScore >= 2.2, got %+v", specificHits)
	}
}

func TestMarkdownByteBudgetAndDeterministicCap(t *testing.T) {
	home := t.TempDir()
	notePath := filepath.Join(home, "memory", "projects", "demo", "notes.md")

	var bigLines []string
	bigLines = append(bigLines, "# Project Notes: demo")
	for i := 0; i < 40; i++ {
		bigLines = append(bigLines, "- "+strings.Repeat("很长的项目设计决策说明内容", 15))
	}
	if _, err := WriteBoundedMarkdownWithBytes(notePath, strings.Join(bigLines, "\n"), 40, 2048); err != nil {
		t.Fatalf("WriteBoundedMarkdownWithBytes: %v", err)
	}
	raw, err := os.ReadFile(notePath)
	if err != nil {
		t.Fatalf("read bounded markdown: %v", err)
	}
	if len(raw) > 2048 {
		t.Fatalf("expected written markdown <= 2048 bytes, got %d bytes", len(raw))
	}

	var facts []Fact
	for i := 0; i < 40; i++ {
		facts = append(facts, Fact{
			Category: "decision",
			Content:  strings.Repeat("超长的历史决策细节描述文字", 20),
		})
	}
	rendered := RenderDeterministicNotesWithBytes("Project Notes: demo", facts, 40, 2048)
	if len(rendered) > 2048 {
		t.Fatalf("expected RenderDeterministicNotesWithBytes <= 2048 bytes, got %d bytes", len(rendered))
	}
}

func TestPruneProjects(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	// 1) Ephemeral chat-session dir (even with a fact) -> remove
	eph := project.Identity{
		Key:  "81c9b09f-deadbeef",
		Name: "81c9b09ff2644560b0478a310242c09b",
		Root: `C:\Users\Windows\AppData\Roaming\app.codeg\chat-sessions\2026-11-26\81c9b09ff2644560b0478a310242c09b`,
	}
	_, _ = st.UpsertProjectRecord(ProjectRecord{Key: eph.Key, Name: eph.Name, Root: eph.Root, Role: project.RoleProject, Status: project.StatusActive})
	_, _ = st.AddFact(Fact{Scope: ScopeProject, ProjectKey: eph.Key, Category: "fact", Content: "temp chat note"})

	// 2) Missing root without facts -> remove
	missingEmpty := filepath.Join(home, "non-existent-empty-repo")
	_, _ = st.UpsertProjectRecord(ProjectRecord{Key: "missing-empty-11111111", Name: "missing-empty", Root: missingEmpty, Role: project.RoleProject, Status: project.StatusActive})

	// 3) Missing root WITH active facts -> archive (preserve knowledge)
	missingWithFacts := filepath.Join(home, "non-existent-valuable-repo")
	_, _ = st.UpsertProjectRecord(ProjectRecord{Key: "missing-val-22222222", Name: "missing-val", Root: missingWithFacts, Role: project.RoleProject, Status: project.StatusActive})
	_, _ = st.AddFact(Fact{Scope: ScopeProject, ProjectKey: "missing-val-22222222", Category: "decision", Content: "keep this decision"})

	// 4) Existing valid project -> untouched
	validDir := filepath.Join(home, "real-app")
	_ = os.MkdirAll(validDir, 0o755)
	_, _ = st.UpsertProjectRecord(ProjectRecord{Key: "real-app-33333333", Name: "real-app", Root: validDir, Role: project.RoleProject, Status: project.StatusActive})

	preview, err := st.PruneProjects(true)
	if err != nil {
		t.Fatalf("PruneProjects dryRun: %v", err)
	}
	if len(preview) != 3 {
		t.Fatalf("expected 3 prune actions in dry-run, got %+v", preview)
	}

	applied, err := st.PruneProjects(false)
	if err != nil {
		t.Fatalf("PruneProjects apply: %v", err)
	}
	if len(applied) != 3 {
		t.Fatalf("expected 3 prune actions applied, got %+v", applied)
	}

	if _, err := st.GetProjectByKey(eph.Key); err == nil {
		t.Fatal("expected ephemeral project to be removed")
	}
	if _, err := st.GetProjectByKey("missing-empty-11111111"); err == nil {
		t.Fatal("expected empty missing-root project to be removed")
	}
	archived, err := st.GetProjectByKey("missing-val-22222222")
	if err != nil || archived.Status != project.StatusArchived || archived.ActiveFacts != 1 {
		t.Fatalf("expected missing-root project with facts to be archived intact, got %+v err=%v", archived, err)
	}
	if _, err := st.GetProjectByKey("real-app-33333333"); err != nil {
		t.Fatalf("expected valid project to stay registered: %v", err)
	}
}

func TestAtomicPromptAndSpawnWindowGates(t *testing.T) {
	home := t.TempDir()
	dbPath := filepath.Join(home, "state.db")
	st, err := Open(home, dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	// 1) Concurrent CheckAndMarkPrompt calls across separate connections must admit strictly one winner.
	const workers = 8
	var promptWins atomic.Int32
	var wg sync.WaitGroup
	startCh := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			connSt, openErr := Open(home, dbPath)
			if openErr != nil {
				return
			}
			defer connSt.Close()
			<-startCh
			if isNew, markErr := connSt.CheckAndMarkPrompt("sess-race", "hash-abc"); markErr == nil && isNew {
				promptWins.Add(1)
			}
		}()
	}
	close(startCh)
	wg.Wait()
	if promptWins.Load() != 1 {
		t.Fatalf("expected strictly 1 CheckAndMarkPrompt winner under concurrency, got %d", promptWins.Load())
	}

	// 2) Concurrent TryClaimSpawnWindow calls within the guard window must admit strictly one winner.
	now := time.Now().Unix()
	var spawnWins atomic.Int32
	startCh2 := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			connSt, openErr := Open(home, dbPath)
			if openErr != nil {
				return
			}
			defer connSt.Close()
			<-startCh2
			if claimed, claimErr := connSt.TryClaimSpawnWindow("last_spawn_at", now, 15); claimErr == nil && claimed {
				spawnWins.Add(1)
			}
		}()
	}
	close(startCh2)
	wg.Wait()
	if spawnWins.Load() != 1 {
		t.Fatalf("expected strictly 1 TryClaimSpawnWindow winner under concurrency, got %d", spawnWins.Load())
	}

	// 3) Re-claiming inside window fails; re-claiming after window elapses succeeds.
	if claimed, err := st.TryClaimSpawnWindow("last_spawn_at", now+5, 15); err != nil || claimed {
		t.Fatalf("expected claim inside 15s window to be rejected, got claimed=%v err=%v", claimed, err)
	}
	if claimed, err := st.TryClaimSpawnWindow("last_spawn_at", now+16, 15); err != nil || !claimed {
		t.Fatalf("expected claim after 15s window to succeed, got claimed=%v err=%v", claimed, err)
	}
}

func TestDataVersionMovesOnAnotherConnectionsCommit(t *testing.T) {
	home := t.TempDir()
	db := filepath.Join(home, "state.db")
	gui, err := Open(home, db)
	if err != nil {
		t.Fatal(err)
	}
	defer gui.Close()
	cli, err := Open(home, db)
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	before, err := gui.DataVersion()
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := gui.DataVersion(); again != before {
		t.Fatalf("data_version is stable without writes: %d then %d", before, again)
	}
	if _, err := cli.AddFact(Fact{Scope: ScopeGlobal, Category: "fact", Content: "written by another process"}); err != nil {
		t.Fatal(err)
	}
	if after, _ := gui.DataVersion(); after == before {
		t.Fatal("a commit on another connection moves data_version")
	}
}
