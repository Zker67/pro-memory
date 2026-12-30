package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFirstPromptCreatesCurrentStore(t *testing.T) {
	home := filepath.Join(t.TempDir(), "missing", "memory")
	path := filepath.Join(home, "state.db")
	st, err := OpenForPrompt(home, path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for q, want := range map[string]int{
		"PRAGMA user_version": currentSchemaVersion,
		"PRAGMA busy_timeout": 4,
		"PRAGMA synchronous":  1,
		"SELECT count(*) FROM sqlite_schema WHERE name IN ('idx_facts_tombstone','facts_fts','native_messages','inject_state','facts_au','pending_deliveries')": 6,
		"SELECT count(*) FROM watermarks WHERE source='native_cutover'":                                                                                         0,
	} {
		var got int
		if err := st.db.QueryRow(q).Scan(&got); err != nil || got != want {
			t.Errorf("%s got %d want %d err %v", q, got, want, err)
		}
	}
	var journal string
	if err := st.db.QueryRow("PRAGMA journal_mode").Scan(&journal); err != nil || journal != "wal" {
		t.Fatal(journal, err)
	}
}

func TestPublishedPromptDoesNotWaitForWriter(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "state.db")
	writer, err := Open(home, path)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	st, err := OpenForPrompt(home, path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := writer.db.Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	defer writer.db.Exec("ROLLBACK")
	// Make a blocking write outlive the test deadline without relying on
	// how precisely the operating system implements SQLite's short sleeps.
	if _, err := st.db.Exec("PRAGMA busy_timeout=3000"); err != nil {
		t.Fatal(err)
	}
	turn, err := st.BeginPrompt(t.Context(), "session", "prompt")
	if err != nil || turn == nil {
		t.Fatal("reservation failed", err)
	}
	defer turn.Close()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if !turn.Publish(ctx, []string{"card"}, func(confirm func() bool) bool { return confirm() }) || !turn.Deferred() || ctx.Err() != nil {
		t.Fatal("delivery waited for a writer or lost its receipt", ctx.Err())
	}
	turn.Close()
	var timeout int
	if err := st.db.QueryRow("PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != 3000 {
		t.Fatal("changed timeout on subsequent operations", timeout, err)
	}
	if _, err := writer.db.Exec("ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	if retry, err := st.BeginPrompt(t.Context(), "session", "prompt"); err != nil || retry != nil || !st.GetInjectedFactIDs("session")["card"] {
		t.Fatal("deferred prompt lost or repeated", err)
	}
}

func TestConcurrentFirstOpen(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "state.db")
	const n = 8
	start := make(chan struct{})
	results := make(chan error, n)
	for range n {
		go func() {
			<-start
			st, err := Open(home, path)
			if err == nil {
				var v int
				err = st.db.QueryRow("PRAGMA user_version").Scan(&v)
				if err == nil && v != currentSchemaVersion {
					err = errors.New("partial initialization")
				}
				st.Close()
			}
			results <- err
		}()
	}
	close(start)
	for range n {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
}

func TestInterruptedReceiptCanRetry(t *testing.T) {
	home := t.TempDir()
	st, err := OpenForPrompt(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	path := receiptPath(home, "session")
	for _, data := range []string{"", `{"hash":"never-sent","ids":[`} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		turn, err := st.BeginPrompt(t.Context(), "session", "never-sent")
		if err != nil || turn == nil {
			t.Fatal("could not retry", err)
		}
		sent := turn.Publish(t.Context(), []string{"unsent"}, func(func() bool) bool {
			b, err := os.ReadFile(path)
			if err != nil || len(b) != 0 {
				t.Error("valid receipt before offer", err)
			}
			return false
		})
		turn.Close()
		if _, err := os.Stat(path); sent || !errors.Is(err, os.ErrNotExist) {
			t.Fatal("unpublished receipt retained", err)
		}
	}
}

func TestCanceledPromptOpen(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "state.db")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if st, err := OpenForPromptContext(ctx, home, path); st != nil || !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected database creation", err)
	}
}

func TestQueuedPromptReceiptsReconcileOnRetryAndSync(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "state.db")
	st, err := OpenForPrompt(home, path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if st.promptQueued {
		t.Fatal("uncontended prompt opened as queued")
	}
	st.promptQueued = true
	for _, session := range []string{"retry", "sync"} {
		turn, err := st.BeginPrompt(t.Context(), session, "turn")
		if err != nil || turn == nil {
			t.Fatal("reservation failed", err)
		}
		accepted := turn.Publish(t.Context(), []string{"card"}, func(confirm func() bool) bool { return confirm() })
		turn.Close()
		if !accepted || !turn.Deferred() || st.GetInjectedFactIDs(session)["card"] {
			t.Fatal("queued delivery did not defer its ledger update")
		}
	}
	next, err := OpenForPrompt(home, path)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if turn, err := next.BeginPrompt(t.Context(), "retry", "turn"); err != nil || turn != nil {
		t.Fatal("delivered prompt admitted twice", err)
	}
	next.FlushPromptReceipts(t.Context(), []string{"sync"})
	for _, session := range []string{"retry", "sync"} {
		if !next.GetInjectedFactIDs(session)["card"] {
			t.Fatal("lost delivered card for", session)
		}
		if _, err := os.Stat(receiptPath(home, session)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("stale receipt for", session, err)
		}
	}
}

func TestReceiptSurvivesBusyRetry(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "state.db")
	writer, err := Open(home, path)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	st, err := OpenForPrompt(home, path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err = writer.db.Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	turn, err := st.BeginPrompt(t.Context(), "overlap", "hash")
	if err != nil || turn == nil {
		t.Fatal("missing reservation", err)
	}
	ok := turn.Publish(t.Context(), []string{"card"}, func(confirm func() bool) bool { return confirm() })
	turn.Close()
	if !ok || !turn.Deferred() {
		t.Fatal("expected a durable receipt")
	}
	receipt := receiptPath(home, "overlap")
	before, err := os.Stat(receipt)
	if err != nil {
		t.Fatal(err)
	}
	// A persistent writer must leave the original acknowledgment intact.
	if retry, err := st.BeginPrompt(t.Context(), "overlap", "hash"); err != nil || retry != nil {
		t.Fatal("duplicate admitted while busy", err)
	}
	after, err := os.Stat(receipt)
	if err != nil || !os.SameFile(before, after) {
		t.Fatal("replaced the only acknowledgment during contention", err)
	}
	// A brief competing write clears during this retry. No additional
	// prompt, sync, or model request should be necessary.
	released := make(chan error, 1)
	time.AfterFunc(7*time.Millisecond, func() {
		_, err := writer.db.Exec("ROLLBACK")
		released <- err
	})
	retry, err := st.BeginPrompt(t.Context(), "overlap", "hash")
	if releaseErr := <-released; releaseErr != nil {
		t.Fatal(releaseErr)
	}
	if err != nil || retry != nil {
		t.Fatal("duplicate after short lock", err)
	}
	if !st.GetInjectedFactIDs("overlap")["card"] {
		t.Fatal("delivery not reconciled after short lock")
	}
	if _, err := os.Stat(receipt); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("receipt left behind", err)
	}
	var timeout int
	if err := st.db.QueryRow("PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != 4 {
		t.Fatal("changed the prompt write policy", timeout, err)
	}
}
