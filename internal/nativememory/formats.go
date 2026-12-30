package nativememory

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/Zker67/pro-memory/internal/config"
)

// Reuse the client registry only for identities. Transcript paths never
// provide authorization to read a memory file or its siblings.
var agents = config.SourceIDs()

func knownAgent(id string) bool { return slices.Contains(agents, id) }

func deniedComponent(part string) bool {
	switch part {
	case "..", ".pro-memory", ".ai_memory", ".git", ".svn", ".hg",
		".ssh", ".gnupg", ".aws", ".azure", ".kube", ".docker", ".gcloud", ".keychain",
		"sessions", "archived_sessions", "session", "transcripts", "chats", "conversations",
		"rollouts", "logs", "credentials", "secrets", "credentials.md", "secrets.md", "passwords.md",
		"auth.md", "tokens.md", "private_keys.md", "api_keys.md":
		return true
	}
	return false
}

func buddyExtension(path string) bool {
	return strings.HasSuffix(strings.ToLower(filepath.ToSlash(path)), "/codebuddyextension/data/public/.memories")
}

func safeDirectory(g Grant, path string) bool {
	if home, err := os.UserHomeDir(); err == nil && strings.EqualFold(filepath.Clean(home), path) {
		return false
	}
	name := strings.ToLower(filepath.Base(path))
	if strings.HasPrefix(name, ".") && !(g.Agent == "codebuddy" && buddyExtension(path)) || filepath.Dir(path) == path {
		return false
	}
	// A grant to a single document cannot become a directory grant if the
	// document is replaced by a directory with the same name.
	switch filepath.Ext(name) {
	case ".md", ".mdc", ".rules", ".sqlite", ".db":
		return false
	}
	switch name {
	case "home", "users", "projects", "workspace", "workspaces", "profiles", "appdata",
		"documents", "desktop", "downloads", "library", "tmp", "temp", "config", "brain":
		return false
	}
	return true
}

// Recheck at every enumeration. Never enumerate a project as though it were
// a dedicated collection of Markdown memories, even after the grant was made.
func projectMarker(name string) bool {
	switch strings.ToLower(name) {
	case ".git", ".hg", ".svn", ".pro-memory", ".ai_memory", "go.mod", "package.json",
		"pyproject.toml", "cargo.toml", "pom.xml", "build.gradle", ".venv",
		"sessions", "archived_sessions", "credentials.json", "auth.json", ".env", "settings.json":
		return true
	}
	return false
}

func sameNativePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func personalClaudeConfig(dir string) bool {
	home, err := os.UserHomeDir()
	if err == nil && sameNativePath(filepath.Join(home, ".claude"), dir) {
		return true
	}
	custom := os.Getenv("CLAUDE_CONFIG_DIR")
	return safeBase(custom) && sameNativePath(custom, dir)
}

