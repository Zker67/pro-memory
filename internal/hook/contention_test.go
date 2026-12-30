package hook

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

// Hold the only writer across the whole invocation. WAL reads can still
// recall the committed fact without any help from the blocking connection.
func TestPromptDuringImportAndReceiptRecovery(t *testing.T) {
	home, cwd := t.TempDir(), testutil.TempProject(t)
	t.Setenv("PRO_MEMORY_HOOK_TRACE", "1")
	cfg := config.Default()
	cfg.Recall.Mode = "local"
	cfg.Injection.TimeoutMS = 250
	path := config.StateDBPath(home)
	st, err := store.Open(home, path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	fact, err := st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: project.Resolve(cwd).Key, Category: "decision", Content: "Backend storage uses SQLite WAL transactions."})
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	defer db.Exec("ROLLBACK")
	invoke := func(prompt string) string {
		t.Helper()
		out, err := Execute(home, cfg, HostCodex, EventPrompt, cwd, strings.NewReader(`{"session_id":"busy-session","prompt":`+mustJSON(prompt)+`}`))
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	const prompt = "How does backend storage use SQLite transactions?"
	if !strings.Contains(invoke(prompt), "WAL") {
		t.Fatal("writer blocked a valid read")
	}
	trace, err := os.ReadFile(filepath.Join(home, "hook-trace.log"))
	var tr struct {
		TimedOut bool             `json:"timed_out"`
		Deferred bool             `json:"receipt_deferred"`
		Stages   map[string]int64 `json:"stage_us"`
	}
	if err != nil || json.Unmarshal(trace, &tr) != nil || tr.TimedOut || !tr.Deferred {
		t.Fatalf("unexpected trace %s %v", trace, err)
	}
	for _, name := range []string{"admission", "open", "dedup", "project", "recall", "deliver", "close"} {
		if _, ok := tr.Stages[name]; !ok {
			t.Errorf("missing %s timing", name)
		}
	}
	pending, _ := filepath.Glob(filepath.Join(home, "prompt-*.json"))
	if len(pending) != 1 {
		t.Fatalf("deferred receipts: %d", len(pending))
	}
	data, err := os.ReadFile(pending[0])
	if err != nil || !strings.Contains(string(data), fact.ID) || strings.Contains(string(data), "SQLite") || strings.Contains(string(data), "busy-session") {
		t.Fatal("invalid deferred receipt")
	}
	if invoke(prompt) != "{}" || invoke("Explain backend storage SQLite again.") != "{}" {
		t.Fatal("duplicate delivery during contention")
	}
	trace, err = os.ReadFile(filepath.Join(home, "hook-trace.log"))
	entries := strings.Split(strings.TrimSpace(string(trace)), "\n")
	var retry struct {
		Stages map[string]int64 `json:"stage_us"`
	}
	if err != nil || len(entries) != 3 || json.Unmarshal([]byte(entries[1]), &retry) != nil {
		t.Fatal("missing retry timings", err)
	}
	if _, resolved := retry.Stages["project"]; resolved {
		t.Fatal("duplicate prompt accessed the workspace")
	}
	if _, err := db.Exec("ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	st.FlushPromptReceipts(t.Context(), []string{"busy-session"})
	if !st.GetInjectedFactIDs("busy-session")[fact.ID] {
		t.Fatal("consolidator cannot attribute the last delivered turn")
	}
	if invoke(prompt) != "{}" || !st.GetInjectedFactIDs("busy-session")[fact.ID] {
		t.Fatal("receipt not folded back after import")
	}
	if _, err := os.Stat(pending[0]); !os.IsNotExist(err) {
		t.Fatal("stale receipt")
	}
}

func TestCanceledPromptCanBeRetried(t *testing.T) {
	home := t.TempDir()
	st, err := store.OpenForPrompt(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	turn, err := st.BeginPrompt(t.Context(), "session", "prompt")
	if err != nil || turn == nil {
		t.Fatal("reservation failed", err)
	}
	defer turn.Close()
	if duplicate, err := st.BeginPrompt(t.Context(), "session", "prompt"); err != nil || duplicate != nil {
		t.Fatal("concurrent duplicate admitted", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := turn.Complete(ctx, []string{"fact"}); err != context.Canceled {
		t.Fatalf("canceled delivery: %v", err)
	}
	turn.Close()
	retry, err := st.BeginPrompt(t.Context(), "session", "prompt")
	if err != nil || retry == nil || len(retry.Injected) != 0 {
		t.Fatal("canceled turn consumed prompt or fact", err)
	}
	defer retry.Close()
	if err := retry.Complete(t.Context(), []string{"fact"}); err != nil {
		t.Fatal(err)
	}
	retry.Close()
	if duplicate, err := st.BeginPrompt(t.Context(), "session", "prompt"); err != nil || duplicate != nil {
		t.Fatal("completed turn not deduplicated", err)
	}
}

func TestLateWorkerKeepsDeadlineStageAndOnlyPublishesInBudget(t *testing.T) {
	start := time.Now().Add(-time.Second)
	timing := &hookTiming{start: start, deadline: start.Add(150 * time.Millisecond)}
	timing.marks[stageOpen].Store(int64(2*time.Millisecond) + 1)
	timing.marks[stageDedup].Store(int64(151*time.Millisecond) + 1)
	timing.mark(stageDone)
	if timing.publish(t.Context(), []byte("late"), func() bool { t.Fatal("late confirmation"); return true }) || timing.ready.Load() != nil || !timing.finishedLate() {
		t.Fatal("late response reported as on time")
	}
	stage, elapsed := timing.snapshot()
	if stage != "open" || elapsed["open"] != 148000 {
		t.Fatalf("deadline stage %s, durations %v", stage, elapsed)
	}
	timing.marks[stageDone].Store(int64(149*time.Millisecond) + 1)
	if timing.finishedLate() {
		t.Fatal("in-budget worker penalized for delayed trace")
	}
}

// Stop the worker exactly when the immutable response becomes visible, as
// happens when the CLI returns at its deadline during SQLite bookkeeping.
func TestPublishedPromptSurvivesInterruptedLedger(t *testing.T) {
	home := t.TempDir()
	db := config.StateDBPath(home)
	open := func() *store.Store {
		st, err := store.OpenForPrompt(home, db)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	reserve := func(st *store.Store, hash string) *store.PromptTurn {
		turn, err := st.BeginPrompt(t.Context(), "session", hash)
		if err != nil || turn == nil {
			t.Fatal("reservation failed", hash, err)
		}
		return turn
	}
	st := open()
	turn := reserve(st, "published")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if !turn.Publish(ctx, []string{"card-1"}, func(confirm func() bool) bool { cancel(); return confirm() }) || !turn.Deferred() {
		t.Fatal("delivery was not protected")
	}
	turn.Close()
	st.Close()
	st = open()
	defer st.Close()
	next := reserve(st, "missed-deadline")
	if !next.Injected["card-1"] || next.Publish(t.Context(), []string{"card-2"}, func(func() bool) bool { return false }) {
		t.Fatal("unexpected late delivery")
	}
	next.Close()
	if dup, err := st.BeginPrompt(t.Context(), "session", "published"); err != nil || dup != nil {
		t.Fatal("interrupted delivery repeated", err)
	}
	retry := reserve(st, "missed-deadline")
	if !retry.Injected["card-1"] || retry.Injected["card-2"] {
		t.Fatal("rollback lost or consumed a card")
	}
	if !retry.Publish(t.Context(), []string{"card-2"}, func(confirm func() bool) bool { return confirm() }) || retry.Deferred() {
		t.Fatal("retry did not commit")
	}
	retry.Close()
	pending, _ := filepath.Glob(filepath.Join(home, "prompt-*.json"))
	if len(pending) != 0 {
		t.Fatal("leftover receipt")
	}
}

func TestDeliveryDeadlineClosesGateAndFinalizesOnlyOnce(t *testing.T) {
	timing := &hookTiming{deadline: time.Now().Add(time.Minute)}
	if timing.finishDelivery() != nil || timing.publish(t.Context(), []byte("late"), func() bool { t.Fatal("published after closure"); return true }) {
		t.Fatal("closed deadline accepted a late response")
	}
	timing = &hookTiming{deadline: time.Now().Add(time.Minute)}
	var calls int
	if !timing.publish(t.Context(), []byte("ready"), func() bool { calls++; return true }) || string(timing.finishDelivery()) != "ready" || calls != 1 {
		t.Fatal("deadline and worker did not share one confirmation")
	}
	timing = &hookTiming{deadline: time.Now().Add(time.Minute)}
	if timing.publish(t.Context(), []byte("failed"), func() bool { return false }) || timing.finishDelivery() != nil {
		t.Fatal("returned a response without its receipt")
	}
}

func TestCancellationCannotSplitResponseAndReceipt(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	timing := &hookTiming{deadline: time.Now().Add(time.Minute)}
	if timing.publish(ctx, []byte("cancelled"), func() bool { t.Fatal("confirmed after cancellation"); return true }) ||
		timing.finishDelivery() != nil || timing.confirmed.Load() {
		t.Fatal("cancelled offer was delivered")
	}

	// Race the deadline path against the worker while the selected receipt
	// is being finalized. Cancellation can no longer retract this response.
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	timing = &hookTiming{deadline: time.Now().Add(time.Minute)}
	selected, resume := make(chan struct{}), make(chan struct{})
	worker := make(chan bool, 1)
	go func() {
		worker <- timing.publish(ctx, []byte("chosen"), func() bool {
			close(selected)
			<-resume
			return true
		})
	}()
	<-selected
	cancel()
	output := make(chan []byte, 1)
	go func() { output <- timing.finishDelivery() }()
	close(resume)
	if !<-worker || string(<-output) != "chosen" || !timing.confirmed.Load() {
		t.Fatal("confirmed response was discarded")
	}
}
