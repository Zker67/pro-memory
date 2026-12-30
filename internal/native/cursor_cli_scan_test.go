package native_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestCursorRegisteredRootRecheck(t *testing.T) {
	f := newScanFixture(t)
	f.cfg.Collector.Roots = map[string]string{"cursor": f.root}
	f.save(t)
	slug := strings.NewReplacer(":/", "-", "/", "-", " ", "-", "_", "-").Replace(strings.TrimLeft(filepath.ToSlash(f.cwd), "/"))
	path := filepath.Join(f.root, slug, "agent-transcripts", "s", "s.jsonl")
	stamp := time.Unix(f.ts, 0).UTC().Format("Monday, Jan 2, 2006, 3:04 PM (UTC)")
	writeScanFile(t, path, fmt.Sprintf(`{"role":"user","message":{"content":[{"type":"text","text":"<timestamp>%s</timestamp><user_query>question</user_query>"}]}}
{"role":"assistant","message":{"content":[{"type":"text","text":"reply"}]}}
`, stamp))
	check := func(want int) {
		t.Helper()
		got, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0)
		if err != nil || len(got) != want {
			t.Fatalf("expected %d pending, got %d: %v", want, len(got), err)
		}
		for _, r := range got {
			if r.CWD != f.cwd || r.TS != f.ts-f.ts%60 {
				t.Fatalf("incorrect project or turn time: %+v", r)
			}
		}
	}
	if report := f.scan(t); report.Added != 2 {
		t.Fatalf("initial: %+v", report)
	}
	check(0)
	if _, err := f.st.UpsertProjectRecord(store.ProjectRecord{Key: "test", Root: f.cwd, Role: project.RoleProject, Status: project.StatusActive}); err != nil {
		t.Fatal(err)
	}
	if report := f.scan(t); report.Added != 0 || report.Changed != 1 {
		t.Fatalf("resolution: %+v", report)
	}
	check(2)
	if report := f.scan(t); report.Added != 0 || report.Changed != 0 {
		t.Fatalf("no-op: %+v", report)
	}
	if _, err := f.st.UpsertProjectRecord(store.ProjectRecord{Key: "collision", Root: strings.TrimSuffix(f.cwd, "sample-app") + "sample app", Role: project.RoleProject, Status: project.StatusActive}); err != nil {
		t.Fatal(err)
	}
	if report := f.scan(t); report.Added != 0 || report.Changed != 1 {
		t.Fatalf("collision: %+v", report)
	}
	check(0)
}
