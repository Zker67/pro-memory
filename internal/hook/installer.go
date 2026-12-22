package hook

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var proMemoryHookRe = regexp.MustCompile(`(?i)pro-memory(?:\.exe)?(?:\\?["'])?\s+hook\b`)

type HostStatus struct {
	Host       string `json:"host"`
	ConfigPath string `json:"config_path"`
	Exists     bool   `json:"exists"`
	Installed  bool   `json:"installed"`
	Disabled   bool   `json:"disabled,omitempty"`
	Detail     string `json:"detail,omitempty"`
}

// ApplyDisabledHosts annotates a slice of HostStatus with per-host disabled flags.
func ApplyDisabledHosts(statuses []HostStatus, disabled []string) []HostStatus {
	if len(statuses) == 0 || len(disabled) == 0 {
		return statuses
	}
	set := make(map[string]bool, len(disabled))
	for _, h := range disabled {
		set[strings.ToLower(strings.TrimSpace(h))] = true
	}
	out := make([]HostStatus, len(statuses))
	for i, st := range statuses {
		st.Disabled = set[strings.ToLower(strings.TrimSpace(st.Host))]
		out[i] = st
	}
	return out
}

func AllHosts() []string {
	return []string{HostClaude, HostCodex, HostAntigravity, HostGemini, HostCursor, HostFactory}
}

func HostConfigPath(host string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return hostConfigPathForHome(home, host)
}

func hostConfigPathForHome(home, host string) (string, error) {
	switch host {
	case HostClaude:
		return filepath.Join(home, ".claude", "settings.json"), nil
	case HostCodex:
		// Respect the CLI's config root without redirecting explicitly isolated
		// AtHome callers (e.g. a GUI preview or tests) into the real config.
		if custom := strings.TrimSpace(os.Getenv("CODEX_HOME")); custom != "" {
			if user, err := os.UserHomeDir(); err == nil && filepath.Clean(home) == filepath.Clean(user) {
				if !filepath.IsAbs(custom) {
					return "", fmt.Errorf("CODEX_HOME must be an absolute directory")
				}
				return filepath.Join(custom, "hooks.json"), nil
			}
		}
		return filepath.Join(home, ".codex", "hooks.json"), nil
	case HostAntigravity:
		return filepath.Join(home, ".gemini", "config", "hooks.json"), nil
	case HostGemini:
		return filepath.Join(home, ".gemini", "settings.json"), nil
	case HostCursor:
		return filepath.Join(home, ".cursor", "hooks.json"), nil
	case HostFactory:
		return filepath.Join(home, ".factory", "hooks.json"), nil
	default:
		return "", fmt.Errorf("unsupported host %q (expected claude|codex|antigravity|gemini|cursor|factory)", host)
	}
}

func legacyFactoryHooksPath(home string) string {
	return filepath.Join(home, ".factory", "hooks", "hooks.json")
}

func StatusAll() []HostStatus {
	home, err := os.UserHomeDir()
	if err != nil {
		var out []HostStatus
		for _, h := range AllHosts() {
			out = append(out, HostStatus{Host: h, Detail: err.Error()})
		}
		return out
	}
	return StatusAllAtHome(home)
}

func StatusAllAtHome(home string) []HostStatus {
	var out []HostStatus
	for _, h := range AllHosts() {
		out = append(out, StatusAtHome(home, h))
	}
	return out
}

func Status(host string) HostStatus {
	home, err := os.UserHomeDir()
	if err != nil {
		return HostStatus{Host: host, Detail: err.Error()}
	}
	return StatusAtHome(home, host)
}

func StatusAtHome(home, host string) HostStatus {
	p, err := hostConfigPathForHome(home, host)
	if err != nil {
		return HostStatus{Host: host, Detail: err.Error()}
	}
	st := HostStatus{Host: host, ConfigPath: p}
	raw, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if host == HostFactory {
				legacyPath := legacyFactoryHooksPath(home)
				if _, lErr := os.Stat(legacyPath); lErr == nil {
					st.Detail = "legacy config present at " + legacyPath + " (will be merged on install)"
					return st
				}
			}
			st.Detail = "config file not present"
			return st
		}
		st.Detail = err.Error()
		return st
	}
	st.Exists = true
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return st
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		st.Detail = "invalid JSON: " + err.Error()
		return st
	}
	installed, missing := inspectHostInstalled(host, root)
	st.Installed = installed
	if host == HostCodex && installed {
		st.Detail = codexTrustDetail(p, root)
	} else if host == HostCodex && root["hooks"] == nil && len(root) > 0 && hasProMemoryHookMarker(trimmed) {
		st.Detail = "partial install, Codex requires a top-level hooks object; reinstall and review /hooks"
	} else if !installed && len(missing) > 0 && len(missing) < len(expectedEventsForHost(host)) {
		st.Detail = "partial install, missing events: " + strings.Join(missing, ", ")
	}
	return st
}

