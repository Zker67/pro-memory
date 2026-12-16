package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/project"
)

// createV5Database builds a database exactly as a v5 binary would leave it, with live FTS triggers.
func createV5Database(t *testing.T, dbPath string) {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	defer db.Close()
	stmts := []string{
		`CREATE TABLE projects (project_key TEXT PRIMARY KEY, name TEXT NOT NULL, root TEXT NOT NULL, role TEXT NOT NULL DEFAULT 'project',
			aliases TEXT NOT NULL DEFAULT '', summary TEXT NOT NULL DEFAULT '', parent_key TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'active', updated_at INTEGER NOT NULL);`,
		`CREATE TABLE facts (id TEXT PRIMARY KEY, scope TEXT NOT NULL CHECK (scope IN ('global', 'project')), project_key TEXT NOT NULL DEFAULT '',
			category TEXT NOT NULL DEFAULT 'fact', content TEXT NOT NULL, tags TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'superseded', 'deleted')), superseded_by TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL DEFAULT '', confidence REAL NOT NULL DEFAULT 0.8, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);`,
		`CREATE VIRTUAL TABLE facts_fts USING fts5(content, tags, category, content='facts', content_rowid='rowid', tokenize='trigram case_sensitive 0');`,
		`CREATE TRIGGER facts_ai AFTER INSERT ON facts BEGIN INSERT INTO facts_fts(rowid, content, tags, category) VALUES (new.rowid, new.content, new.tags, new.category); END;`,
		`CREATE TRIGGER facts_ad AFTER DELETE ON facts BEGIN INSERT INTO facts_fts(facts_fts, rowid, content, tags, category) VALUES ('delete', old.rowid, old.content, old.tags, old.category); END;`,
		`CREATE TRIGGER facts_au AFTER UPDATE ON facts BEGIN
			INSERT INTO facts_fts(facts_fts, rowid, content, tags, category) VALUES ('delete', old.rowid, old.content, old.tags, old.category);
			INSERT INTO facts_fts(rowid, content, tags, category) VALUES (new.rowid, new.content, new.tags, new.category); END;`,
		`INSERT INTO projects(project_key, name, root, updated_at) VALUES ('demo-1', 'demo', '/tmp/demo', 100);`,
		`INSERT INTO facts(id, scope, project_key, category, content, tags, status, source, created_at, updated_at)
			VALUES ('mem_active01', 'project', 'demo-1', 'decision', 'Use PostgreSQL 16 for the ledger service', 'db', 'active', 'manual', 100, 200);`,
		`INSERT INTO facts(id, scope, project_key, category, content, tags, status, source, created_at, updated_at)
			VALUES ('mem_deleted1', 'project', 'demo-1', 'fact', '  Legacy   Redis cache  ', '', 'deleted', 'manual', 100, 300);`,
		`PRAGMA user_version = 5;`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("seed v5 schema: %v\n%s", err, s)
		}
	}
}

func TestSchemaV5UpgradesInPlaceToV6(t *testing.T) {
	home := t.TempDir()
	dbPath := filepath.Join(home, "state.db")
	createV5Database(t, dbPath)

	st, err := Open(home, dbPath)
	if err != nil {
		t.Fatalf("open v5 db: %v", err)
	}
	var ver int
	_ = st.db.QueryRow(`PRAGMA user_version`).Scan(&ver)
	if ver != currentSchemaVersion {
		t.Fatalf("expected user_version %d after migration, got %d", currentSchemaVersion, ver)
	}
	f, err := st.GetFact("mem_active01")
	if err != nil || f.Content != "Use PostgreSQL 16 for the ledger service" || f.UpdatedAt != 200 {
		t.Fatalf("existing fact lost or mutated during migration: %+v err=%v", f, err)
	}
	var hash string
	var deletedAt int64
	_ = st.db.QueryRow(`SELECT content_hash, deleted_at FROM facts WHERE id = 'mem_deleted1'`).Scan(&hash, &deletedAt)
	if hash != NormalizeContentHash("legacy redis cache") || deletedAt != 300 {
		t.Fatalf("expected backfilled tombstone hash/deleted_at, got hash=%q deleted_at=%d", hash, deletedAt)
	}
	var realm string
	if err := st.db.QueryRow(`SELECT realm FROM projects WHERE project_key = 'demo-1'`).Scan(&realm); err != nil || realm != "" {
		t.Fatalf("expected projects.realm column defaulting to empty, got %q err=%v", realm, err)
	}
	// FTS must keep working on migrated rows (narrowed facts_au trigger must not corrupt the index).
	if hits, _ := st.Search(context.Background(), "demo-1", "PostgreSQL ledger", 3); len(hits) != 1 {
		t.Fatalf("expected migrated fact to remain searchable, got %d", len(hits))
	}
	st.Close()

	// Reopen takes the fast path and keeps data intact.
	st2, err := Open(home, dbPath)
	if err != nil {
		t.Fatalf("reopen v6: %v", err)
	}
	defer st2.Close()
	if facts, _ := st2.ListFacts(ScopeProject, "demo-1", "", 10); len(facts) != 2 {
		t.Fatalf("expected 2 facts after reopen, got %d", len(facts))
	}
}

