package store

import (
	"path/filepath"
	"testing"
)

func TestSchemaV6UpgradesInPlaceToV7(t *testing.T) {
	home := t.TempDir()
	dbPath := filepath.Join(home, "state.db")
	st, err := Open(home, dbPath)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	_ = st.RecordInjectedFactIDs("sess-old", []string{"mem_a"})
	// Rewind to a v6 layout: the ledger columns did not exist yet.
	for _, stmt := range []string{
		`ALTER TABLE inject_state DROP COLUMN attributed_fact_ids`,
		`ALTER TABLE inject_state DROP COLUMN used_fact_ids`,
		`PRAGMA user_version = 6`,
	} {
		if _, err := st.db.Exec(stmt); err != nil {
			t.Fatalf("rewind to v6: %v", err)
		}
	}
	st.Close()

	st2, err := Open(home, dbPath)
	if err != nil {
		t.Fatalf("reopen v6: %v", err)
	}
	defer st2.Close()
	var ver int
	_ = st2.db.QueryRow(`PRAGMA user_version`).Scan(&ver)
	if ver != currentSchemaVersion {
		t.Fatalf("expected user_version %d, got %d", currentSchemaVersion, ver)
	}
	var attributed, used string
	if err := st2.db.QueryRow(`SELECT attributed_fact_ids, used_fact_ids FROM inject_state WHERE session_id = 'sess-old'`).Scan(&attributed, &used); err != nil || attributed != "" || used != "" {
		t.Fatalf("expected empty ledger columns on migrated row, got %q/%q err=%v", attributed, used, err)
	}
	if ids := st2.GetInjectedFactIDs("sess-old"); !ids["mem_a"] {
		t.Fatalf("existing inject_state lost during migration: %v", ids)
	}
}

func TestSessionRecallAttributionCountsOncePerSessionAcrossBatches(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	a, _ := st.AddFact(Fact{Scope: ScopeProject, ProjectKey: "p1", Content: "Deploy via Caddy reverse proxy"})
	b, _ := st.AddFact(Fact{Scope: ScopeProject, ProjectKey: "p1", Content: "Ports 8080 and 8443 are reserved"})
	c, _ := st.AddFact(Fact{Scope: ScopeProject, ProjectKey: "p1", Content: "Never injected into this session"})
	_ = st.RecordInjectedFactIDs("sess-long", []string{a.ID, b.ID})
	cands := []string{a.ID, b.ID, c.ID}

	// Batch 1: both injected facts are recalled once, a is used; c was never injected and the hallucinated id is ignored.
	n, used, err := st.RecordSessionRecallAttribution([]string{"sess-long"}, cands, []string{a.ID, c.ID, "mem_hallucinated"})
	if err != nil || n != 2 || used != 1 {
		t.Fatalf("batch 1: expected 2 recalled / 1 used, got %d/%d err=%v", n, used, err)
	}
	// Batch 2 of the same long session: no recall is re-counted; a's repeated use is not re-counted,
	// while b's first use in this later batch still counts.
	n, used, err = st.RecordSessionRecallAttribution([]string{"sess-long"}, cands, []string{a.ID, b.ID})
	if err != nil || n != 0 || used != 1 {
		t.Fatalf("batch 2: expected 0 recalled / 1 used, got %d/%d err=%v", n, used, err)
	}
	// Batch 3: nothing new at all.
	if n, used, _ = st.RecordSessionRecallAttribution([]string{"sess-long"}, cands, []string{a.ID, b.ID}); n != 0 || used != 0 {
		t.Fatalf("batch 3: expected no-op, got %d/%d", n, used)
	}

	fa, _ := st.GetFact(a.ID)
	fb, _ := st.GetFact(b.ID)
	fc, _ := st.GetFact(c.ID)
	if fa.RecalledCount != 1 || fa.UsedCount != 1 || fb.RecalledCount != 1 || fb.UsedCount != 1 || fc.RecalledCount != 0 || fc.UsedCount != 0 {
		t.Fatalf("unexpected counters a=%d/%d b=%d/%d c=%d/%d", fa.RecalledCount, fa.UsedCount, fb.RecalledCount, fb.UsedCount, fc.RecalledCount, fc.UsedCount)
	}

	// A different session injecting the same fact is a new recall.
	_ = st.RecordInjectedFactIDs("sess-other", []string{a.ID})
	if n, _, _ = st.RecordSessionRecallAttribution([]string{"sess-other"}, cands, nil); n != 1 {
		t.Fatalf("expected a fresh session to count its own recall, got %d", n)
	}
	if fa, _ = st.GetFact(a.ID); fa.RecalledCount != 2 || fa.UsedCount != 1 {
		t.Fatalf("expected a=2/1 after second session, got %d/%d", fa.RecalledCount, fa.UsedCount)
	}
}