func Install(host, binPath string, dryRun bool) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return InstallAtHome(home, host, binPath, dryRun)
}

func InstallAtHome(home, host, binPath string, dryRun bool) (string, error) {
	p, root, err := planInstall(home, host, binPath)
	if err != nil || dryRun {
		return p, err
	}
	return p, saveJSONObjectWithBackup(p, root)
}

// planInstall returns the host config path and the config object with pro-memory hooks upserted.
func planInstall(home, host, binPath string) (string, map[string]any, error) {
	p, err := hostConfigPathForHome(home, host)
	if err != nil {
		return "", nil, err
	}
	cmdBin := quoteCommand(binPath)

	// Factory Droid reads ~/.factory/hooks.json in preference to legacy ~/.factory/hooks/hooks.json
	// once the new file exists. Preserve all legacy hooks by seeding from the legacy file when ~/.factory/hooks.json is absent.
	var root map[string]any
	if host == HostFactory && !fileHasNonEmptyContent(p) {
		legacyPath := legacyFactoryHooksPath(home)
		if fileHasNonEmptyContent(legacyPath) {
			root, err = loadJSONObject(legacyPath)
			if err != nil {
				return p, nil, fmt.Errorf("read legacy factory hooks %s: %w", legacyPath, err)
			}
		}
	}
	if root == nil {
		root, err = loadJSONObject(p)
		if err != nil {
			return p, nil, err
		}
	}

	switch host {
	case HostAntigravity:
		root["pro-memory"] = map[string]any{
			"SessionStart": []map[string]any{
				{"type": "command", "command": cmdBin + " hook --host antigravity --event session-start", "timeout": 2},
			},
			"PreInvocation": []map[string]any{
				{"type": "command", "command": cmdBin + " hook --host antigravity --event prompt", "timeout": 4},
			},
			"Stop": []map[string]any{
				{"type": "command", "command": cmdBin + " hook --host antigravity --event stop", "timeout": 2},
			},
		}

	case HostClaude:
		hooksObj := ensureMap(root, "hooks")
		upsertGroupedHook(hooksObj, "SessionStart", map[string]any{
			"matcher": "",
			"hooks": []map[string]any{
				{"type": "command", "command": cmdBin + " hook --host claude --event session-start", "timeout": 2},
			},
		})
		upsertGroupedHook(hooksObj, "UserPromptSubmit", map[string]any{
			"matcher": "",
			"hooks": []map[string]any{
				{"type": "command", "command": cmdBin + " hook --host claude --event prompt", "timeout": 4},
			},
		})
		upsertGroupedHook(hooksObj, "Stop", map[string]any{
			"matcher": "",
			"hooks": []map[string]any{
				{"type": "command", "command": cmdBin + " hook --host claude --event stop", "async": true, "timeout": 2},
			},
		})

	case HostCodex:
		if err := installCodexHooks(root, cmdBin); err != nil {
			return p, nil, err
		}

	case HostGemini:
		hooksObj := ensureMap(root, "hooks")
		upsertGroupedHook(hooksObj, "SessionStart", map[string]any{
			"matcher": "",
			"hooks": []map[string]any{
				{"name": "pro-memory", "type": "command", "command": cmdBin + " hook --host gemini --event session-start"},
			},
		})
		upsertGroupedHook(hooksObj, "BeforeAgent", map[string]any{
			"matcher": "",
			"hooks": []map[string]any{
				{"name": "pro-memory", "type": "command", "command": cmdBin + " hook --host gemini --event prompt"},
			},
		})
		upsertGroupedHook(hooksObj, "SessionEnd", map[string]any{
			"matcher": "",
			"hooks": []map[string]any{
				{"name": "pro-memory", "type": "command", "command": cmdBin + " hook --host gemini --event stop"},
			},
		})

	case HostCursor:
		if _, hasVer := root["version"]; !hasVer {
			root["version"] = 1
		}
		hooksObj := ensureMap(root, "hooks")
		upsertGroupedHook(hooksObj, "sessionStart", map[string]any{
			"command": cmdBin + " hook --host cursor --event session-start",
			"timeout": 2,
		})
		upsertGroupedHook(hooksObj, "beforeSubmitPrompt", map[string]any{
			"command": cmdBin + " hook --host cursor --event prompt",
			"timeout": 4,
		})
		upsertGroupedHook(hooksObj, "postToolUse", map[string]any{
			"command": cmdBin + " hook --host cursor --event tool-result",
			"timeout": 2,
		})
		upsertGroupedHook(hooksObj, "postToolUseFailure", map[string]any{
			"command": cmdBin + " hook --host cursor --event tool-result",
			"timeout": 2,
		})
		upsertGroupedHook(hooksObj, "stop", map[string]any{
			"command": cmdBin + " hook --host cursor --event stop",
			"timeout": 2,
		})

	case HostFactory:
		upsertGroupedHook(root, "SessionStart", map[string]any{
			"matcher": "",
			"hooks": []map[string]any{
				{"type": "command", "command": cmdBin + " hook --host factory --event session-start", "timeout": 2},
			},
		})
		upsertGroupedHook(root, "UserPromptSubmit", map[string]any{
			"hooks": []map[string]any{
				{"type": "command", "command": cmdBin + " hook --host factory --event prompt", "timeout": 4},
			},
		})
		upsertGroupedHook(root, "Stop", map[string]any{
			"hooks": []map[string]any{
				{"type": "command", "command": cmdBin + " hook --host factory --event stop", "timeout": 2},
			},
		})

	default:
		return p, nil, fmt.Errorf("unsupported host %q", host)
	}
	return p, root, nil
}