func TestRecordRecallAttributionKeepsUpdatedAtAndIgnoresHallucinatedIDs(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	a, _ := st.AddFact(Fact{Scope: ScopeProject, ProjectKey: "p1", Content: "Deploy via Caddy reverse proxy"})
	b, _ := st.AddFact(Fact{Scope: ScopeProject, ProjectKey: "p1", Content: "Ports 8080 and 8443 are reserved"})
	before, _ := st.GetFact(a.ID)

	n, used, err := st.RecordRecallAttribution([]string{a.ID, b.ID, a.ID}, []string{b.ID, "mem_hallucinated"})
	if err != nil || n != 2 || used != 1 {
		t.Fatalf("expected 2 attributed / 1 used, got n=%d used=%d err=%v", n, used, err)
	}
	_, _, _ = st.RecordRecallAttribution([]string{a.ID, b.ID}, nil)

	ga, _ := st.GetFact(a.ID)
	gb, _ := st.GetFact(b.ID)
	if ga.RecalledCount != 2 || ga.UsedCount != 0 || gb.RecalledCount != 2 || gb.UsedCount != 1 {
		t.Fatalf("unexpected counters a=%d/%d b=%d/%d", ga.UsedCount, ga.RecalledCount, gb.UsedCount, gb.RecalledCount)
	}
	if ga.UpdatedAt != before.UpdatedAt || ga.LastRecalledAt == 0 {
		t.Fatalf("attribution must not touch updated_at (before=%d after=%d) but must stamp last_recalled_at", before.UpdatedAt, ga.UpdatedAt)
	}
	// Counters still searchable after counter-only updates (FTS trigger not fired).
	if hits, _ := st.Search(context.Background(), "p1", "Caddy reverse proxy", 3); len(hits) == 0 {
		t.Fatalf("expected fact to stay searchable after counter updates")
	}
}

func TestRepoExportOmitsLocalRecallCounters(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	root := filepath.Join(home, "repo")
	_ = os.MkdirAll(filepath.Join(root, RepoDirName), 0o755)
	proj := project.Identity{Key: "repo-1", Name: "repo", Root: root}

	f, _ := st.AddFact(Fact{Scope: ScopeProject, ProjectKey: proj.Key, Content: "Release tags use vX.Y.Z"})
	_, _, _ = st.RecordRecallAttribution([]string{f.ID}, []string{f.ID})
	if _, err := st.ExportProjectToRepo(proj, 40); err != nil {
		t.Fatalf("export: %v", err)
	}
	raw, _ := os.ReadFile(RepoFactsPath(root))
	if strings.Contains(string(raw), "recalled_count") || strings.Contains(string(raw), "used_count") || strings.Contains(string(raw), "last_recalled_at") {
		t.Fatalf("facts.jsonl must not contain local recall counters: %s", raw)
	}
	var exported Fact
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(raw))), &exported); err != nil || exported.ID != f.ID {
		t.Fatalf("unexpected export %s err=%v", raw, err)
	}
}

