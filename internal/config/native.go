package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Older hand-edited files can have a Wake path but no explicit mode. Treat
// those as legacy too, without resolving or probing the retired path.
func (c *Config) decode(data []byte) error {
	if err := json.Unmarshal(data, c); err != nil {
		return err
	}
	c.Normalize()
	if err := c.validateFolderRules(); err != nil {
		return err
	}
	if c.Collector.LegacyMode == "" && bytes.Contains(data, []byte(`"wake_db_path"`)) {
		var legacy struct {
			Collector struct {
				Path json.RawMessage `json:"wake_db_path"`
			} `json:"collector"`
		}
		if json.Unmarshal(data, &legacy) == nil && legacy.Collector.Path != nil {
			c.Collector.LegacyMode = "auto"
		}
	}
	return nil
}

// Legacy modes never imply permission to read an agent's native files.
func (c *CollectorConfig) normalizeSources() {
	switch c.Mode {
	case "", "native":
		c.Mode = "native"
	case "auto", "wake":
		c.LegacyMode, c.Mode = c.Mode, "native"
	case "hook":
		c.LegacyMode, c.Mode = c.Mode, "off"
	default:
		c.Mode = "off"
	}
	if c.Roots == nil {
		c.Roots = map[string]string{}
	}
	if c.ExtraRoots == nil {
		c.ExtraRoots = map[string][]string{}
	}
	if c.Since == nil {
		c.Since = map[string]int64{}
	}
	c.ExtractDisabled = normalizeExtractDisabled(c.ExtractDisabled)
}

func (c CollectorConfig) MigrationHint() string {
	if c.LegacyMode == "" {
		return ""
	}
	return "旧采集模式已停用，Hook 仅负责注入与召回。请选择原生会话目录并开启采集。默认只提炼启用后的新增消息。如需补齐旧库切换后到启用前仍保留的消息，请在首次启用来源时同时开启“也提炼近期历史”（collector.history）。已记录旧库切换时间时，此前的消息只供查看。"
}

func validRoot(path string) bool {
	if !filepath.IsAbs(path) || strings.ContainsAny(path, "\x00\r\n") {
		return false
	}
	// Never let a drive root or filesystem root become a recursive watch.
	clean := filepath.Clean(path)
	return filepath.Dir(clean) != clean
}

func (c CollectorConfig) validateRoots(home string) error {
	for _, host := range c.ExtractDisabled {
		if _, ok := normalizeSource(host); !ok {
			return fmt.Errorf("invalid collector.extract_disabled entry %q", host)
		}
	}
	for host, path := range c.Roots {
		if h, ok := normalizeSource(host); !ok || h != host || !validRoot(path) {
			return fmt.Errorf("invalid collector.root.%s: expected a supported host and an absolute session directory", host)
		}
	}
	for host, dirs := range c.ExtraRoots {
		if err := validateExtras(host, dirs, c.Roots[host], home); err != nil {
			return err
		}
	}
	return nil
}

func (c *CollectorConfig) setRoot(host, path string) error {
	h, ok := normalizeSource(host)
	if !ok {
		return fmt.Errorf("invalid collector host %q (expected %s)", host, strings.Join(sourceIDs, "|"))
	}
	if path != "" && !validRoot(path) {
		return fmt.Errorf("collector.root.%s requires an absolute session directory or an empty value", h)
	}
	roots := maps.Clone(c.Roots)
	if path == "" {
		delete(roots, h)
	} else {
		if roots == nil {
			roots = map[string]string{}
		}
		roots[h] = filepath.Clean(path)
	}
	c.Roots = roots
	return nil
}

// ActiveRoots returns the authorized history directories independently of
// per-host Hook settings. Check Service.Enabled separately.
func (c CollectorConfig) ActiveRoots() map[string]string {
	if c.Mode != "native" {
		return map[string]string{}
	}
	return c.configuredRoots()
}

func (c CollectorConfig) configuredRoots() map[string]string {
	out := map[string]string{}
	for _, host := range sourceIDs {
		if c.Roots[host] == "" && len(c.ExtraRoots[host]) == 0 {
			continue
		}
		if path := c.Roots[host]; validRoot(path) {
			out[host] = filepath.Clean(path)
		}
		if SupportsExtraRoots(host) {
			for _, path := range c.ExtraRoots[host] {
				if validRoot(path) {
					out[SourceGrantID(host, path)] = filepath.Clean(path)
				}
			}
		}
	}
	return out
}

