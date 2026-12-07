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
	Detail     string `json:"detail,omitempty"`
}

func AllHosts() []string {
	return []string{HostClaude, HostCodex, HostAntigravity, HostGemini}
}

func HostConfigPath(host string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch host {
	case HostClaude:
		return filepath.Join(home, ".claude", "settings.json"), nil
	case HostCodex:
		return filepath.Join(home, ".codex", "hooks.json"), nil
	case HostAntigravity:
		return filepath.Join(home, ".gemini", "config", "hooks.json"), nil
	case HostGemini:
		return filepath.Join(home, ".gemini", "settings.json"), nil
	default:
		return "", fmt.Errorf("unsupported host %q (expected claude|codex|antigravity|gemini)", host)
	}
}

func StatusAll() []HostStatus {
	var out []HostStatus
	for _, h := range AllHosts() {
		out = append(out, Status(h))
	}
	return out
}

func Status(host string) HostStatus {
	p, err := HostConfigPath(host)
	if err != nil {
		return HostStatus{Host: host, Detail: err.Error()}
	}
	st := HostStatus{Host: host, ConfigPath: p}
	raw, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			st.Detail = "config file not present"
			return st
		}
		st.Detail = err.Error()
		return st
	}
	st.Exists = true
	st.Installed = hasProMemoryHookMarker(string(raw))
	return st
}

func Install(host, binPath string, dryRun bool) (string, error) {
	p, err := HostConfigPath(host)
	if err != nil {
		return "", err
	}
	cmdBin := quoteCommand(binPath)
	root, err := loadJSONObject(p)
	if err != nil {
		return p, err
	}

	switch host {
	case HostAntigravity:
		root["pro-memory"] = map[string]any{
			"SessionStart": []map[string]any{
				{"type": "command", "command": cmdBin + " hook --host antigravity --event session-start", "timeout": 2},
			},
			"PreInvocation": []map[string]any{
				{"type": "command", "command": cmdBin + " hook --host antigravity --event prompt", "timeout": 3},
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
				{"type": "command", "command": cmdBin + " hook --host claude --event prompt", "timeout": 3},
			},
		})
		upsertGroupedHook(hooksObj, "Stop", map[string]any{
			"matcher": "",
			"hooks": []map[string]any{
				{"type": "command", "command": cmdBin + " hook --host claude --event stop", "async": true, "timeout": 2},
			},
		})

	case HostCodex:
		target := root
		if _, hasHooks := root["hooks"]; hasHooks || len(root) == 0 {
			target = ensureMap(root, "hooks")
		}
		upsertGroupedHook(target, "SessionStart", map[string]any{
			"hooks": []map[string]any{
				{"type": "command", "command": cmdBin + " hook --host codex --event session-start", "timeout": 2},
			},
		})
		upsertGroupedHook(target, "UserPromptSubmit", map[string]any{
			"hooks": []map[string]any{
				{"type": "command", "command": cmdBin + " hook --host codex --event prompt", "timeout": 3},
			},
		})
		upsertGroupedHook(target, "Stop", map[string]any{
			"hooks": []map[string]any{
				{"type": "command", "command": cmdBin + " hook --host codex --event stop", "timeout": 2},
			},
		})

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
	default:
		return p, fmt.Errorf("unsupported host %q", host)
	}

	if dryRun {
		return p, nil
	}
	return p, saveJSONObjectWithBackup(p, root)
}

func Uninstall(host string, dryRun bool) (string, error) {
	p, err := HostConfigPath(host)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
		return p, nil
	}
	root, err := loadJSONObject(p)
	if err != nil {
		return p, err
	}

	switch host {
	case HostAntigravity:
		delete(root, "pro-memory")
	case HostClaude, HostGemini:
		if hooksObj, ok := root["hooks"].(map[string]any); ok {
			removeProMemoryEntries(hooksObj)
		}
	case HostCodex:
		if hooksObj, ok := root["hooks"].(map[string]any); ok {
			removeProMemoryEntries(hooksObj)
		} else {
			removeProMemoryEntries(root)
		}
	default:
		return p, fmt.Errorf("unsupported host %q", host)
	}

	if dryRun {
		return p, nil
	}
	return p, saveJSONObjectWithBackup(p, root)
}

func upsertGroupedHook(parent map[string]any, eventKey string, entry map[string]any) {
	var filtered []any
	if existing, ok := parent[eventKey].([]any); ok {
		for _, item := range existing {
			if !containsProMemory(item) {
				filtered = append(filtered, item)
			}
		}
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
		var kept []any
		for _, item := range list {
			if !containsProMemory(item) {
				kept = append(kept, item)
			}
		}
		parent[eventKey] = kept
	}
}

func containsProMemory(v any) bool {
	b, err := json.Marshal(v)
	if err != nil {
		return false
	}
	return hasProMemoryHookMarker(string(b))
}

func hasProMemoryHookMarker(s string) bool {
	return proMemoryHookRe.MatchString(s)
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
	if orig, err := os.ReadFile(path); err == nil {
		bak := fmt.Sprintf("%s.pro-memory-%s.bak", path, time.Now().Format("20060102-150405"))
		_ = os.WriteFile(bak, orig, 0o600)
	}
	data, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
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

func quoteCommand(binPath string) string {
	binPath = strings.TrimSpace(binPath)
	if binPath == "" {
		return "pro-memory"
	}
	if strings.ContainsAny(binPath, " \t") && !strings.HasPrefix(binPath, `"`) {
		return `"` + binPath + `"`
	}
	return binPath
}
