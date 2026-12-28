package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHookActivityReadOnly(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "state #1.db")
	if _, err := OpenReadOnly(home, path); !os.IsNotExist(err) {
		t.Fatalf("missing store: %v", err)
	}
	st, err := Open(home, path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.CheckAndMarkPrompt("recorded", "hash"); err != nil {
		t.Fatal(err)
	}
	since := time.Now().Add(-7 * 24 * time.Hour)
	if _, err := st.db.Exec("UPDATE inject_state SET updated_at=?", since.Unix()-1); err != nil {
		t.Fatal(err)
	}
	for _, ev := range []QueuedEvent{
		{Host: "codex", Text: "done", CreatedAt: since.Unix()},
		{Host: "codex", Text: "pending", CreatedAt: since.Unix() + 1},
		{Host: "claude", Text: "expired", CreatedAt: since.Unix() - 1},
	} {
		if err := st.EnqueueCapture(ev); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.MarkCapturesProcessed([]int64{1}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec("PRAGMA user_version = 1"); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenReadOnly(home, path)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if err := ro.SetWatermark("must-fail", "not a real cursor"); err == nil {
		t.Fatal("read-only store allowed a write")
	}
	var version int
	if err := st.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 1 {
		t.Fatalf("diagnostics changed the schema: %d %v", version, err)
	}
	got, err := ro.HookActivitySince(context.Background(), since)
	if err != nil || !got.SessionIDs["recorded"] || len(got.SessionIDs) != 1 || got.Captures["codex"] != 2 || len(got.Captures) != 1 {
		t.Fatalf("activity=%+v error=%v", got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ro.HookActivitySince(ctx, since); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

func TestRecallAdoptionBatchesAndIntersectsLedger(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var ids []string
	for i := 0; i < 501; i++ {
		ids = append(ids, fmt.Sprintf("s%d", i))
	}
	for _, id := range []string{"s0", "s500", "not-selected"} {
		if err := st.RecordInjectedFactIDs(id, []string{"mem_a", "mem_b"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.db.Exec(`UPDATE inject_state SET attributed_fact_ids = 'mem_a,mem_b,mem_b', used_fact_ids='mem_a,stale'`); err != nil {
		t.Fatal(err)
	}
	got, err := st.RecallAdoption(context.Background(), append(ids, "s0"))
	if err != nil || got.Attributed != 4 || got.Used != 2 {
		t.Fatalf("unexpected ledger counts: %+v (%v)", got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := st.RecallAdoption(ctx, ids); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}
