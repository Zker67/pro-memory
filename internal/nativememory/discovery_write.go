package nativememory

import (
	"path/filepath"
	"strings"
)

// CanWriteSource checks the edit capability of a source format without
// granting access, opening content or promising a particular file is writable.
// The actual item, version and permissions are rechecked when editing.
func CanWriteSource(g Grant) bool {
	if !safeBase(g.Path) || !knownAgent(g.Agent) {
		return false
	}
	g.Writable = true
	if g.ID == "" {
		g.ID = "capability"
	}
	canEdit := func(name string) bool { return Editable(g, g.item(name, "memory", name, 0)) }
	if strings.EqualFold(filepath.Ext(g.Path), ".md") {
		return canEdit(filepath.Base(g.Path))
	}
	switch directoryKind(g, g.Path) {
	case "", "restricted", "document":
		return false
	}
	// Index files, topic documents and TRAE's dedicated files use different
	// allowlists. Run the real validator for each supported document class.
	for _, name := range []string{"MEMORY.md", "topic.md", "user_profile.md", "project_memory.md"} {
		if canEdit(name) {
			return true
		}
	}
	return false
}
