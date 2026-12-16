package hook

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestSessionStartIndexSlotPlacementAndDisable(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	proj := project.Identity{Key: "idx-1", Name: "idx", Root: filepath.Join(home, "idx")}
	_ = st.UpsertProject(proj)
	_, _, _ = st.WriteProjectNotesWithBytes(proj, "# Notes\n- Build with go 1.27", 40, 4096)
	_, _ = st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: proj.Key, Category: "pitfall", Content: "Windows release needs CGO_ENABLED=0"})
	_ = st.Close()

	cfg := config.Default()
	withIndex := buildSessionStartContext(home, cfg, proj)
	notesAt := strings.Index(withIndex, "[Project Notes: idx]")
	indexAt := strings.Index(withIndex, "[More Project Facts")
	digestAt := strings.Index(withIndex, "[pro-memory sync digest")
	if notesAt < 0 || indexAt < notesAt || digestAt < indexAt {
		t.Fatalf("index slot must sit between notes and digest:\n%s", withIndex)
	}
	if again := buildSessionStartContext(home, cfg, proj); again != withIndex {
		t.Fatalf("SessionStart must be byte-identical when data is unchanged")
	}

	cfg.Limits.ProjectIndexMaxLines = 0
	disabled := buildSessionStartContext(home, cfg, proj)
	if strings.Contains(disabled, "More Project Facts") {
		t.Fatalf("index must be absent when disabled")
	}
	// With the slot disabled the prefix up to the digest is exactly the pre-v6 header.
	if !strings.HasPrefix(withIndex, disabled[:strings.Index(disabled, "[pro-memory sync digest")]) {
		t.Fatalf("index slot must not alter the cached prefix (profile + notes)")
	}
}