func directoryKind(g Grant, path string) string {
	name := strings.ToLower(filepath.Base(path))
	parent := strings.ToLower(filepath.Base(filepath.Dir(path)))
	if name == "spaces" && parent == "memory" && g.Agent == "finch" || name == "people" && g.Agent == "alma" {
		return "restricted"
	}
	if strings.Contains(strings.ToLower(filepath.ToSlash(path))+"/", "/.grok/memory-v2/") {
		return "restricted"
	}
	switch g.Agent {
	case "kilo", "kilocode":
		grandparent := strings.ToLower(filepath.Base(filepath.Dir(filepath.Dir(path))))
		if name == "memory-bank" && parent == "rules" && (grandparent == ".kilocode" || grandparent == ".kilo") {
			if g.ProjectKey == "" {
				return "restricted"
			}
			return "md"
		}
	case "mimo":
		if name == "global" && parent == "memory" {
			return "mimo"
		}
		if parent == "projects" && strings.EqualFold(filepath.Base(filepath.Dir(filepath.Dir(path))), "memory") {
			if g.ProjectKey == "" {
				return "restricted"
			}
			return "mimo"
		}
	case "devin":
		if parent == ".devin" && name == "rules" {
			return "md"
		}
	case "omp":
		grandparent := strings.ToLower(filepath.Base(filepath.Dir(filepath.Dir(path))))
		if parent == "memories" && name != "sharpshooter" || parent == "sharpshooter" && grandparent == "memories" || name == "rollout_summaries" && grandparent == "memories" {
			if g.ProjectKey == "" {
				return "restricted"
			}
			switch {
			case name == "rollout_summaries":
				return "summaries"
			case parent == "sharpshooter":
				return "bank"
			default:
				return "omp"
			}
		}
	case "codex":
		if name == "rollout_summaries" && (parent == "memories" || parent == "memories_v2") {
			return "summaries"
		}
		if name == "notes" && parent == "ad_hoc" && strings.EqualFold(filepath.Base(filepath.Dir(filepath.Dir(path))), "extensions") {
			return "memory"
		}
		switch name {
		case "memories":
			return "memory"
		case "rules":
			return "rules"
		}
	case "claude", "zcode", "gemini":
		if g.Agent == "claude" {
			if name == "rules" && parent == ".claude" {
				return "md"
			}
			if parent == "agent-memory" || parent == "agent-memory-local" {
				if g.ProjectKey == "" && (parent == "agent-memory-local" || !personalClaudeConfig(filepath.Dir(filepath.Dir(path)))) {
					return "restricted"
				}
				return "agent-memory"
			}
		}
		if name == "memory" {
			if g.ProjectKey == "" {
				return "restricted"
			}
			return "memory"
		}
	case "hermes":
		if name == "memories" {
			return "hermes"
		}
	case "grok":
		// Only explicit v2 indexes are readable until the reader enforces the
		// client's tombstones, hidden observations and quarantined paths.
		if strings.Contains(strings.ToLower(filepath.ToSlash(path))+"/", "/memory-v2/") {
			return "restricted"
		}
		if name == "memory" && parent == ".grok" {
			return "grok"
		}
		if parent == "memory" && strings.EqualFold(filepath.Base(filepath.Dir(filepath.Dir(path))), ".grok") {
			if g.ProjectKey == "" {
				return "restricted"
			}
			return "grok"
		}
	case "opencode":
		if name == "memory" && parent == "files" {
			return "memory"
		}
		if parent == "projects" && strings.EqualFold(filepath.Base(filepath.Dir(filepath.Dir(path))), "memory") {
			if g.ProjectKey == "" {
				return "restricted"
			}
			return "memory"
		}
	case "trae_cn":
		if name == "memory" && parent == ".trae-cn" {
			return "trae-user"
		}
		if parent == "projects" && strings.EqualFold(filepath.Base(filepath.Dir(filepath.Dir(path))), "memory") {
			if g.ProjectKey == "" {
				return "restricted"
			}
			return "trae-project"
		}
	case "openclaw", "alma", "finch", "qwen_work", "qwen_legacy":
		if name == "memory" {
			return "memory"
		}
	case "cursor", "cursor_ide":
		if parent == ".cursor" && name == "rules" {
			if g.ProjectKey == "" {
				return "restricted"
			}
			return "mdc"
		}
	case "kiro":
		if name == "memories" && (parent == ".kiro" || strings.EqualFold(filepath.Base(filepath.Dir(filepath.Dir(path))), "identities")) {
			return "document"
		}
		if parent == ".kiro" && name == "steering" {
			if g.ProjectKey == "" {
				return "restricted"
			}
			return "md"
		}
	case "copilot":
		if name == "instructions" && (parent == ".github" || parent == ".copilot") {
			if parent == ".github" && g.ProjectKey == "" {
				return "restricted"
			}
			return "copilot-rules"
		}
	case "qoder":
		if parent == ".qoder" && name == "rules" {
			if g.ProjectKey == "" {
				return "restricted"
			}
			return "md"
		}
		if name == "memory" && !strings.EqualFold(filepath.Base(filepath.Dir(filepath.Dir(path))), "projects") {
			return "memory"
		}
		if name == "memory" {
			if g.ProjectKey == "" {
				return "restricted"
			}
			return "memory"
		}
	case "codebuddy", "workbuddy":
		if g.Agent == "codebuddy" && buddyExtension(path) {
			return "buddy-memory"
		}
		if g.Agent == "codebuddy" && parent == "memories" && name == "global" {
			return "memory"
		}
		if g.Agent == "codebuddy" && (name == "memory" || parent == "memories") {
			if g.ProjectKey == "" {
				return "restricted"
			}
			return "memory"
		}
		if parent == ".codebuddy" && name == "rules" {
			return "buddy-rules"
		}
	case "antigravity":
		if name == "artifacts" && strings.EqualFold(filepath.Base(filepath.Dir(filepath.Dir(path))), "knowledge") {
			switch strings.ToLower(filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(path))))) {
			case "antigravity", "antigravity-cli", "antigravity-ide":
				return "memory"
			}
		}
		if name == "rules" && (parent == ".agents" || parent == "config") {
			return "md"
		}
	}
	return ""
}

