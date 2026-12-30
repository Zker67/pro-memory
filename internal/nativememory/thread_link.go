package nativememory

import (
	"path/filepath"
	"strings"
)

// CodexThreadRef computes a candidate key only. The caller must read the
// corresponding grant and recheck its version before following the link.
func CodexThreadRef(g Grant, session string) string {
	if g.Agent != "codex" || !IsGlobalDatabase(g.Agent, g.Path) || session == "" {
		return ""
	}
	return g.reference(session)
}

// CodexThreadHome limits the join to known native carriers. Never accept a
// thread_id pasted into an arbitrary file, instruction, note or title.
func CodexThreadHome(g Grant) string {
	if g.Agent != "codex" {
		return ""
	}
	if IsGlobalDatabase(g.Agent, g.Path) {
		return filepath.Dir(g.Path)
	}
	dir := g.Path
	if strings.EqualFold(filepath.Ext(dir), ".md") {
		dir = filepath.Dir(dir)
	}
	if directoryKind(g, dir) == "summaries" {
		return filepath.Dir(filepath.Dir(dir))
	}
	return ""
}

func CodexHistoryHome(root string) string {
	if name := filepath.Base(root); strings.EqualFold(name, "sessions") || strings.EqualFold(name, "archived_sessions") {
		return filepath.Dir(root)
	}
	return root
}

// CodexThreadID is for an in-process join, never a substitute for a
// grant-bound reference. The passed detail must be a fresh first chunk.
func CodexThreadID(g Grant, doc Detail) string {
	if doc.Agent != "codex" || doc.Grant != g.ID || doc.Ref == "" || CodexThreadHome(g) == "" {
		return ""
	}
	if IsGlobalDatabase(g.Agent, g.Path) {
		if doc.Ref == CodexThreadRef(g, doc.threadKey) {
			return doc.threadKey
		}
		return ""
	}
	// A rollout summary is identified by its structured first line, never
	// by a (possibly abbreviated) slug in the filename or a body search.
	line, _, complete := strings.Cut(doc.Body, "\n")
	id, ok := strings.CutPrefix(strings.TrimSpace(strings.TrimPrefix(line, "\ufeff")), "thread_id: ")
	if !ok || len(id) > 512 || doc.Kind != "summary" || !complete && doc.NextChar != 0 {
		return ""
	}
	return id
}
