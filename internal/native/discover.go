package native

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zker67/pro-memory/internal/config"
)

// Directory discovery never opens a transcript or follows a link.
func LocalDirectory(path string) bool {
	if !filepath.IsAbs(path) || filepath.Dir(path) == path || strings.HasPrefix(filepath.ToSlash(path), "//") {
		return false
	}
	d, err := os.Lstat(path)
	return err == nil && d.IsDir() && realPath(path)
}

func matchesFile(host, path string) bool {
	if host == "cursor_ide" && !strings.EqualFold(filepath.Base(path), "state.vscdb") {
		return false
	}
	parser := parserHost(host)
	return matchPrimary(parser, path) || matchExtra(parser, path) || matchExtension(parser, path)
}

func parserHost(host string) string {
	host = config.SourceBase(host)
	switch host {
	case "cursor_ide":
		return "cursor"
	case "qwen_legacy":
		return "qwen_work"
	default:
		return host
	}
}

// Only inspect names under recognized stores. Bound the work even when an
// environment override accidentally points at a large workspace.
func HasSourceFiles(ctx context.Context, host, root string) bool {
	remaining := 20000
	for _, dir := range directories(host, root) {
		if ctx.Err() != nil || !LocalDirectory(dir) {
			continue
		}
		found := false
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil || remaining <= 0 {
				return filepath.SkipAll
			}
			remaining--
			if err != nil || d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			if d.IsDir() {
				if !sourceDirectory(host, root, path) {
					return filepath.SkipDir
				}
				if path != dir && (d.Name() == "node_modules" || d.Name() == ".git") {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Type().IsRegular() && matchesFile(host, path) {
				found = true
				return filepath.SkipAll
			}
			return nil
		})
		if found {
			return true
		}
	}
	return false
}

// A profile can contain backups, third-party extension data, language
// environments and caches. Apply the same boundary to discovery, watching,
// scanning and pushed paths, even if another source watches an overlapping tree.
func sourceDirectory(host, root, dir string) bool {
	switch host {
	case "hermes", "copilot", "cursor_ide", "cursor", "alma", "factory", "kiro":
	default:
		return true
	}
	if host == "cursor" && !strings.EqualFold(filepath.Base(root), "User") {
		return true
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil || !filepath.IsLocal(rel) {
		return false
	}
	if rel == "." {
		return true
	}
	parts := strings.Split(strings.ToLower(filepath.ToSlash(rel)), "/")
	switch host {
	case "alma":
		return len(parts) == 1 && parts[0] == "exports"
	case "factory":
		return !slices.Contains(parts, "attachments")
	case "kiro":
		return !slices.Contains(parts, "snapshots") && !slices.Contains(parts, "tool-outputs")
	case "hermes":
		return parts[0] == "profiles" && len(parts) <= 2
	case "copilot":
		return false
	default:
		switch strings.ToLower(filepath.Base(root)) {
		case "user":
			return (parts[0] == "globalstorage" && len(parts) == 1) || (parts[0] == "workspacestorage" && len(parts) <= 2)
		case "globalstorage":
			return false
		case "workspacestorage":
			return len(parts) == 1
		}
		return true
	}
}

// WatchDirectoryFilter limits recursive registration, without losing a
// separately granted extension directory inside the Cursor profile.
func WatchDirectoryFilter(cfg config.Config) func(string) bool {
	roots := cfg.Collector.ActiveRoots()
	type grant struct{ host, root, dir string }
	var all []grant
	for host, root := range roots {
		for _, dir := range directories(host, root) {
			all = append(all, grant{host, root, dir})
		}
	}
	return func(path string) bool {
		for _, g := range all {
			if (path == g.dir || strings.HasPrefix(path, g.dir+string(filepath.Separator))) && sourceDirectory(g.host, g.root, path) {
				return true
			}
		}
		return false
	}
}