// Typed, project-only formats must not regain access through the generic
// Markdown path. The root selected for a single file is never enumerated.
func sourceKind(g Grant, dir string) string {
	switch kind := directoryKind(g, dir); kind {
	case "restricted":
		return ""
	case "":
		return "document"
	default:
		return kind
	}
}

// IsGlobalDatabase identifies known database filenames, without opening them.
// The subsequent grant validator checks file metadata and schema.
func IsGlobalDatabase(agent, path string) bool {
	name := strings.ToLower(filepath.Base(path))
	return agent == "codex" && (name == "memories_1.sqlite" || name == "memories_v2_1.sqlite") || agent == "alma" && name == "chat_threads.db"
}

// Grok v2 topic indexes have a separate visibility database per scope.
// Never accept a whole topics directory, staging files or observations.
func grokTopicFile(g Grant, path string) bool {
	if g.Agent != "grok" || g.Writable {
		return false
	}
	name := filepath.Base(path)
	dir := filepath.Dir(path)
	if filepath.Ext(name) != ".md" || strings.HasPrefix(name, ".") || filepath.Base(dir) != "topics" {
		return false
	}
	scope := filepath.Dir(dir)
	parent := filepath.Dir(scope)
	return filepath.Base(scope) == "global" && filepath.Base(parent) == "memory-v2" ||
		g.ProjectKey != "" && filepath.Base(parent) == "workspaces" && filepath.Base(filepath.Dir(parent)) == "memory-v2"
}

func fileKind(g Grant, path string) string {
	// The visibility ledger is mandatory even if a user supplies another
	// client ID with a matching Markdown name.
	if g.Agent != "grok" && strings.Contains(strings.ToLower(filepath.ToSlash(path)), "/.grok/memory-v2/") {
		return ""
	}
	name := strings.ToLower(filepath.Base(path))
	dir := filepath.Dir(path)
	if g.ProjectKey == "" && IsGlobalDatabase(g.Agent, path) {
		return "database"
	}
	if (g.Agent == "cursor" || g.Agent == "cursor_ide") && name == ".cursorrules" && g.ProjectKey != "" {
		return "instruction"
	}
	if g.Agent == "copilot" && name == "copilot-instructions.md" && (strings.EqualFold(filepath.Base(dir), ".copilot") || strings.EqualFold(filepath.Base(dir), ".github") && g.ProjectKey != "") {
		return "instruction"
	}
	if g.Agent == "alma" && strings.EqualFold(filepath.Base(dir), "people") && filepath.Ext(name) == ".md" && !strings.HasPrefix(name, ".") {
		return "memory"
	}
	if g.Agent == "finch" && strings.EqualFold(filepath.Base(dir), "spaces") && strings.EqualFold(filepath.Base(filepath.Dir(dir)), "memory") {
		if g.ProjectKey == "" || strings.HasPrefix(name, ".") || filepath.Ext(name) != ".md" {
			return ""
		}
		return "memory"
	}
	if g.Agent == "craft" && name == "memory.md" && strings.EqualFold(filepath.Base(filepath.Dir(dir)), "projects") {
		if g.ProjectKey == "" {
			return ""
		}
		return "memory"
	}
	if g.Agent == "devin" && name == "global_rules.md" && strings.EqualFold(filepath.Base(dir), ".devin") {
		return "instruction"
	}

	if grokTopicFile(g, path) {
		return "memory"
	}
	if g.Agent == "grok" && name == "memory.md" {
		parent := filepath.Dir(dir)
		if strings.EqualFold(filepath.Base(dir), "global") && strings.EqualFold(filepath.Base(parent), "memory-v2") {
			return "summary"
		}
		if strings.EqualFold(filepath.Base(parent), "workspaces") && strings.EqualFold(filepath.Base(filepath.Dir(parent)), "memory-v2") {
			if g.ProjectKey == "" {
				return ""
			}
			return "summary"
		}
	}
	if g.Agent == "trae_cn" {
		if name == "user_profile.md" && strings.EqualFold(filepath.Base(dir), "memory") {
			return "memory"
		}
		if name == "project_memory.md" && strings.EqualFold(filepath.Base(filepath.Dir(dir)), "projects") {
			if g.ProjectKey == "" {
				return ""
			}
			return "memory"
		}
	}
	if (g.Agent == "kilo" || g.Agent == "kilocode") && strings.EqualFold(filepath.Base(filepath.Dir(dir)), "memory") {
		switch name {
		case "project.md", "environment.md", "corrections.md":
			if g.ProjectKey == "" {
				return ""
			}
			return "memory"
		}
	}
	return childKind(g, sourceKind(g, dir), name)
}

