package app

import (
	"testing"

	"github.com/Zker67/pro-memory/internal/store"
)

func TestSyncReportRetainsIncompleteCollectionWarnings(t *testing.T) {
	output := `{"messages_read":2,"errors":[{"kind":"authorization_revoked"}]}`
	got := syncResult(output, "Warning: 1 native sources or files could not be read; check doctor.")
	if !got.Warning || got.FailedBatches != 1 || got.Output != output {
		t.Fatalf("incomplete sync reported as successful: %+v", got)
	}
	if got := syncResult("No new signal messages to consolidate.", ""); got.Warning || got.FailedBatches != 0 {
		t.Fatal("empty queue should not produce a warning")
	}
}

func TestSettingsSnapshotsCannotChangeNativePermissions(t *testing.T) {
	svc, root := openTest(t)
	saved, err := svc.SetConfigs([][2]string{{"collector.root.codex", root}, {"hosts.disabled", "claude"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, cfg := range []Config{saved, svc.Config()} {
		cfg.Collector.Roots["codex"] = "changed"
		cfg.Collector.Since["codex"] = 0
		cfg.Hosts.Disabled[0] = "codex"
		current := svc.Config()
		if current.Collector.Roots["codex"] != root || current.Collector.Since["codex"] == 0 || !current.IsHostDisabled("claude") {
			t.Fatal("editing a config snapshot changed the active permissions")
		}
	}
}

func TestLegacyCapturesAreNotShownAsPendingExtraction(t *testing.T) {
	svc, _ := openTest(t)
	if err := svc.st.EnqueueCapture(store.QueuedEvent{Host: "codex", ProjectKey: "k", Text: "unmatched legacy event"}); err != nil {
		t.Fatal(err)
	}
	status, err := svc.SyncStatus()
	if err != nil || status.PendingCaptures != 0 {
		t.Fatalf("legacy event in status: count %d, err %v", status.PendingCaptures, err)
	}
	captures, err := svc.PendingCaptures(20)
	if err != nil || len(captures) != 0 {
		t.Fatalf("legacy event in workbench: count %d, err %v", len(captures), err)
	}
	if n, err := svc.st.PendingCaptureCount(); err != nil || n != 1 {
		t.Fatalf("status must preserve legacy events for migration: count %d, err %v", n, err)
	}
}
