package nativememory

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Claude's user state also contains private account and server settings.
// Decode only the project keys and an explicit refusal of workspace trust.
// The raw buffer is never returned, logged, or cached.
func (d *discovery) claudeRegistryAllows(base string, indexed bool) bool {
	var registry string
	if d.useEnv && safeBase(os.Getenv("CLAUDE_CONFIG_DIR")) && sameNativePath(base, os.Getenv("CLAUDE_CONFIG_DIR")) {
		registry = filepath.Join(base, ".claude.json")
	} else if sameNativePath(base, filepath.Join(d.in.Home, ".claude")) {
		registry = filepath.Join(d.in.Home, ".claude.json")
	} else {
		// A history hint is not permission to inspect another account's state.
		return indexed
	}
	raw, err := projectMetadata(registry, 2<<20)
	if errors.Is(err, os.ErrNotExist) {
		return indexed
	}
	if err != nil {
		return false
	}
	defer clear(raw)
	var metadata struct {
		Projects map[string]*struct {
			Trusted *bool `json:"hasTrustDialogAccepted"`
		} `json:"projects"`
	}
	if json.Unmarshal(raw, &metadata) != nil {
		return false
	}
	slug := claudeProjectSlug(d.project)
	for path, entry := range metadata.Projects {
		if !sameNativePath(claudeProjectSlug(filepath.Clean(path)), slug) {
			continue
		}
		if entry == nil || entry.Trusted != nil && !*entry.Trusted || !safeBase(path) || !sameNativePath(path, d.project) {
			return false
		}
		indexed = true
	}
	return indexed
}

// Grok Build uses the exact org/repo of origin, falling back to the absolute
// working path only without an origin. Unknown forms must not resurrect an
// old path bucket after a repository is transferred or its remote changes.
func (d *discovery) grokIdentity(base string) string {
	if d.project == "" {
		return ""
	}
	if _, err := d.probe.stat(filepath.Join(base, "memory")); err != nil {
		if _, err = d.probe.stat(filepath.Join(base, "memory-v2", "workspaces")); err != nil {
			return ""
		}
	}
	git := filepath.Join(d.project, ".git")
	info, err := localStat(git)
	if errors.Is(err, os.ErrNotExist) {
		return grokBucket(d.project)
	}
	if err != nil || !info.IsDir() {
		return ""
	}
	// Do not follow a worktree pointer, include, submodule, or Git executable.
	raw, err := readBindingFile(filepath.Join(git, "config"), 128<<10)
	if errors.Is(err, os.ErrNotExist) && d.grokMarkerOnly(base, git) {
		return grokBucket(d.project)
	}
	if err != nil {
		return ""
	}
	defer clear(raw)
	origin, ok := simpleOrigin(raw)
	if !ok {
		return ""
	}
	if origin == "" {
		return grokBucket(d.project)
	}
	return grokBucket(origin)
}

var githubOrigin = regexp.MustCompile(`^(https://github\.com/|git@github\.com:|ssh://git@github\.com/)([A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9_.-]{1,104})$`)

// Parse only the unambiguous subset emitted by ordinary GitHub clones.
// Grok drops the host from its identity, so foreign hosts are not aliases.
func simpleOrigin(raw []byte) (string, bool) {
	inOrigin, seenOrigin, seenCore := false, false, false
	var repo string
	for _, line := range bytes.Split(raw, []byte{'\n'}) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] == '#' || line[0] == ';' {
			continue
		}
		if bytes.HasSuffix(line, []byte{'\\'}) || bytes.IndexByte(line, 0) >= 0 {
			return "", false
		}
		if line[0] == '[' {
			if line[len(line)-1] != ']' {
				return "", false
			}
			section := bytes.TrimSpace(line[1 : len(line)-1])
			keyword, _, _ := bytes.Cut(section, []byte{' '})
			if bytes.ContainsAny(keyword, "\t.") || bytes.EqualFold(keyword, []byte("url")) || bytes.HasPrefix(bytes.ToLower(keyword), []byte("include")) {
				return "", false
			}
			seenCore = seenCore || bytes.EqualFold(section, []byte("core"))
			inOrigin = bytes.Equal(section, []byte(`remote "origin"`))
			if inOrigin {
				if seenOrigin {
					return "", false
				}
				seenOrigin = true
			} else if bytes.EqualFold(keyword, []byte("remote")) {
				return "", false
			}
			continue
		}
		if !inOrigin {
			continue
		}
		key, value, ok := bytes.Cut(line, []byte{'='})
		if !ok {
			return "", false
		}
		if !bytes.EqualFold(bytes.TrimSpace(key), []byte("url")) {
			continue
		}
		match := githubOrigin.FindSubmatch(bytes.TrimSpace(value))
		if match == nil || repo != "" {
			return "", false
		}
		repo = strings.TrimSuffix(string(match[2]), ".git")
		_, name, _ := strings.Cut(repo, "/")
		if name == "" || name == "." || name == ".." || len(name) > 100 || strings.HasSuffix(name, ".git") {
			return "", false
		}
	}
	return repo, repo != "" || !seenOrigin && seenCore
}

// A workspace can use an ordinary .git directory as a boundary marker
// without being a Git repository. Never treat a damaged checkout, linked
// worktree, or unrecognized remote as such a marker. In addition to Grok's
// absolute-path digest, require the same account's reversible cwd metadata.
func (d *discovery) grokMarkerOnly(base, git string) bool {
	if !safeBase(base) || !safeBase(d.project) || sameNativePath(d.project, d.in.Home) {
		return false
	}
	for _, name := range []string{"HEAD", "commondir", "config.worktree", "gitdir", "objects", "refs"} {
		if _, err := os.Lstat(filepath.Join(git, name)); !errors.Is(err, os.ErrNotExist) {
			return false
		}
	}
	encoded := strings.ReplaceAll(url.QueryEscape(d.project), "+", "%20")
	if len(encoded) > 255 || !filepath.IsLocal(encoded) || filepath.Base(encoded) != encoded {
		return false
	}
	// The exact marker path is the sole exception here. Never list sessions,
	// inspect a transcript, or accept a lossy prefix of the encoded cwd.
	bucket := filepath.Join(base, "sessions", encoded)
	st, err := localStat(bucket)
	if err != nil || !st.IsDir() {
		return false
	}
	marker, err := readBindingFile(filepath.Join(bucket, ".cwd"), 4096)
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if err != nil {
		return false
	}
	defer clear(marker)
	value := strings.TrimSpace(string(marker))
	return safeBase(value) && sameNativePath(value, d.project)
}
