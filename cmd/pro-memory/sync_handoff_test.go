package main

import (
	"crypto/sha256"
	"encoding/json"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

func TestFilteredJobCannotDiscardReusedIDOrClaim(t *testing.T) {
	st, err := store.Open(t.TempDir(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	const prompt = "Run the nightly checklist"
	worker := syncWorker{st: st, scheduled: collector.ScheduledPrompts{"s": sha256.Sum256([]byte(prompt))}}
	stage := func(session string) store.SyncJob {
		t.Helper()
		data, err := json.Marshal([]collector.Message{{Source: "wake", SessionKey: session, AgentID: "codex", Role: "user", Text: prompt}})
		if err != nil {
			t.Fatal(err)
		}
		jobs := []store.SyncJob{{Source: "wake", Messages: data}}
		if err := st.StageSyncJobs(jobs, nil, 0); err != nil {
			t.Fatal(err)
		}
		return jobs[0]
	}
	old := stage("codex:s")
	if err := worker.process(old); err != nil {
		t.Fatal(err)
	}
	next := stage("codex:other")
	if old.ID != next.ID {
		t.Fatal("fixture did not reuse a settled job ID")
	}
	if err := worker.process(old); err == nil {
		t.Fatal("stale worker discarded a new job")
	}
	if err := st.ClaimSyncJob(next); err != nil {
		t.Fatal(err)
	}
	worker.scheduled["other"] = worker.scheduled["s"]
	if err := worker.process(next); err == nil {
		t.Fatal("stale worker discarded a claimed job")
	}
	if err := st.ReleaseSyncJob(next.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.ClaimSyncJob(next); err != nil {
		t.Fatal("claim lost", err)
	}
}

func TestNativeMixedBatchReceipts(t *testing.T) {
	st, err := store.Open(t.TempDir(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := config.Default()
	root, cwd := t.TempDir(), testutil.TempProject(t)
	cfg.Collector.Mode = "native"
	cfg.Collector.Roots = map[string]string{"codex": root}
	cfg.Collector.FinalAssistantOnly = true
	input := []store.NativeMessage{
		{UID: "short", Role: "user", Session: "other", Body: "ab"},
		{UID: "first", Role: "user", Body: "Remember the release requirements."},
		{UID: "second", Role: "user", Body: "Also retain the signed checksums."},
		{UID: "file", Role: "assistant", Body: "I updated the build requirements.", Files: []string{"build.go"}},
		{UID: "narration", Role: "assistant", Body: "I will now run the verification commands."},
		{UID: "final", Role: "assistant", Body: "All release checks passed and checksums were saved."},
	}
	for i := range input {
		m := &input[i]
		m.Host, m.Root, m.CWD, m.Status, m.TS = "codex", root, cwd, "pending", time.Now().Unix()-100+int64(i)
		if m.Session == "" {
			m.Session = "s"
		}
	}
	if _, _, err := st.CommitNative(t.Context(), store.NativeFile{Key: "f", Stamp: "ok"}, input); err != nil {
		t.Fatal(err)
	}
	in := syncInputs{st: st, cfg: cfg, limit: 20}
	msgs, rows, err := in.fetch()
	if err != nil || len(rows) != len(input) || len(msgs) != 2 {
		t.Fatalf("messages=%d rows=%d err=%v", len(msgs), len(rows), err)
	}
	for i, row := range rows {
		if (row.Status == "filtered") != (i == 0 || i == 4) {
			t.Fatalf("unexpected receipt %s for %s", row.Status, input[i].UID)
		}
	}
	batch, err := in.next(1, false)
	if err != nil || len(batch.jobs) != 1 || batch.captures != len(input) {
		t.Fatalf("mixed batch not staged once: %v", err)
	}
	recovered, err := in.next(1, false)
	if err != nil || len(recovered.jobs) != 1 || recovered.jobs[0].ID != batch.jobs[0].ID || recovered.captures != 0 {
		t.Fatalf("did not recover the same job: %v", err)
	}
}

func TestAppRequestSkippedBeforeQueueAndAfterRestart(t *testing.T) {
	const prompt = "This is an app-generated request for a suggested next user message. The user did not write this message."
	if _, ok := collector.PrepareForConsolidation("user", prompt); ok {
		t.Fatal("app input survived preprocessing")
	}
	if _, ok := collector.PrepareForConsolidation("user", "分析这个例子："+prompt); !ok {
		t.Fatal("quoted user input removed")
	}
	st, err := store.Open(t.TempDir(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	data, _ := json.Marshal([]collector.Message{{Source: "wake", AgentID: "codex", Role: "user", Text: prompt}})
	jobs := []store.SyncJob{{Source: "wake", Messages: data}}
	if err := st.StageSyncJobs(jobs, nil, 0); err != nil {
		t.Fatal(err)
	}
	w := syncWorker{st: st}
	if err := w.process(jobs[0]); err != nil || w.filtered != 1 || w.messages != 0 {
		t.Fatalf("unexpected outcome %d/%d %v", w.filtered, w.messages, err)
	}
	if err := st.ClaimSyncJob(jobs[0]); err == nil {
		t.Fatal("generated-only job was not retired")
	}
}
