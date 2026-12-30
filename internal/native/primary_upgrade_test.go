package native

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrimaryReplayProbe(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "session.jsonl")
	for _, tc := range []struct {
		host, marker string
	}{
		{"codex", "The following is the Codex agent history"},
		{"codex", "<bash-stderr>"},
		{"codex", "<skill>"},
		{"codex", "@zed-industries/codex-acp"},
		{"codex", "Your current thread ID is: foo"},
		{"claude", `<wake reason=\"mention\">`},
		{"claude@010203", `<relay from=\"coordinator\">`},
		{"claude-code", `"turnOrigin":"peer"`},
		{"claude", `"origin":{"kind":"sdk"}`},
		{"claude", `"type":"custom-title","customTitle":"Local session (from a project)"`},
		{"claude", `\u003cwake reason=\"mention\"\u003e`},
	} {
		prefix := strings.Repeat("a", (256<<10)-3)
		log := prefix + tc.marker + strings.Repeat("x", 200)
		if err := os.WriteFile(path, []byte(log), 0600); err != nil {
			t.Fatal(err)
		}
		if replay, err := needsPrimaryReplay(t.Context(), tc.host, root, path, int64(len(prefix))); err != nil || replay {
			t.Fatalf("read past old checkpoint for %s: %v %v", tc.marker, replay, err)
		}
		if replay, err := needsPrimaryReplay(t.Context(), tc.host, root, path, int64(len(log))); err != nil || !replay {
			t.Fatalf("marker crossing a block boundary missed for %s: %v %v", tc.marker, replay, err)
		}
	}
}

func TestPrimaryReplayProbeBoundaries(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "session.jsonl")
	const body = `{"sessionId":"s","type":"user","message":{"content":"hello"}}` + "\n"
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	for _, end := range []int64{0, int64(len(body)), int64(len(body) + 1), -1} {
		replay, err := needsPrimaryReplay(t.Context(), "claude", root, path, end)
		if err != nil || replay != (end < 0 || end > int64(len(body))) {
			t.Fatalf("end=%d: %v %v", end, replay, err)
		}
	}
	if _, err := needsPrimaryReplay(t.Context(), "codex", t.TempDir(), path, 1); !errors.Is(err, errGrant) {
		t.Fatalf("path escaped root: %v", err)
	}
	if _, err := needsPrimaryReplay(t.Context(), "other", root, path, 1); !errors.Is(err, errGrant) {
		t.Fatalf("unsupported source accepted: %v", err)
	}
	if err := os.WriteFile(path+".zst", []byte("archive"), 0600); err != nil {
		t.Fatal(err)
	}
	if replay, err := needsPrimaryReplay(t.Context(), "codex", root, path+".zst", 1); err != nil || !replay {
		t.Fatalf("packed archive should be replayed: %v %v", replay, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := needsPrimaryReplay(ctx, "codex", root, path, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("ignored cancellation: %v", err)
	}
	if linked := filepath.Join(root, "linked.jsonl"); os.Symlink(path, linked) == nil {
		if _, err := needsPrimaryReplay(t.Context(), "codex", root, linked, 1); !errors.Is(err, errGrant) {
			t.Fatalf("followed a link during migration: %v", err)
		}
	}
}
