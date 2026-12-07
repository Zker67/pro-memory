package collector

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoverLegacyAIMemoryReadOnly(t *testing.T) {
	ws := t.TempDir()

	p1 := filepath.Join(ws, "proj-real", ".ai_memory")
	if err := os.MkdirAll(p1, 0o755); err != nil {
		t.Fatal(err)
	}
	ctxFile := filepath.Join(p1, "1_project_context.md")
	content := "# Context\n- API runs on Fastify with strict Zod validation\n- Never mutate state directly outside store\n"
	if err := os.WriteFile(ctxFile, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	p2 := filepath.Join(ws, "proj-empty", ".ai_memory")
	if err := os.MkdirAll(p2, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p2, "1_project_context.md"), []byte("# Context\n- 待补充\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	bundles, err := DiscoverLegacyAIMemory(ws, true, 3)
	if err != nil {
		t.Fatalf("discover error: %v", err)
	}
	if len(bundles) != 1 {
		t.Fatalf("expected 1 non-empty legacy bundle, got %d", len(bundles))
	}
	facts := ExtractDeterministicLegacyFacts(bundles[0], 10)
	if len(facts) != 2 {
		t.Fatalf("expected 2 extracted facts, got %d (%v)", len(facts), facts)
	}
	if _, err := os.Stat(ctxFile); err != nil {
		t.Fatalf("legacy source file should remain untouched: %v", err)
	}
}
