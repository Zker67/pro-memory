package nativememory

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// The CLI and the desktop can share a profile and generate two stores in
// parallel. An artifact timestamp or a nonempty database cannot select one.
type codexProfile struct {
	dir    string
	status string
}

func codexStore(ctx context.Context, base string, in DiscoveryInput) codexProfile {
	var cfg struct {
		Memories struct {
			Version   string `toml:"version"`
			DualWrite *bool  `toml:"dual_write"`
		} `toml:"memories"`
	}
	const (
		v1 = "memories"
		v2 = "memories_v2"
	)
	uncertain := codexProfile{status: "uncertain"}
	present := func(name string, dir bool) (bool, bool) {
		info, err := localStat(filepath.Join(base, name))
		if errors.Is(err, os.ErrNotExist) {
			return false, true
		}
		return err == nil, err == nil && info.IsDir() == dir
	}
	has := func(dir string) (bool, bool) {
		folder, ok := present(dir, true)
		db, valid := present(dir+"_1.sqlite", false)
		return folder || db, ok && valid
	}
	legacy, ok1 := has(v1)
	modern, ok2 := has(v2)
	data, err := projectMetadata(filepath.Join(base, "config.toml"), 1<<20)
	if err == nil {
		err = toml.Unmarshal(data, &cfg)
		clear(data)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return uncertain
	}
	selected := ""
	switch cfg.Memories.Version {
	case "v1":
		selected = v1
	case "v2":
		selected = v2
	case "":
		if cfg.Memories.DualWrite != nil && !*cfg.Memories.DualWrite {
			selected = v1
		} else if observed := codexDesktopStore(ctx, base, in); observed != "" {
			// If the selected directory was removed, never silently fall
			// back to a legacy copy simply because it still exists.
			selected = observed
		} else if !legacy && !modern && ok1 && ok2 {
			return codexProfile{}
		} else if legacy && modern {
			return uncertain
		} else if legacy && ok2 {
			selected = v1
		} else if modern && ok1 {
			selected = v2
		}
	default:
		return uncertain
	}
	if selected == "" {
		return uncertain
	}
	if selected == v1 && (!legacy || !ok1) || selected == v2 && (!modern || !ok2) {
		return codexProfile{status: "unavailable"}
	}
	return codexProfile{dir: selected, status: "current"}
}

func (d *discovery) codexProfile(base string) {
	in := d.in
	if d.useEnv {
		in.Home = ""
	}
	p := codexStore(d.ctx, base, in)
	if p.status != "" && (d.page.CodexStatus == "" || d.page.CodexStatus == "current" || p.status == "uncertain") {
		d.page.CodexStatus = p.status
	}
	if p.dir == "" {
		return
	}
	d.add(filepath.Join(base, p.dir+"_1.sqlite"), "全局线程记忆库", false)
	store := filepath.Join(base, p.dir)
	if p.dir == "memories" {
		d.add(store, "默认记忆目录", false)
	} else {
		d.add(filepath.Join(store, "memory_summary.md"), "记忆摘要", false)
	}
	d.add(filepath.Join(store, "rollout_summaries"), "会话记忆摘要", false)
	d.add(filepath.Join(store, "extensions", "ad_hoc", "notes"), "补充记忆", false)
}

// Custom grants remain bound to their original target. Inactive standard
// stores must not bypass selection via a saved grant or an old item reference.
// Independently selected documents outside known profiles are unaffected.
func CurrentCodexGrant(ctx context.Context, g Grant, in DiscoveryInput) bool {
	if g.Agent != "codex" {
		return true
	}
	home := in.Home
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	layout := accountLayouts["codex"]
	d := discovery{ctx: ctx, agent: "codex", in: in}
	base := filepath.Join(home, layout.home)
	profiles := d.accountRoots(in, in.Home == "", layout, base)
	for _, root := range profiles {
		if !safeBase(root) {
			continue
		}
		rel, err := filepath.Rel(root, g.Path)
		if err != nil || !filepath.IsLocal(rel) {
			continue
		}
		name, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
		if !sameNativePath(name, "memories") && !sameNativePath(name, "memories_v2") &&
			!sameNativePath(name, "memories_1.sqlite") && !sameNativePath(name, "memories_v2_1.sqlite") {
			continue
		}
		if selected := os.Getenv("CODEX_HOME"); in.Home == "" && selected != "" && !sameNativePath(selected, root) {
			return false
		}
		p := codexStore(ctx, root, in)
		return p.dir != "" && (sameNativePath(name, p.dir) || sameNativePath(name, p.dir+"_1.sqlite"))
	}
	return true
}