func Uninstall(host string, dryRun bool) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return UninstallAtHome(home, host, dryRun)
}

func UninstallAtHome(home, host string, dryRun bool) (string, error) {
	p, root, err := planUninstall(home, host)
	if err != nil || dryRun || root == nil {
		return p, err
	}
	return p, saveJSONObjectWithBackup(p, root)
}

// planUninstall returns the host config path and the config object without pro-memory hooks;
// root is nil when the config file does not exist.
func planUninstall(home, host string) (string, map[string]any, error) {
	p, err := hostConfigPathForHome(home, host)
	if err != nil {
		return "", nil, err
	}
	if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
		return p, nil, nil
	}
	root, err := loadJSONObject(p)
	if err != nil {
		return p, nil, err
	}

	switch host {
	case HostAntigravity:
		delete(root, "pro-memory")
	case HostClaude, HostGemini, HostCursor:
		if hooksObj, ok := root["hooks"].(map[string]any); ok {
			removeProMemoryEntries(hooksObj)
		}
	case HostFactory:
		removeProMemoryEntries(root)
	case HostCodex:
		if hooksObj, ok := root["hooks"].(map[string]any); ok {
			removeProMemoryEntries(hooksObj)
		} else {
			removeProMemoryEntries(root)
		}
	default:
		return p, nil, fmt.Errorf("unsupported host %q", host)
	}
	return p, root, nil
}

// Preview is a host config file before and after a pro-memory hook change. After is byte-identical to
// what Install/Uninstall would write; both are "" for a file that does not exist.
type Preview struct {
	Host    string `json:"host"`
	Path    string `json:"path"`
	Before  string `json:"before"`
	After   string `json:"after"`
	Changed bool   `json:"changed"`
}

// PreviewInstallAtHome shows what InstallAtHome would write, without writing.
func PreviewInstallAtHome(home, host, binPath string) (Preview, error) {
	p, root, err := planInstall(home, host, binPath)
	if err != nil {
		return Preview{Host: host, Path: p}, err
	}
	return newPreview(host, p, root)
}

// PreviewUninstallAtHome shows what UninstallAtHome would write, without writing.
func PreviewUninstallAtHome(home, host string) (Preview, error) {
	p, root, err := planUninstall(home, host)
	if err != nil {
		return Preview{Host: host, Path: p}, err
	}
	return newPreview(host, p, root)
}

func newPreview(host, path string, root map[string]any) (Preview, error) {
	pv := Preview{Host: host, Path: path}
	if raw, err := os.ReadFile(path); err == nil {
		pv.Before = string(raw)
	} else if !errors.Is(err, os.ErrNotExist) {
		return pv, err
	}
	pv.After = pv.Before
	if root != nil {
		data, err := encodeJSONObject(root)
		if err != nil {
			return pv, err
		}
		pv.After = string(data)
	}
	pv.Changed = pv.After != pv.Before
	return pv, nil
}

func expectedEventsForHost(host string) []string {
	switch host {
	case HostAntigravity:
		return []string{"SessionStart", "PreInvocation", "Stop"}
	case HostClaude, HostCodex, HostFactory:
		return []string{"SessionStart", "UserPromptSubmit", "Stop"}
	case HostGemini:
		return []string{"SessionStart", "BeforeAgent", "SessionEnd"}
	case HostCursor:
		return []string{"sessionStart", "beforeSubmitPrompt", "postToolUse", "postToolUseFailure", "stop"}
	default:
		return nil
	}
}

