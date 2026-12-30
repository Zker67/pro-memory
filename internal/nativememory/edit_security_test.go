//go:build windows || darwin || linux

package nativememory

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestEditSecurityMetadata(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"current", "staged"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := checkEditSecurity(root, "current", "staged"); err != nil {
		t.Fatalf("equivalent permissions: %v", err)
	}
	if !errors.Is(checkEditSecurity(root, "current", "missing"), errEdit) {
		t.Fatal("unreadable security metadata did not block replacement")
	}
	if err := root.Chmod("staged", 0400); err != nil {
		t.Fatal(err)
	}
	defer root.Chmod("staged", 0600)
	if !errors.Is(checkEditSecurity(root, "current", "staged"), errEdit) {
		t.Fatal("different permissions did not block replacement")
	}
}

func TestEditSecurityRefusesACLChange(t *testing.T) {
	home, g, path, input := editFixture(t, "original")
	request := previewEdit(t, home, g, input)
	restrictEditFixture(t, path)
	root, err := os.OpenRoot(g.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	name := filepath.Base(path)
	before, err := editSecurity(root, name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Edit(t.Context(), home, g, request, allowWrite); !errors.Is(err, errEdit) {
		t.Fatalf("expected ACL mismatch, got %v", err)
	}
	assertFile(t, path, "original")
	if after, err := editSecurity(root, name); err != nil || after != before {
		t.Fatalf("original permissions changed: %v", err)
	}
	if entries, err := os.ReadDir(g.Path); err != nil || len(entries) != 1 {
		t.Fatalf("unexpected stage residue: %d entries, %v", len(entries), err)
	}
}