// Compare the persisted grant to the final edit, including GUI batch changes.
// Remember a revoked host even after its directory is cleared: a later grant
// must never implicitly send the intervening messages to the model.
func (c *Config) prepareCollectorSave(home string) error {
	if err := c.Collector.validateRoots(home); err != nil {
		return err
	}
	old := Default()
	path := ConfigPath(home)
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil {
		if err := old.decode(data); err != nil {
			return fmt.Errorf("read previous config: %w", err)
		}
		if old.Collector.LegacyMode != "" {
			if err := backupLegacyConfig(path, data); err != nil {
				return err
			}
		}
	}
	c.Collector.Roots = maps.Clone(c.Collector.Roots)
	c.Collector.ExtraRoots = cloneExtraRoots(c.Collector.ExtraRoots)
	previous := old.Collector.configuredRoots()
	// Keep exact persisted spellings for job ownership and references.
	for host, dir := range c.Collector.Roots {
		if SupportsExtraRoots(host) {
			if former := previous[SourceGrantID(host, dir)]; former != "" {
				c.Collector.Roots[host] = former
			}
		}
	}
	for host, dirs := range c.Collector.ExtraRoots {
		for i, dir := range dirs {
			if primary := previous[host]; primary != "" && SourceRootIdentity(primary) == SourceRootIdentity(dir) {
				dirs[i] = primary
				continue
			}
			if before := previous[SourceGrantID(host, dir)]; before != "" {
				dirs[i] = before
				continue
			}
			info, err := os.Lstat(dir)
			if (err == nil && !info.IsDir()) || (err != nil && !errors.Is(err, os.ErrNotExist)) {
				return fmt.Errorf("collector.extra_roots.%s requires an accessible session directory", host)
			}
			dirs[i] = filepath.Clean(dir)
		}
	}
	next := c.Collector.configuredRoots()
	since := maps.Clone(old.Collector.Since)
	now := time.Now().Unix()
	for host, before := range previous {
		if after := next[host]; after == "" || SourceRootIdentity(before) != SourceRootIdentity(after) {
			since[host] = now
			// Moving a primary directory to an extra slot must not make it
			// eligible for a second historical extraction.
			if SupportsExtraRoots(host) {
				since[SourceGrantID(host, before)] = now
			}
		}
	}
	for host, after := range next {
		before := previous[host]
		if before != "" && before != after && SourceRootIdentity(before) == SourceRootIdentity(after) {
			after = before
			c.Collector.Roots[host] = before
		}
		if old.Collector.ExtractEnabled(host) != c.Collector.ExtractEnabled(host) {
			// Timestamps have second precision and Since is inclusive. On
			// resume the current second can still contain browse-only turns.
			since[host] = now
			if c.Collector.ExtractEnabled(host) {
				since[host]++
			}
			continue
		}
		// Only a direct move between two active slots preserves authority.
		// A revoked directory or a restarted collector keeps the new cutoff.
		if old.Service.Enabled && c.Service.Enabled && old.Collector.Mode == "native" && c.Collector.Mode == "native" {
			if prior, ok := ResolveSourceGrant(previous, host, after); ok && prior != host {
				if cutoff := old.Collector.Since[prior]; cutoff > 0 {
					since[host] = cutoff
				} else if old.Collector.History && c.Collector.History {
					delete(since, host)
				} else {
					since[host] = now
				}
				continue
			}
		}
		if SupportsExtraRoots(host) && before == "" {
			if key := SourceGrantID(host, after); previous[key] != "" || since[key] > 0 {
				since[host] = now
			}
		}
		switch {
		case before == "" && since[host] == 0:
			if !c.Collector.History {
				since[host] = now
			}
		case before != after || (c.Service.Enabled && !old.Service.Enabled) ||
			(c.Collector.Mode == "native" && old.Collector.Mode == "off"):
			since[host] = now
		}
	}
	c.Collector.Since = since
	return nil
}

func backupLegacyConfig(path string, data []byte) error {
	name := path + ".pre-native.bak"
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		old, readErr := os.ReadFile(name)
		if readErr == nil && bytes.Equal(old, data) {
			return nil
		}
		// A user may have restored a different legacy config. Preserve both.
		f, err = os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".pre-native-*.bak")
	}
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return err
	}
	return nil
}