func inspectHostInstalled(host string, root map[string]any) (bool, []string) {
	events := expectedEventsForHost(host)
	if len(events) == 0 || root == nil {
		return false, nil
	}
	var container map[string]any
	switch host {
	case HostAntigravity:
		container, _ = root["pro-memory"].(map[string]any)
	case HostClaude, HostGemini, HostCursor:
		container, _ = root["hooks"].(map[string]any)
	case HostFactory:
		container = root
	case HostCodex:
		var missing []string
		for _, event := range codexEvents {
			if len(event.handlers(root)) == 0 {
				missing = append(missing, event.name)
			}
		}
		return len(missing) == 0, missing
	}
	if container == nil {
		return false, events
	}
	var missing []string
	for _, ev := range events {
		rawList, ok := container[ev].([]any)
		if !ok || !eventListHasProMemory(rawList) {
			missing = append(missing, ev)
		}
	}
	return len(missing) == 0, missing
}

func eventListHasProMemory(list []any) bool {
	for _, item := range list {
		if m, ok := item.(map[string]any); ok {
			if sub, hasSub := m["hooks"].([]any); hasSub {
				for _, elem := range sub {
					if isProMemoryCommandEntry(elem) {
						return true
					}
				}
				continue
			}
		}
		if isProMemoryCommandEntry(item) {
			return true
		}
	}
	return false
}

func upsertGroupedHook(parent map[string]any, eventKey string, entry map[string]any) {
	var filtered []any
	if existing, ok := parent[eventKey].([]any); ok {
		filtered = stripProMemoryFromEventList(existing)
	}
	filtered = append(filtered, entry)
	parent[eventKey] = filtered
}

func removeProMemoryEntries(parent map[string]any) {
	for eventKey, raw := range parent {
		list, ok := raw.([]any)
		if !ok {
			continue
		}
		kept := stripProMemoryFromEventList(list)
		if len(kept) == 0 {
			delete(parent, eventKey)
		} else {
			parent[eventKey] = kept
		}
	}
}

// stripProMemoryFromEventList removes only pro-memory command entries while preserving
// third-party hooks — even when a third-party hook shares the same matcher group.
func stripProMemoryFromEventList(list []any) []any {
	var kept []any
	for _, item := range list {
		if m, ok := item.(map[string]any); ok {
			if sub, hasSub := m["hooks"].([]any); hasSub {
				var keptSub []any
				removedAny := false
				for _, elem := range sub {
					if isProMemoryCommandEntry(elem) {
						removedAny = true
						continue
					}
					keptSub = append(keptSub, elem)
				}
				if !removedAny {
					kept = append(kept, item)
					continue
				}
				if len(keptSub) == 0 {
					continue
				}
				cloned := make(map[string]any, len(m))
				for k, v := range m {
					cloned[k] = v
				}
				cloned["hooks"] = keptSub
				kept = append(kept, cloned)
				continue
			}
		}
		if isProMemoryCommandEntry(item) {
			continue
		}
		kept = append(kept, item)
	}
	return kept
}

func isProMemoryCommandEntry(v any) bool {
	if m, ok := v.(map[string]any); ok {
		if cmd, ok := m["command"].(string); ok {
			return hasProMemoryHookMarker(cmd)
		}
	}
	b, err := json.Marshal(v)
	if err != nil {
		return false
	}
	return hasProMemoryHookMarker(string(b))
}

func hasProMemoryHookMarker(s string) bool {
	return proMemoryHookRe.MatchString(s)
}

func fileHasNonEmptyContent(path string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(raw)) != ""
}

func ensureMap(parent map[string]any, key string) map[string]any {
	if existing, ok := parent[key].(map[string]any); ok && existing != nil {
		return existing
	}
	m := make(map[string]any)
	parent[key] = m
	return m
}

func loadJSONObject(path string) (map[string]any, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return make(map[string]any), nil
		}
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return make(map[string]any), nil
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("parse JSON %s: %w", path, err)
	}
	if obj == nil {
		obj = make(map[string]any)
	}
	return obj, nil
}

func saveJSONObjectWithBackup(path string, obj map[string]any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := encodeJSONObject(obj)
	if err != nil {
		return err
	}
	if orig, err := os.ReadFile(path); err == nil {
		if string(orig) == string(data) {
			return nil
		}
		bak := fmt.Sprintf("%s.pro-memory-%s.bak", path, time.Now().Format("20060102-150405.000000000"))
		if err := os.WriteFile(bak, orig, 0o600); err != nil {
			return fmt.Errorf("back up hooks before writing: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func encodeJSONObject(obj map[string]any) ([]byte, error) {
	data, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// quoteCommand normalizes Windows backslashes to forward slashes so hook commands execute
// cleanly across Git Bash (Claude Code), PowerShell (Codex/Cursor), and cmd.exe (Factory Droid)
// without backslashes being eaten as escape sequences.
func quoteCommand(binPath string) string {
	binPath = strings.TrimSpace(binPath)
	if binPath == "" {
		return "pro-memory"
	}
	trimmed := strings.Trim(binPath, `"`)
	slashed := strings.ReplaceAll(trimmed, `\`, "/")
	if strings.ContainsAny(slashed, " \t") {
		return `"` + slashed + `"`
	}
	return slashed
}
