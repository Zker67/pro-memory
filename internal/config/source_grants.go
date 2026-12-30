package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

const MaxExtraRoots = 20

func SupportsExtraRoots(host string) bool {
	return host == "claude" || host == "antigravity"
}

// SourceBase is for display, parsing and client-wide policy only. Persistence,
// session references and access checks must use the original grant key.
func SourceBase(key string) string {
	host, _, _ := strings.Cut(key, "@")
	return host
}

// SourceRootIdentity normalizes a directory for stable hashes, never for access checks.
func SourceRootIdentity(dir string) string {
	dir = filepath.Clean(dir)
	if runtime.GOOS == "windows" {
		return strings.ToLower(dir)
	}
	return dir
}

// The primary directory keeps its legacy host key. Derive extra keys from the
// directory, never its list position, so removing a sibling cannot move a grant.
func SourceGrantID(host, dir string) string {
	digest := sha256.Sum256([]byte(SourceRootIdentity(dir)))
	return host + "@" + hex.EncodeToString(digest[:12])
}

// NativeMessageUID preserves the original scanner identity. A cleared
// message must reserve this identity in both slots for its own directory.
func NativeMessageUID(host, canonicalRoot, session, branch, id, role string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{host, canonicalRoot, session, branch, id, role}, "\x00")))
	return hex.EncodeToString(sum[:])
}

// ResolveSourceGrant maps a queued message to the currently active slot for
// its exact source directory. A primary/extra swap does not transfer a job
// to the account occupying its old slot. Never use this for session refs.
func ResolveSourceGrant(roots map[string]string, key, dir string) (string, bool) {
	if key == "" || dir == "" {
		return "", false
	}
	base := SourceBase(key)
	if key != base && (!SupportsExtraRoots(base) || SourceGrantID(base, dir) != key) {
		return "", false
	}
	if roots[key] == dir {
		return key, true
	}
	if SupportsExtraRoots(base) {
		other := base
		if key == base {
			other = SourceGrantID(base, dir)
		}
		if roots[other] == dir {
			return other, true
		}
	}
	return "", false
}

// ResolveJobSource keeps native jobs bound to their exact directory. Legacy
// jobs without a recorded directory identify only a client. Do not guess an
// account when multiple grants exist or silently follow an extra directory.
func ResolveJobSource(roots map[string]string, source, agent, dir string) (string, bool) {
	switch source {
	case "native":
	case "wake", "hook-queue", "hook":
		if dir == "" {
			if agent == "" || agent != SourceBase(agent) || roots[agent] == "" || len(GrantKeys(roots, agent)) != 1 {
				return "", false
			}
			return agent, true
		}
	default:
		return "", false
	}
	return ResolveSourceGrant(roots, agent, dir)
}

// GrantKeys returns active grants in client order, primary first. An empty
// host matches all clients. A full grant key matches only that directory.
func GrantKeys(roots map[string]string, host string) []string {
	var keys []string
	base := SourceBase(host)
	for _, id := range sourceIDs {
		if host != "" && base != id {
			continue
		}
		if roots[id] != "" && (host == "" || host == id) {
			keys = append(keys, id)
		}
		if !SupportsExtraRoots(id) {
			continue
		}
		start := len(keys)
		for k, root := range roots {
			if k != id && root != "" && SourceBase(k) == id && (host == "" || host == id || host == k) {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys[start:])
	}
	return keys
}

func cloneExtraRoots(roots map[string][]string) map[string][]string {
	out := maps.Clone(roots)
	for id, dirs := range out {
		out[id] = slices.Clone(dirs)
	}
	return out
}

// ExtraRootsValue is the editable representation of collector.extra_roots.<host>.
func ExtraRootsValue(dirs []string) string {
	if len(dirs) == 0 {
		return ""
	}
	raw, _ := json.Marshal(dirs)
	return string(raw)
}

func (c *CollectorConfig) setExtraRoots(host, value string) error {
	var dirs []string
	if value != "" {
		if err := json.Unmarshal([]byte(value), &dirs); err != nil || dirs == nil {
			return fmt.Errorf("collector.extra_roots.%s requires a JSON list of absolute session directories", host)
		}
	}
	for i, path := range dirs {
		if !validRoot(path) {
			return fmt.Errorf("collector.extra_roots.%s requires absolute session directories", host)
		}
		dirs[i] = filepath.Clean(path)
	}
	// The editor may also be changing the primary root in this batch. Check
	// overlap with that root only once the final values are known.
	if err := validateExtras(host, dirs, "", ""); err != nil {
		return err
	}
	extra := maps.Clone(c.ExtraRoots)
	if len(dirs) == 0 {
		delete(extra, host)
	} else {
		if extra == nil {
			extra = map[string][]string{}
		}
		extra[host] = dirs
	}
	c.ExtraRoots = extra
	return nil
}

func containsRoot(parent, child string) bool {
	if parent == "" || child == "" {
		return false
	}
	rel, err := filepath.Rel(parent, child)
	return err == nil && filepath.IsLocal(rel)
}

// Validation is lexical on the hook/load path. The scanner separately verifies
// real paths when reading files, even if a symlink changed after authorization.
func validateExtras(host string, dirs []string, primary, home string) error {
	if !SupportsExtraRoots(host) || len(dirs) > MaxExtraRoots {
		return fmt.Errorf("collector.extra_roots.%s supports up to %d directories for Claude Code or Antigravity", host, MaxExtraRoots)
	}
	user, _ := os.UserHomeDir()
	// Compare normalized paths once per load. A trailing separator keeps
	// siblings such as "work" and "work-backup" distinct when sorting.
	paths := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		if !validRoot(dir) || strings.HasPrefix(filepath.ToSlash(dir), "//") ||
			containsRoot(dir, user) || containsRoot(home, dir) || containsRoot(dir, home) {
			return fmt.Errorf("collector.extra_roots.%s requires a local session directory outside pro-memory data", host)
		}
		if containsRoot(primary, dir) || containsRoot(dir, primary) {
			return fmt.Errorf("collector.extra_roots.%s overlaps the primary directory", host)
		}
		paths = append(paths, SourceRootIdentity(dir)+string(filepath.Separator))
	}
	slices.Sort(paths)
	for i := 1; i < len(paths); i++ {
		if strings.HasPrefix(paths[i], paths[i-1]) {
			return fmt.Errorf("collector.extra_roots.%s contains duplicate or overlapping directories", host)
		}
	}
	return nil
}
