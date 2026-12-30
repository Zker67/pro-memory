package shared

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/testutil"
)

func TestNativeProjectProbeOrderRevocationAndCancellation(t *testing.T) {
	ctx := t.Context()
	s, _, st := fixture(t)
	all := s.WithDiscoveryHome(t.TempDir()).WithNativeScope("all")
	const count = 11
	for range count {
		root := testutil.TempProject(t)
		check(t, st.UpsertProject(project.Resolve(root)))
		autoFile(t, root, "AGENTS.md", "preview")
	}
	query := NativeInput{Agent: "codex", Limit: 20}
	first := must(all.NativeList(ctx, query))
	if first.Total != count {
		t.Fatalf("incomplete aggregate: %d", first.Total)
	}
	again := must(all.NativeList(ctx, query))
	if !slices.EqualFunc(first.Items, again.Items, func(a, b NativeItem) bool {
		return a.Ref == b.Ref && a.ProjectKey == b.ProjectKey && a.Grant == b.Grant
	}) {
		t.Fatal("repeated query depended on probe completion order")
	}
	row := first.Items[count/2]
	record := must(st.GetProjectByKey(row.ProjectKey))
	check(t, os.Rename(filepath.Join(record.Root, "AGENTS.md"), filepath.Join(record.Root, "unlisted.bak")))
	if got := must(all.NativeList(ctx, query)); got.Total != count-1 {
		t.Fatal("a stale project probe outlived its request")
	}
	if _, err := all.NativeRead(ctx, ReadInput{Grant: row.Grant, Ref: row.Ref}); err == nil {
		t.Fatal("read succeeded after source removal")
	}
	// A registered, active project can move offline between queries. Do not
	// discard other workspaces, or let one missing folder leak across scopes.
	root := filepath.Join(t.TempDir(), "offline")
	check(t, st.UpsertProject(project.FromRoot(root)))
	if got := must(all.Settings(ctx)); !got.DiscoveryIncomplete {
		t.Fatal("offline workspace reported as a complete scan")
	}
	if got := must(all.NativeList(ctx, query)); got.Total != count-1 {
		t.Fatal("offline workspace hid other projects")
	}
	if got := must(s.WithDiscoveryHome(t.TempDir()).Settings(ctx)); got.DiscoveryIncomplete {
		t.Fatal("offline workspace leaked into project-only scope")
	}
	check(t, os.MkdirAll(filepath.Join(root, ".git"), 0700))
	if got := must(all.Settings(ctx)); got.DiscoveryIncomplete {
		t.Fatal("offline state persisted after recovery")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := all.NativeList(cancelled, query); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled project scan returned %v", err)
	}
}
