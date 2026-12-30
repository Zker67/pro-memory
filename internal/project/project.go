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

var (
	nonSlug          = regexp.MustCompile(`[^a-z0-9]+`)
	hexUUID32Re      = regexp.MustCompile(`^[0-9a-f]{32}$`)
	hyphenatedUUIDRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	longTimestampRe  = regexp.MustCompile(`^\d{10,}$`)
)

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
	root := findGitRoot(clean, nil)
	if root == "" {
		root = clean
	}
	return FromRoot(root)
}

// FromRoot keys an already identified workspace without probing the filesystem.
// Use it for archived, possibly offline locations from local history.
func FromRoot(root string) Identity {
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

func findGitRoot(start string, gitDirs map[string]bool) string {
	cur := start
	for {
		isRoot, known := gitDirs[cur]
		if !known {
			_, err := os.Stat(filepath.Join(cur, ".git"))
			isRoot = err == nil
			if gitDirs != nil {
				gitDirs[cur] = isRoot
			}
		}
		if isRoot {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
}

// WorkingDir normalizes a reported workspace without walking up to a Git root.
func WorkingDir(raw string) string {
	s := normalizeInputPath(raw)
	if runtime.GOOS == "windows" {
		s = filepath.FromSlash(s)
		if rest, ok := strings.CutPrefix(s, `\\?\`); ok {
			if strings.HasPrefix(strings.ToUpper(rest), `UNC\`) {
				s = `\\` + rest[4:]
			} else {
				s = rest
			}
		}
	}
	if !filepath.IsAbs(s) {
		return ""
	}
	return filepath.Clean(s)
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

// RootID compares project directories without relying on the short display
// hash or probing a historical path on disk.
func RootID(dir string) string { return normalizeForHash(dir) }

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

// IsEphemeralPath reports whether dir points to an auto-generated scratch/chat session directory
// (e.g. app.codeg/chat-sessions/<date>/<uuid>, bare UUID/timestamp folder, or raw OS temp root)
// that does not belong to a Git repository and should not be tracked as a durable project.
func IsEphemeralPath(dir string) bool {
	return IsEphemeralPathCached(dir, nil)
}

// IsEphemeralPathCached shares .git probes for common ancestors within one scan.
// Pass a fresh map for each scan so a newly created repository is never missed.
func IsEphemeralPathCached(dir string, gitDirs map[string]bool) bool {
	clean := normalizeInputPath(dir)
	if clean == "" {
		return false
	}
	if abs, err := filepath.Abs(clean); err == nil {
		clean = abs
	}
	clean = canonicalizeWindowsDrive(filepath.Clean(clean))
	// Ordinary project paths need no filesystem access.
	return looksEphemeral(dir, clean) && findGitRoot(clean, gitDirs) == ""
}

func looksEphemeral(dir, clean string) bool {
	slash := strings.TrimRight(strings.ToLower(filepath.ToSlash(clean)), "/")
	if slash == "" {
		return false
	}
	// Bare OS temp roots themselves (not named project subdirs created inside temp during tests).
	rawSlash := strings.TrimRight(strings.ToLower(filepath.ToSlash(strings.TrimSpace(dir))), "/")
	if rawSlash == "/tmp" || rawSlash == "/var/tmp" ||
		slash == "/tmp" || slash == "/var/tmp" ||
		strings.HasSuffix(slash, "/appdata/local/temp") || strings.HasSuffix(slash, "/windows/temp") {
		return true
	}
	if tmpDir := strings.TrimRight(strings.ToLower(filepath.ToSlash(filepath.Clean(os.TempDir()))), "/"); tmpDir != "" && slash == tmpDir {
		return true
	}
	// Known host ephemeral chat-session containers (e.g. app.codeg/chat-sessions/2026-11-26/<uuid>).
	for _, seg := range strings.Split(slash, "/") {
		if seg == "chat-sessions" || seg == "ephemeral-sessions" || seg == "scratch-sessions" {
			return true
		}
	}
	base := strings.ToLower(strings.TrimSpace(filepath.Base(clean)))
	if hexUUID32Re.MatchString(base) || hyphenatedUUIDRe.MatchString(base) || longTimestampRe.MatchString(base) {
		return true
	}
	return false
}
