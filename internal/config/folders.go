package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Zker67/pro-memory/internal/project"
)

// FolderRule limits automatic memory features for the reported working directory.
type FolderRule struct {
	Path      string `json:"path"`
	Mode      string `json:"mode"`
	Recursive bool   `json:"recursive"`
}

func (r *FolderRule) UnmarshalJSON(data []byte) error {
	type rule FolderRule
	v := rule{Recursive: true}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		return err
	}
	*r = FolderRule(v)
	return nil
}

func folderKey(path string) string {
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	return strings.TrimRight(filepath.ToSlash(path), "/") + "/"
}

func (c *Config) validateFolderRules() error {
	if len(c.FolderRules) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(c.FolderRules))
	rules := make([]FolderRule, len(c.FolderRules))
	for i, r := range c.FolderRules {
		r.Path = project.WorkingDir(r.Path)
		if r.Path == "" || strings.ContainsRune(r.Path, 0) {
			return fmt.Errorf("folder_rules[%d]: 请选择绝对目录路径", i)
		}
		switch r.Mode {
		case "normal", "history", "off":
		default:
			return fmt.Errorf("folder_rules[%d]: mode must be normal, history or off", i)
		}
		key := folderKey(r.Path)
		if seen[key] {
			return fmt.Errorf("folder_rules[%d]: 目录重复，请编辑已有规则", i)
		}
		seen[key] = true
		rules[i] = r
	}
	c.FolderRules = rules
	return nil
}

// FolderMode applies the most specific matching rule before project resolution.
// Normal leaves service, host and source permissions unchanged.
func (c Config) FolderMode(cwd string) string {
	if len(c.FolderRules) == 0 {
		return "normal"
	}
	path := project.WorkingDir(cwd)
	if path == "" {
		return "normal"
	}
	key := folderKey(path)
	mode, best := "normal", 0
	for _, r := range c.FolderRules {
		root := folderKey(r.Path)
		if key == root {
			return r.Mode
		}
		if r.Recursive && len(root) > best && strings.HasPrefix(key, root) {
			mode, best = r.Mode, len(root)
		}
	}
	return mode
}
