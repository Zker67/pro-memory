package historysource

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// CurrentProfile checks the foreground client's expected root. Alternate
// profiles can only use commands after the user switches environments.
func CurrentProfile(host, root string) bool {
	roots := SuggestedRoots(host)
	if len(roots) == 0 {
		return false
	}
	first := roots[0]
	if SamePath(root, first) {
		return true
	}
	switch host {
	case "codex":
		return SamePath(root, filepath.Join(first, "sessions"))
	case "claude", "factory", "cursor", "qoder", "codebuddy", "kiro", "grok", "pi", "omp":
		return SamePath(filepath.Dir(first), root)
	}
	return false
}

// Suggestions are purely lexical. Never touch client profiles in this helper,
// on the Hook path or just because a settings pane is visible.
func SuggestedRoots(host string) []string {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return nil
	}
	return sourceLocations(host, home, os.Getenv)
}

func sourceLocations(host, home string, env func(string) string) []string {
	var roots []string
	add := func(base, rel string) {
		if !filepath.IsAbs(base) || strings.HasPrefix(filepath.ToSlash(base), "//") || filepath.Dir(filepath.Clean(base)) == filepath.Clean(base) {
			return
		}
		dir := filepath.Join(base, filepath.FromSlash(rel))
		if !slices.ContainsFunc(roots, func(s string) bool { return SamePath(s, dir) }) {
			roots = append(roots, dir)
		}
	}
	user := func(rel string) { add(home, rel) }
	override := func(name, rel string) { add(env(name), rel) }
	configDir := filepath.Join(home, ".config")
	switch runtime.GOOS {
	case "windows":
		configDir = env("APPDATA")
		if configDir == "" {
			configDir = filepath.Join(home, "AppData", "Roaming")
		}
	case "darwin":
		configDir = filepath.Join(home, "Library", "Application Support")
	default:
		if dir := env("XDG_CONFIG_HOME"); filepath.IsAbs(dir) {
			configDir = dir
		}
	}
	data := func(rel string) { override("XDG_DATA_HOME", rel); user(".local/share/" + rel) }
	switch host {
	case "codex":
		if d := env("CODEX_HOME"); strings.EqualFold(filepath.Base(d), ".codex") {
			add(d, "")
		} else {
			add(d, "sessions")
			add(d, "archived_sessions")
		}
		user(".codex")
	case "claude":
		override("CLAUDE_CONFIG_DIR", "projects")
		user(".claude/projects")
	case "gemini":
		override("GEMINI_CLI_HOME", ".gemini")
		user(".gemini")
	case "cursor":
		user(".cursor/projects")
	case "cursor_ide":
		add(configDir, "Cursor/User")
	case "factory":
		user(".factory/sessions")
	case "antigravity":
		user(".gemini")
		for _, name := range []string{"antigravity", "antigravity-ide", "antigravity-cli"} {
			user(".gemini/" + name)
		}
	case "hermes":
		override("HERMES_HOME", "")
		user(".hermes")
		override("LOCALAPPDATA", "hermes")
	case "opencode", "kilo":
		data(host)
	case "kilocode":
		for _, editor := range []string{"Code", "Code - Insiders", "Cursor", "VSCodium", "Windsurf"} {
			add(configDir, editor+"/User/globalStorage/kilocode.kilo-code/tasks")
		}
	case "copilot":
		user(".copilot")
	case "openclaw":
		override("OPENCLAW_STATE_DIR", "agents")
		user(".openclaw/agents")
		user(".clawdbot/agents")
	case "pi", "omp":
		user("." + host + "/agent/sessions")
	case "kimi":
		if d := env("KIMI_CODE_HOME"); strings.EqualFold(filepath.Base(d), ".kimi-code") {
			add(d, "")
		} else {
			add(d, "sessions")
		}
		user(".kimi-code")
	case "deepseek_harness":
		user(".dsh/sessions")
	case "workbuddy", "codebuddy", "qoder":
		override(strings.ToUpper(host)+"_CONFIG_DIR", "projects")
		user("." + host + "/projects")
	case "kiro":
		user(".kiro/sessions")
		user(".kiro/sessions/cli")
	case "alma":
		add(configDir, "alma")
	case "finch":
		user(".finch/pi/sessions")
	case "qwen_work":
		user(".qwenworkcn/projects")
		user(".qwen/projects")
	case "qwen_legacy":
		user(".qoderworkcn/projects")
	case "grok":
		user(".grok/sessions")
	case "grok_bot":
		add(configDir, "Grok Bot/sand-client-persistence")
		user(".grokbot/exports")
	case "zcode":
		override("ZCODE_STORAGE_DIR", "cli/db")
		user(".zcode")
	case "mimo":
		override("MIMOCODE_HOME", "data")
		data("mimocode")
	case "devin":
		data("devin/cli")
		add(configDir, "devin/cli")
	case "trae_cn":
		user(".trae-cn/memodock")
	case "craft":
		user(".craft-agent/workspaces")
	case "doubao":
		for _, base := range doubaoHomes(home, configDir, env) {
			add(base, "Default/.doubao/agent_mode/workspace/.sessions")
		}
	}
	return roots
}

func doubaoHomes(home, configDir string, env func(string) string) []string {
	if runtime.GOOS != "windows" {
		return []string{filepath.Join(configDir, "Doubao")}
	}
	local := env("LOCALAPPDATA")
	if local == "" {
		local = filepath.Join(home, "AppData", "Local")
	}
	return []string{filepath.Join(local, "Doubao", "User Data"), filepath.Join(local, "Doubao"), filepath.Join(local, "DoubaoWork", "User Data")}
}
