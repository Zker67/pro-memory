package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

func TestProjectsSetHubRealmCascadesToExistingChildren(t *testing.T) {
	home := t.TempDir()
	hubRoot := testutil.ProjectDir(t, filepath.Join(home, "Zker67"))
	childRoot := testutil.ProjectDir(t, filepath.Join(hubRoot, "notes-app"))
	ownRoot := testutil.ProjectDir(t, filepath.Join(hubRoot, "work-tool"))
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	// Children are registered first (e.g. by hook capture) with no realm anywhere.
	for _, root := range []string{childRoot, ownRoot} {
		if err := st.UpsertProject(project.Resolve(root)); err != nil {
			t.Fatal(err)
		}
	}
	hubKey, childKey, ownKey := project.Resolve(hubRoot).Key, project.Resolve(childRoot).Key, project.Resolve(ownRoot).Key
	st.Close()

	run := func(args ...string) {
		t.Helper()
		stdout := os.Stdout
		devnull, _ := os.Open(os.DevNull)
		os.Stdout = devnull
		defer func() { os.Stdout = stdout; devnull.Close() }()
		if err := cmdProjectsSet(home, args); err != nil {
			t.Fatalf("projects set %v: %v", args, err)
		}
	}
	realmOf := func(key string) string {
		t.Helper()
		st, err := store.Open(home, config.StateDBPath(home))
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		rec, err := st.GetProjectByKey(key)
		if err != nil {
			t.Fatal(err)
		}
		return rec.Realm
	}

	run(hubRoot, "--role", "hub")
	run(ownRoot, "--realm", "lab") // explicit child realm, must never be overridden by the hub
	run(hubRoot, "--realm", "personal")
	if got := realmOf(childKey); got != "personal" {
		t.Fatalf("existing child must inherit hub realm, got %q", got)
	}
	// Re-realming the hub moves children that inherited the old realm, not the explicit one.
	run(hubRoot, "--realm", "work")
	if got := realmOf(childKey); got != "work" {
		t.Fatalf("inherited child must follow hub re-realm, got %q", got)
	}
	if got := realmOf(ownKey); got != "lab" {
		t.Fatalf("explicit child realm must be kept, got %q", got)
	}
	run(hubRoot, "--realm", "none")
	if got := realmOf(childKey); got != "" {
		t.Fatalf("clearing the hub realm clears inherited children, got %q", got)
	}
	if got := realmOf(hubKey); got != "" {
		t.Fatalf("hub realm should be cleared, got %q", got)
	}
}