// Unknown Markdown is a document, never evidence of a learned preference.
// Rules remain instructions even when found inside an auto-memory folder.
func childKind(g Grant, kind, name string) string {
	if kind == "" || strings.HasPrefix(name, ".") {
		return ""
	}
	name = strings.ToLower(name)
	ext := filepath.Ext(name)
	switch kind {
	case "mimo":
		if name == "memory.md" || strings.HasPrefix(name, "memory-") && ext == ".md" {
			return "memory"
		}
		return ""
	case "omp":
		switch name {
		case "memory.md", "raw_memories.md", "learned.md":
			return "memory"
		case "memory_summary.md":
			return "summary"
		}
		return ""
	case "bank":
		switch name {
		case "architecture.md", "product.md", "style.md":
			return "memory"
		}
		return ""
	case "copilot-rules":
		if strings.HasSuffix(name, ".instructions.md") {
			return "instruction"
		}
		return ""
	case "summaries":
		if ext == ".md" {
			return "summary"
		}
		return ""
	case "rules", "mdc", "md":
		if ext == "."+kind {
			return "instruction"
		}
		return ""
	case "trae-user":
		if name == "user_profile.md" {
			return "memory"
		}
		return ""
	case "trae-project":
		if name == "project_memory.md" {
			return "memory"
		}
		return ""
	case "buddy-memory":
		if ext == ".mdc" {
			return "memory"
		}
		kind = "memory"
	case "buddy-rules":
		if ext == ".mdc" || ext == ".md" {
			return "instruction"
		}
		return ""
	}
	if kind == "memory" && g.Agent == "gemini" && name == "gemini.md" {
		return "memory"
	}
	if ext != ".md" {
		return ""
	}
	if g.ProjectKey == "" {
		switch name {
		case "memory.md":
			if (g.Agent == "claude" && kind != "agent-memory") || g.Agent == "zcode" {
				return ""
			}
		case "claude.local.md", "agents.local.md", "codebuddy.local.md", "copilot-instructions.md":
			return ""
		}
	}
	switch name {
	case "finch.md", "agents.override.md", "system.md", "append_system.md", "claude.md", "claude.local.md", "agents.md", "agents.local.md", "gemini.md", "skill.md", "copilot-instructions.md",
		"codebuddy.md", "codebuddy.local.md", "soul.md", "identity.md", "bootstrap.md", "heartbeat.md", "tools.md":
		return "instruction"
	}
	switch g.Agent {
	case "codex":
		switch name {
		case "memory.md", "raw_memories.md":
			return "memory"
		case "memory_summary.md":
			return "summary"
		}
	case "claude", "zcode":
		if name == "memory.md" {
			return "memory"
		}
	case "hermes", "openclaw", "alma", "finch", "qwen_work", "qwen_legacy":
		if name == "memory.md" || name == "user.md" {
			return "memory"
		}
	}
	if kind == "grok" && name == "memory.md" {
		return "memory"
	}
	if kind == "memory" || kind == "agent-memory" {
		if name == "memory_summary.md" {
			return "summary"
		}
		return "memory"
	}
	return "document"
}
