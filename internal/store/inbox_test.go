package store

import (
	"encoding/json"
	"path/filepath"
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
