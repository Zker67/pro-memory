package native

import (
	"path/filepath"
	"strings"

	"github.com/Zker67/pro-memory/internal/redact"
)

// Qoder, Qwen Work, CodeBuddy and WorkBuddy use the same projects tree.
// A workflow journal shares a directory with its agent transcript.
func cliSubagentDir(path string) string {
	name := strings.ToLower(filepath.Base(path))
	if !strings.HasPrefix(name, "agent-") || len(name) <= len("agent-.jsonl") || !strings.HasSuffix(name, ".jsonl") {
		return ""
	}
	dir := filepath.Dir(path)
	if strings.HasPrefix(filepath.Base(dir), "wf_") && filepath.Base(filepath.Dir(dir)) == "workflows" {
		dir = filepath.Dir(filepath.Dir(dir))
	}
	if filepath.Base(dir) != "subagents" {
		return ""
	}
	parent := filepath.Dir(dir)
	if filepath.Base(parent) == "." || filepath.Dir(parent) == parent {
		return ""
	}
	return parent
}

// File stems survive a QoderWork → Qwen Work migration even when directory
// names or row-level session identifiers change. A child's row-level session
// ID can refer to the parent. Keep the child's identity separate.
func cliProjectSession(path string) string {
	id := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if parent := cliSubagentDir(path); parent != "" {
		id = filepath.Base(parent) + "/" + id
	}
	return redact.Sanitize(id)
}

func cliProjectFile(path string, allowQuest bool) bool {
	name := strings.ToLower(filepath.Base(path))
	if !strings.HasSuffix(name, ".jsonl") || strings.HasPrefix(name, ".") {
		return false
	}
	switch name {
	case "journal.jsonl", "history.jsonl", "session_index.jsonl", "session-index.jsonl", "state.jsonl", "memory.jsonl", "events.jsonl", "settings.jsonl", "config.jsonl", "auth.jsonl", "credentials.jsonl":
		return false
	}
	if strings.HasPrefix(name, "agent-") {
		return cliSubagentDir(path) != ""
	}
	dir := filepath.Dir(path)
	parent := filepath.Base(dir)
	if parent == "subagents" || parent == "workflows" || strings.HasPrefix(parent, "wf_") {
		return false
	}
	if parent == "transcript" {
		if !allowQuest {
			return false
		}
		dir = filepath.Dir(dir)
	}
	// Recognize <projects>/<id> and <projects>/<bucket>/<id>. For a
	// custom location the user's selected directory may itself be the bucket.
	if filepath.Base(dir) == "projects" || filepath.Base(filepath.Dir(dir)) == "projects" {
		return true
	}
	for d := dir; d != filepath.Dir(d); d = filepath.Dir(d) {
		switch filepath.Base(d) {
		case "projects", "subagents", "workflows", "memory", "tool-results", "state":
			return false
		}
	}
	return true
}
