package project

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

// Identity uniquely represents a project boundary (Git root when present, otherwise normalized CWD).
type Identity struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Root string `json:"root"`
}

// Resolve normalizes dir, walks up to the enclosing Git root when available,
// and computes a stable, collision-resistant project key (<slug>-<hash8>).
func Resolve(dir string) Identity {
	clean := strings.TrimSpace(dir)
	if clean == "" {
		return Identity{Key: "global", Name: "global", Root: ""}
	}
	if abs, err := filepath.Abs(clean); err == nil {
		clean = abs
	}
	if info, err := os.Stat(clean); err == nil && !info.IsDir() {
		clean = filepath.Dir(clean)
	}
	root := findGitRoot(clean)
	if root == "" {
		root = clean
	}
	root = filepath.Clean(root)
	name := filepath.Base(root)
	if name == "" || name == "." || name == string(filepath.Separator) {
		name = "workspace"
	}

	canonical := normalizeForHash(root)
	sum := sha256.Sum256([]byte(canonical))
	shortHash := hex.EncodeToString(sum[:])[:8]

	slug := strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if slug == "" {
		slug = "project"
	}
	if len(slug) > 32 {
		slug = strings.TrimRight(slug[:32], "-")
	}
	return Identity{
		Key:  slug + "-" + shortHash,
		Name: name,
		Root: root,
	}
}

func findGitRoot(start string) string {
	cur := start
	for {
		gitPath := filepath.Join(cur, ".git")
		if _, err := os.Stat(gitPath); err == nil {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
}

func normalizeForHash(p string) string {
	slash := filepath.ToSlash(filepath.Clean(p))
	if runtime.GOOS == "windows" || (len(slash) >= 2 && slash[1] == ':') {
		slash = strings.ToLower(slash)
	}
	return strings.TrimRight(slash, "/")
}
