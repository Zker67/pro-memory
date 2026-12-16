package hook

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/BurntSushi/toml"
)

type codexEvent struct {
	name, key, action string
	timeout           int
}

var codexEvents = []codexEvent{
	{"SessionStart", "session_start", EventSessionStart, 2},
	{"UserPromptSubmit", "user_prompt_submit", EventPrompt, 4},
	{"Stop", "stop", EventStop, 2},
}

func (e codexEvent) args() string {
	return " hook --host codex --event " + e.action
}

var simpleCodexPath = regexp.MustCompile(`^[\p{L}\p{N}._:/-]+$`)

// A quoted path on its own is a string expression in PowerShell. Keep simple
// commands byte-identical so an upgrade doesn't invalidate existing trust.
func codexWindowsBin(bin string) string {
	if simpleCodexPath.MatchString(bin) {
		return bin
	}
	return "& '" + strings.ReplaceAll(strings.Trim(bin, `"`), "'", "''") + "'"
}

func installCodexHooks(root map[string]any, bin string) error {
	if runtime.GOOS == "windows" {
		bin = codexWindowsBin(bin)
	}
	if _, present := root["hooks"]; present {
		if _, ok := root["hooks"].(map[string]any); !ok {
			return fmt.Errorf("Codex hooks must be an object")
		}
	}
	target := ensureMap(root, "hooks")
	for _, e := range codexEvents {
		if _, present := target[e.name]; present {
			if _, ok := target[e.name].([]any); !ok {
				return fmt.Errorf("Codex %s must be an array of hook groups", e.name)
			}
		}
		// Older installers could put the event beside description instead of under hooks.
		if flat, ok := root[e.name].([]any); ok && eventListHasProMemory(flat) {
			existing, _ := target[e.name].([]any)
			target[e.name] = append(existing, flat...)
			delete(root, e.name)
		}
	}
	for k := range root {
		if k != "hooks" && k != "description" {
			return fmt.Errorf("unexpected top-level field in Codex hooks.json; put event groups under hooks")
		}
	}
	for _, e := range codexEvents {
		cmd := map[string]any{"type": "command", "command": bin + e.args(), "timeout": e.timeout}
		groups, _ := target[e.name].([]any)
		// Trust keys contain both indexes. Keep existing slots (including other
		// handlers in the same group) whenever updating an unrestricted hook.
		placed := false
		var updated []any
		for _, raw := range groups {
			group, _ := raw.(map[string]any)
			handlers, ok := group["hooks"].([]any)
			if !ok {
				updated = append(updated, raw)
				continue
			}
			var keep []any
			for _, handler := range handlers {
				if !isProMemoryCommandEntry(handler) {
					keep = append(keep, handler)
				} else if !placed && (group["matcher"] == nil || group["matcher"] == "" || group["matcher"] == "*") {
					keep = append(keep, cmd)
					placed = true
				}
			}
			if len(keep) > 0 {
				group["hooks"] = keep
				updated = append(updated, group)
			}
		}
		if !placed {
			updated = append(updated, map[string]any{"hooks": []any{cmd}})
		}
		target[e.name] = updated
	}
	return nil
}

type codexHandler struct {
	suffix   string
	command  string
	identity map[string]any
}

// Only a grouped command for the correct event can deliver pro-memory context.
func (e codexEvent) handlers(root map[string]any) []codexHandler {
	hooks, _ := root["hooks"].(map[string]any)
	groups, _ := hooks[e.name].([]any)
	var found []codexHandler
	for i, item := range groups {
		group, _ := item.(map[string]any)
		handlers, _ := group["hooks"].([]any)
		for j, raw := range handlers {
			handler, _ := raw.(map[string]any)
			command, _ := handler["command"].(string)
			if runtime.GOOS == "windows" {
				for _, k := range []string{"commandWindows", "command_windows"} {
					if override, ok := handler[k].(string); ok {
						command = override
					}
				}
			}
			if handler["type"] != "command" || !hasProMemoryHookMarker(command) || !strings.HasSuffix(strings.TrimSpace(command), e.args()) {
				continue
			}
			// Codex hashes the normalized *single* handler, not the file or command alone.
			// See codex-rs/hooks/src/engine/discovery.rs (hook_hash), 0.177.x.
			normalized := map[string]any{"type": "command", "command": command, "async": false, "timeout": 600}
			for _, k := range []string{"async", "timeout", "statusMessage", "onFailure"} {
				if v := handler[k]; v != nil {
					normalized[k] = v
				}
			}
			if normalized["timeout"] == float64(0) {
				normalized["timeout"] = 1
			}
			if limit := handler["additionalContextLimit"]; e.action != EventStop && limit != nil && limit != float64(2500) {
				normalized["additionalContextLimit"] = limit
			}
			identity := map[string]any{"event_name": e.key, "hooks": []any{normalized}}
			if e.action == EventSessionStart && group["matcher"] != nil {
				identity["matcher"] = group["matcher"]
			}
			found = append(found, codexHandler{suffix: fmt.Sprintf(":%s:%d:%d", e.key, i, j), command: command, identity: identity})
		}
	}
	return found
}

func (h codexHandler) hash() string {
	// Match Codex version_for_toml: compact JSON with sorted keys and no HTML escaping.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(h.identity)
	return fmt.Sprintf("sha256:%x", sha256.Sum256(bytes.TrimSuffix(buf.Bytes(), []byte("\n"))))
}

type codexHookState struct {
	Enabled     *bool  `toml:"enabled"`
	TrustedHash string `toml:"trusted_hash"`
}

func codexTrustDetail(path string, root map[string]any) string {
	for k := range root {
		if k != "description" && k != "hooks" {
			return "unexpected top-level field in Codex hooks.json; check the file and review /hooks"
		}
	}
	var cfg struct {
		Features struct {
			Hooks *bool `toml:"hooks"`
		} `toml:"features"`
		Hooks struct {
			State map[string]codexHookState `toml:"state"`
		} `toml:"hooks"`
	}
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(path), "config.toml"))
	if err != nil {
		return "Codex config.toml missing or unreadable; review pro-memory commands in /hooks"
	}
	if _, err := toml.Decode(string(raw), &cfg); err != nil {
		// TOML errors can quote lines containing unrelated credentials.
		return "cannot parse Codex config.toml; check [features] and review /hooks"
	}
	if cfg.Features.Hooks != nil && !*cfg.Features.Hooks {
		return "Codex features.hooks=false; enable hooks in config.toml and review /hooks"
	}
	var issues []string
	for _, e := range codexEvents {
		reason := "untrusted"
		for _, h := range e.handlers(root) {
			state := cfg.Hooks.State[path+h.suffix]
			switch {
			case state.Enabled != nil && !*state.Enabled:
				reason = "disabled"
			case state.TrustedHash == "":
				reason = "untrusted"
			case state.TrustedHash != h.hash():
				reason = "modified (trusted_hash mismatch)"
			case runtime.GOOS == "windows" && strings.HasPrefix(strings.TrimSpace(h.command), `"`):
				reason = "quoted path needs the PowerShell call operator (&); reinstall Codex hooks"
			default:
				reason = ""
			}
			if reason == "" {
				break
			}
		}
		if reason != "" {
			issues = append(issues, e.name+" "+reason)
		}
	}
	if len(issues) > 0 {
		return "Codex: review pro-memory commands in /hooks: " + strings.Join(issues, ", ")
	}
	return ""
}
