// Package testutil provides isolated project fixtures for integration tests.
package testutil

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Zker67/pro-memory/internal/project"
)

// TempProject creates a new isolated project with automatic cleanup.
func TempProject(t testing.TB) string {
	t.Helper()
	return ProjectDir(t, t.TempDir())
}

// ProjectDir marks a directory under t.TempDir as a distinct repository.
// A build can place temporary directories inside the source checkout.
func ProjectDir(t testing.TB, dir string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if root := project.Resolve(dir).Root; project.RootID(root) != project.RootID(dir) {
		t.Fatalf("test project %q resolved outside its own root: %q", dir, root)
	}
	return dir
}
