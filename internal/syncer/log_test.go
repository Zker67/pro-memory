package syncer

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRecentFailureKindsMatchesOnlyKnownErrorsAcrossRotation(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, syncLogFileName)
	old := `{"level":"error","kind":"content_rejection","source":"wake","project_key":"a","cursor_id":7,"messages":1}
{"level":"error","kind":"parse_error","source":"hook-queue","project_key":"a","cursor_id":7,"messages":1}
`
	current := `{"level":"error","kind":"unknown-error-do-not-echo","source":"wake","project_key":"other","cursor_id":7,"messages":1}
{"level":"error","kind":"context_length","source":"hook-queue","project_key":"a","cursor_id":7,"messages":1,"detail":"not exposed"}
{"level":"info","kind":"job_dropped","source":"wake","project_key":"a","cursor_id":8,"messages":1}
{"level":"error","kind":"parse_error","source":"wake","project_key":"a","cursor_id":7,"messages":2}
{"level":"error","kind":"parse_error","source":"wake","project_key":"a","messages":1}
{"level":"error"`
	for name, contents := range map[string]string{path + ".1": old, path: current} {
		if err := os.WriteFile(name, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got := RecentFailureKinds(home)
	if len(got) != 3 || got[FailureTarget{"wake", "a", 7, 1}] != "content_rejection" ||
		got[FailureTarget{"hook-queue", "a", 7, 1}] != "context_length" ||
		got[FailureTarget{"wake", "a", 7, 2}] != "parse_error" {
		t.Fatalf("unexpected failure metadata: %#v", got)
	}
}
