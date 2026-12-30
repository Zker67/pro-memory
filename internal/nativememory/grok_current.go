package nativememory

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

func (d *discovery) grokMemories(base string) {
	legacy, modern := true, true
	if d.in.CurrentOnly {
		mode, status := grokCurrentMode(base, d.useEnv)
		if status != "" && (d.page.GrokStatus == "" || d.page.GrokStatus == "current" || status == "uncertain") {
			d.page.GrokStatus = status
		}
		legacy, modern = mode == "memory", mode == "memory-v2"
	}
	if !legacy && !modern {
		return
	}
	id := d.grokIdentity(base)
	if legacy {
		d.add(filepath.Join(base, "memory/MEMORY.md"), "个人 MEMORY.md", false)
		if id != "" {
			d.candidate(filepath.Join(base, "memory", id, "MEMORY.md"), "项目记忆", true, false)
		}
		d.subfolders(filepath.Join(base, "memory"), "MEMORY.md", "项目记忆", true)
	}
	if modern {
		d.add(filepath.Join(base, "memory-v2/global/MEMORY.md"), "个人记忆索引", false)
		if id != "" {
			d.candidate(filepath.Join(base, "memory-v2/workspaces", id, "MEMORY.md"), "项目记忆索引", true, false)
		}
		d.subfolders(filepath.Join(base, "memory-v2/workspaces"), "MEMORY.md", "项目记忆索引", true)
	}
}

// A saved grant still points at its original file. Switching stores must
// invalidate it, never transfer its permission to a similarly named target.
func CurrentGrokGrant(g Grant, in DiscoveryInput) bool {
	if g.Agent != "grok" {
		return true
	}
	home := in.Home
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	d := discovery{agent: "grok"}
	layout := accountLayouts["grok"]
	for _, base := range d.accountRoots(in, in.Home == "", layout, filepath.Join(home, layout.home)) {
		rel, err := filepath.Rel(base, g.Path)
		if err != nil || !safeBase(base) || !filepath.IsLocal(rel) {
			continue
		}
		name, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
		if sameNativePath(name, "memory") || sameNativePath(name, "memory-v2") {
			mode, _ := grokCurrentMode(base, in.Home == "")
			return mode != "" && sameNativePath(mode, name)
		}
	}
	return true
}

// Grok Build 2bdd1d6a, xai-grok-config-types/src/memory.rs::resolve_settings.
// Remote flags are signed and tied to an identity, release and freshness
// window. An old settings_cache.json cannot prove which account is active.
func grokCurrentMode(base string, useEnv bool) (string, string) {
	present := func(name string) (exists, valid bool) {
		info, err := localStat(filepath.Join(base, name))
		if errors.Is(err, os.ErrNotExist) {
			return false, true
		}
		return err == nil, err == nil && info.IsDir()
	}
	legacy, validLegacy := present("memory")
	modern, validModern := present("memory-v2")
	if !legacy && !modern && validLegacy && validModern {
		return "", ""
	}
	var cfg struct {
		Legacy struct {
			Enabled *bool `toml:"enabled"`
		} `toml:"memory"`
		Modern struct {
			Enabled *bool  `toml:"enabled"`
			Rollout string `toml:"rollout"`
		} `toml:"memory_v2"`
	}
	raw, err := projectMetadata(filepath.Join(base, "config.toml"), 1<<20)
	if err == nil {
		err = toml.Unmarshal(raw, &cfg)
		clear(raw)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", "uncertain"
	}
	env := ""
	if useEnv {
		env = strings.ToLower(strings.TrimSpace(os.Getenv("GROK_MEMORY")))
	}
	if env == "false" || env == "0" || env == "off" {
		return "", "unavailable"
	}
	v2 := cfg.Modern.Enabled
	if cfg.Legacy.Enabled != nil && !*cfg.Legacy.Enabled && (v2 == nil || !*v2) && env != "true" && env != "1" && env != "on" {
		return "", "unavailable"
	}
	if v2 == nil && (legacy == modern || !validLegacy || !validModern) {
		return "", "uncertain"
	}
	// A v2 opt-in never falls back to legacy when the selected directory is
	// empty or missing. Shadow/record-only modes do not expose v2 memory.
	if v2 != nil && *v2 || v2 == nil && modern {
		if !modern || !validModern || cfg.Modern.Rollout != "" && cfg.Modern.Rollout != "active" {
			return "", "unavailable"
		}
		return "memory-v2", "current"
	}
	if !legacy || !validLegacy {
		return "", "unavailable"
	}
	return "memory", "current"
}
