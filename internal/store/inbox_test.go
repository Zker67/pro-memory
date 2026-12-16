package store

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestListPendingCapturesAndSyncJobs(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if caps, err := st.ListPendingCaptures(0); err != nil || len(caps) != 0 {
		t.Fatalf("empty queue: %v %v", caps, err)
	}
	for _, text := range []string{"first", "second"} {
		if err := st.EnqueueCapture(QueuedEvent{Host: "gui", ProjectKey: "k1", ProjectName: "alpha", Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	caps, err := st.ListPendingCaptures(10)
	if err != nil || len(caps) != 2 || caps[0].Text != "second" || caps[0].ProjectName != "alpha" {
		t.Fatalf("captures newest first: %+v %v", caps, err)
	}
	// Listing never takes them.
	if n, _ := st.PendingCaptureCount(); n != 2 {
		t.Fatalf("listing leaves the queue: %d", n)
	}
	if caps, _ := st.ListPendingCaptures(1); len(caps) != 1 {
		t.Fatalf("limit: %d", len(caps))
	}

	msgs := []map[string]any{
		{"project": map[string]string{"key": "k1", "name": "alpha"}, "text": "a"},
		{"project": map[string]string{"key": "k2", "name": "beta"}, "text": "b"},
		{"project": map[string]string{"key": "k1", "name": "alpha"}, "text": "c"},
	}
	data, _ := json.Marshal(msgs)
	if err := st.StageSyncJobs([]SyncJob{{Source: "hook", Messages: data}, {Source: "wake", Messages: []byte("not json")}}, nil, 0); err != nil {
		t.Fatal(err)
	}
	jobs, err := st.ListSyncJobs(0)
	if err != nil || len(jobs) != 2 {
		t.Fatalf("jobs: %+v %v", jobs, err)
	}
	if _, err := st.db.Exec(`UPDATE sync_jobs SET retry_at = -1, failures = 3 WHERE id = ?`, jobs[1].ID); err != nil {
		t.Fatal(err)
	}
	jobs, _ = st.ListSyncJobs(0)
	if !jobs[0].Paused || jobs[0].Failures != 3 || jobs[0].Messages != 0 {
		t.Fatalf("paused first, a broken blob counts no messages: %+v", jobs[0])
	}
	if jobs[1].Messages != 3 || len(jobs[1].Projects) != 2 || jobs[1].Projects[0] != "alpha" {
		t.Fatalf("messages and projects: %+v", jobs[1])
	}
}

func TestDropPausedSyncJobOnlyDropsPausedBatches(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	secret := "sk-abcdefghijklmnopqrstuvwx"
	long := strings.Repeat("长", 300)
	paused, _ := json.Marshal([]map[string]any{
		{"project": map[string]string{"key": "k1", "name": "alpha"}, "cursor_id": 42, "text": "  用 " + secret + "\n\n 调接口   报错 " + long},
		{"project": map[string]string{"key": "k1", "name": "alpha"}, "cursor_id": 43, "text": "second"},
	})
	queued, _ := json.Marshal([]map[string]any{{"project": map[string]string{"key": "k2", "name": "beta"}, "text": "queued"}})
	jobs := []SyncJob{{Source: "wake", Messages: paused}, {Source: "hook", Messages: queued}}
	if err := st.StageSyncJobs(jobs, nil, 0); err != nil {
		t.Fatal(err)
	}
	if err := st.FailSyncJob(jobs[0].ID, -1); err != nil {
		t.Fatal(err)
	}

	info, err := st.GetSyncJob(jobs[0].ID)
	if err != nil || !info.Paused || info.CursorID != 42 || info.Messages != 2 {
		t.Fatalf("paused job info: %+v %v", info, err)
	}
	if strings.Contains(info.Preview, secret) || !strings.HasPrefix(info.Preview, "用 ") || strings.Contains(info.Preview, "\n") {
		t.Fatalf("preview must be redacted and collapsed: %q", info.Preview)
	}
	if n := len([]rune(info.Preview)); n > syncJobPreviewRunes+1 {
		t.Fatalf("preview not truncated: %d runes", n)
	}

	if _, err := st.DropPausedSyncJob(jobs[1].ID); err == nil || !strings.Contains(err.Error(), "not paused") {
		t.Fatalf("queued job must be refused: %v", err)
	}
	if _, err := st.DropPausedSyncJob(9999); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing job must be reported: %v", err)
	}
	dropped, err := st.DropPausedSyncJob(jobs[0].ID)
	if err != nil || dropped.ID != jobs[0].ID || dropped.Source != "wake" {
		t.Fatalf("drop paused: %+v %v", dropped, err)
	}
	left, _ := st.ListSyncJobs(0)
	if len(left) != 1 || left[0].ID != jobs[1].ID {
		t.Fatalf("only the queued job should remain: %+v", left)
	}
}
