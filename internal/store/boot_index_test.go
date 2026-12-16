package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/project"
)

func TestBuildBootIndexSectionBoundsAndDeterminism(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	proj := project.Identity{Key: "p1", Name: "p1", Root: filepath.Join(home, "p1")}
	_ = st.UpsertProject(proj)

	notes := "# Notes\n- Deploy via Caddy reverse proxy on the VPS"
	_, _ = st.AddFact(Fact{Scope: ScopeProject, ProjectKey: "p1", Category: "decision", Content: "Deploy via Caddy reverse proxy on the VPS"})
	expired, _ := st.AddFact(Fact{Scope: ScopeProject, ProjectKey: "p1", Category: "planned", Content: "Old plan to migrate CI", ExpiresAt: time.Now().Unix() - 10})
	noisy, _ := st.AddFact(Fact{Scope: ScopeProject, ProjectKey: "p1", Content: "Noise fact recalled but never used"})
	for i := 0; i < 5; i++ {
		_, _, _ = st.RecordRecallAttribution([]string{noisy.ID}, nil)
	}
	for i := 0; i < 10; i++ {
		_, _ = st.AddFact(Fact{Scope: ScopeProject, ProjectKey: "p1", Category: "pitfall", Content: fmt.Sprintf("Pitfall %02d: module%02d needs explicit timeout %ds %s", i, i, i+1, strings.Repeat("detail ", 20))})
	}
	used, _ := st.AddFact(Fact{Scope: ScopeProject, ProjectKey: "p1", Category: "fact", Content: "Hot fact: staging DB lives on port 5433"})
	_, _, _ = st.RecordRecallAttribution([]string{used.ID}, []string{used.ID})

	now := time.Now().Unix()
	out := st.BuildBootIndexSection(proj, notes, 6, 600, now)
	if out == "" {
		t.Fatalf("expected index section")
	}
	lines := strings.Split(out, "\n")
	if len(lines)-1 > 6 || len(out) > 600 {
		t.Fatalf("index exceeded bounds: %d lines / %d bytes", len(lines)-1, len(out))
	}
	if !strings.Contains(lines[1], "Hot fact") {
		t.Fatalf("most-used fact must lead the index, got %q", lines[1])
	}
	for _, bad := range []string{"Deploy via Caddy", expired.Content, noisy.Content} {
		if strings.Contains(out, bad) {
			t.Fatalf("index must skip notes-covered, expired and noisy facts; found %q", bad)
		}
	}
	for _, ln := range lines[1:] {
		if r := []rune(strings.TrimPrefix(ln, "- ")); len(r) > 90+len("(pitfall) ")+1 {
			t.Fatalf("index line too long: %q", ln)
		}
	}
	if again := st.BuildBootIndexSection(proj, notes, 6, 600, now); again != out {
		t.Fatalf("index must be byte-identical for identical data")
	}
	if st.BuildBootIndexSection(proj, notes, 0, 600, now) != "" {
		t.Fatalf("max_lines=0 must disable the index")
	}
	if small := st.BuildBootIndexSection(proj, notes, 6, 200, now); len(small) > 200 {
		t.Fatalf("byte budget not enforced: %d", len(small))
	}
}

func TestBuildBootIndexSectionHubChildren(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	hubRoot := filepath.Join(home, "hub")
	for _, n := range []string{"beta", "alpha"} {
		_ = os.MkdirAll(filepath.Join(hubRoot, n), 0o755)
	}
	_, _ = st.UpsertProjectRecord(ProjectRecord{Key: "hub", Name: "hub", Root: hubRoot, Role: project.RoleHub})
	_, _ = st.UpsertProjectRecord(ProjectRecord{Key: "b", Name: "beta", Root: filepath.Join(hubRoot, "beta"), Role: project.RoleProject, Summary: "Beta service"})
	_, _ = st.UpsertProjectRecord(ProjectRecord{Key: "a", Name: "alpha", Root: filepath.Join(hubRoot, "alpha"), Role: project.RoleProject})
	out := st.BuildBootIndexSection(project.Identity{Key: "hub", Name: "hub", Root: hubRoot}, "# Hub notes", 6, 600, time.Now().Unix())
	if !strings.Contains(out, "Hub Subprojects: 2") || strings.Index(out, "- alpha") > strings.Index(out, "- beta: Beta service") {
		t.Fatalf("expected sorted hub child listing, got %q", out)
	}
}
