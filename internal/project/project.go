package project

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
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
	clean := normalizeInputPath(dir)
	if clean == "" {
		return Identity{Key: "global", Name: "global", Root: ""}
	}
	if abs, err := filepath.Abs(clean); err == nil {
		clean = abs
	}
	clean = canonicalizeWindowsDrive(clean)
	if info, err := os.Stat(clean); err == nil && !info.IsDir() {
		clean = filepath.Dir(clean)
	}
	root := findGitRoot(clean)
	if root == "" {
		root = clean
	}
	root = canonicalizeWindowsDrive(filepath.Clean(root))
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

func normalizeInputPath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// Strip file:// URI prefix (e.g. file:///C:/foo/bar or file:///Users/foo).
	if strings.HasPrefix(strings.ToLower(s), "file://") {
		if u, err := url.Parse(s); err == nil && u.Path != "" {
			s = u.Path
		} else {
			s = strings.TrimPrefix(s, "file://")
			s = strings.TrimPrefix(s, "FILE://")
		}
		if unesc, err := url.PathUnescape(s); err == nil {
			s = unesc
		}
	}
	// Normalize MSYS/URI-style Windows drive paths like "/C:/Vibe_Coding/Zker67" -> "C:/Vibe_Coding/Zker67".
	if len(s) >= 3 && (s[0] == '/' || s[0] == '\\') && isASCIIAlpha(s[1]) && s[2] == ':' {
		if len(s) == 3 || s[3] == '/' || s[3] == '\\' {
			s = s[1:]
		}
	}
	if len(s) >= 2 && isASCIIAlpha(s[0]) && s[1] == ':' {
		s = canonicalizeWindowsDrive(s)
		if runtime.GOOS == "windows" {
			s = filepath.FromSlash(s)
		}
	}
	return s
}

func canonicalizeWindowsDrive(p string) string {
	if len(p) >= 2 && isASCIIAlpha(p[0]) && p[1] == ':' {
		return strings.ToUpper(p[:1]) + p[1:]
	}
	return p
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func normalizeForHash(p string) string {
	norm := normalizeInputPath(p)
	if norm == "" {
		return ""
	}
	slash := filepath.ToSlash(filepath.Clean(norm))
	if runtime.GOOS == "windows" || (len(slash) >= 2 && isASCIIAlpha(slash[0]) && slash[1] == ':') {
		slash = strings.ToLower(slash)
	}
	return strings.TrimRight(slash, "/")
}