func TestDeletionTombstoneMatchingAndManualOverride(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	f, _ := st.AddFact(Fact{Scope: ScopeProject, ProjectKey: "p1", Content: "Use Redis for session cache", Source: "incremental_transcript"})
	if _, err := st.ForgetFact(f.ID); err != nil {
		t.Fatalf("forget: %v", err)
	}
	if _, hit := st.FindMatchingTombstone(ScopeProject, "p1", "  use REDIS   for session cache ", 180); !hit {
		t.Fatalf("expected normalized re-proposal to hit tombstone")
	}
	if _, hit := st.FindMatchingTombstone(ScopeProject, "other", "Use Redis for session cache", 180); hit {
		t.Fatalf("tombstone must be scoped to its project")
	}
	if _, hit := st.FindMatchingTombstone(ScopeProject, "p1", "Use Redis for session cache", 0); hit {
		t.Fatalf("tombstone_days=0 must disable blocking")
	}
	// Expired window: push deleted_at beyond the window.
	_, _ = st.db.Exec(`UPDATE facts SET deleted_at = ? WHERE id = ?`, time.Now().Unix()-200*86400, f.ID)
	if _, hit := st.FindMatchingTombstone(ScopeProject, "p1", "Use Redis for session cache", 180); hit {
		t.Fatalf("tombstone older than window must not block")
	}
	_, _ = st.db.Exec(`UPDATE facts SET deleted_at = ? WHERE id = ?`, time.Now().Unix(), f.ID)
	if ts, _ := st.ListRecentTombstones("p1", 180, 20); len(ts) != 1 {
		t.Fatalf("expected 1 recent tombstone, got %d", len(ts))
	}

	// Explicit manual add succeeds and clears the tombstone fingerprint.
	if _, err := st.AddFact(Fact{Scope: ScopeProject, ProjectKey: "p1", Content: "Use Redis for session cache", Source: SourceManual}); err != nil {
		t.Fatalf("manual re-add: %v", err)
	}
	if _, hit := st.FindMatchingTombstone(ScopeProject, "p1", "Use Redis for session cache", 180); hit {
		t.Fatalf("manual re-add must clear the tombstone")
	}
}

func TestPlannedTTLAndVerify(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now().Unix()
	if PlannedExpiry("decision", 30, now) != 0 || PlannedExpiry("planned", 0, now) != 0 {
		t.Fatalf("TTL must only apply to planned with ttl>0")
	}
	if got := PlannedExpiry("planned", 30, now); got != now+30*86400 {
		t.Fatalf("unexpected planned expiry %d", got)
	}

	p, _ := st.AddFact(Fact{Scope: ScopeProject, ProjectKey: "p1", Category: "planned", Content: "Migrate CI to GitHub Actions", ExpiresAt: now - 10})
	if !p.IsExpiredPlanned(now) {
		t.Fatalf("expected planned fact to be expired")
	}
	if n, _ := st.CountExpiredPlanned("p1"); n != 1 {
		t.Fatalf("expected 1 expired planned, got %d", n)
	}
	stats, _ := st.Stats("p1")
	if stats.ExpiredPlanned != 1 {
		t.Fatalf("expected stats.expired_planned=1, got %d", stats.ExpiredPlanned)
	}

	verified, err := st.VerifyFact(p.ID[:10], 14)
	if err != nil || len(verified) != 1 {
		t.Fatalf("verify by prefix: %v (n=%d)", err, len(verified))
	}
	v := verified[0]
	if v.VerifiedAt == 0 || v.ExpiresAt < now+13*86400 || v.IsExpiredPlanned(time.Now().Unix()) {
		t.Fatalf("expected verify to stamp verified_at and extend expiry, got %+v", v)
	}
	// Non-planned facts get verified_at but keep expires_at=0.
	d, _ := st.AddFact(Fact{Scope: ScopeProject, ProjectKey: "p1", Category: "decision", Content: "API versioning via URL prefix"})
	vd, _ := st.VerifyFact(d.ID, 14)
	if len(vd) != 1 || vd[0].ExpiresAt != 0 || vd[0].VerifiedAt == 0 {
		t.Fatalf("unexpected decision verify result %+v", vd)
	}

	// Re-proposing the same plan refreshes a later expiry.
	again, _ := st.AddFact(Fact{Scope: ScopeProject, ProjectKey: "p1", Category: "planned", Content: "Migrate CI to GitHub Actions", ExpiresAt: now + 60*86400})
	if again.ID != p.ID || again.ExpiresAt != now+60*86400 {
		t.Fatalf("expected dedup to extend expiry on same plan, got %+v", again)
	}
}
