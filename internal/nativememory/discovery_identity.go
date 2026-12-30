package nativememory

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/zeebo/blake3"
)

// Only exact client metadata may bind a profile bucket to a project. Never
// open a transcript or a memory body to infer ownership from its contents.
func projectMetadata(path string, maxBytes int64) ([]byte, error) {
	if !safeBase(path) {
		return nil, errGrant
	}
	return readBindingFile(path, maxBytes)
}

// Callers restrict paths to known identity files. Never use this for a
// caller-supplied document or for history and memory bodies.
func readBindingFile(path string, maxBytes int64) ([]byte, error) {
	before, err := localStat(path)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() || before.Size() > maxBytes {
		return nil, errGrant
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errGrant
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(before, opened) || !singleLink(f) {
		return nil, errGrant
	}
	b, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil || int64(len(b)) != before.Size() || !utf8.Valid(b) {
		clear(b)
		return nil, errGrant
	}
	after, err := localStat(path)
	if err != nil || !os.SameFile(before, after) || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		clear(b)
		return nil, errGrant
	}
	return b, nil
}

// Gemini writes either a registry or a per-bucket marker. A stale marker,
// duplicate registration, or a conflict between them requires manual review.
func (d *discovery) geminiProjects(base string) {
	tmp := filepath.Join(base, "tmp")
	project := d.project
	if project != "" {
		data, err := projectMetadata(filepath.Join(base, "projects.json"), 1<<20)
		var reg struct{ Projects map[string]string }
		if errors.Is(err, os.ErrNotExist) {
			d.children(tmp, func(dir string) {
				if matchesRoot(dir, project, false) {
					d.candidate(filepath.Join(dir, "memory"), "项目记忆", true, false)
				}
			})
		} else if err == nil && json.Unmarshal(data, &reg) == nil {
			var slug string
			for path, id := range reg.Projects {
				if safeBase(path) && sameNativePath(path, project) {
					if slug != "" {
						slug = ""
						break
					}
					slug = id
				}
			}
			if slug != "" && filepath.Base(slug) == slug && filepath.IsLocal(slug) && safeName(slug) && !strings.HasPrefix(slug, ".") {
				for path, id := range reg.Projects {
					if sameNativePath(slug, id) && (!safeBase(path) || !sameNativePath(path, project)) {
						slug = ""
						break
					}
				}
				if slug != "" {
					dir := filepath.Join(tmp, slug)
					if matchesRoot(dir, project, true) {
						d.candidate(filepath.Join(dir, "memory"), "项目记忆", true, false)
					}
				}
			}
		}
	}
	d.subfolders(tmp, "memory", "项目记忆", true)
}

func matchesRoot(dir, project string, registered bool) bool {
	b, err := projectMetadata(filepath.Join(dir, ".project_root"), 4096)
	if err != nil {
		return registered && errors.Is(err, os.ErrNotExist)
	}
	path := strings.TrimSpace(string(b))
	return safeBase(path) && sameNativePath(path, project)
}

var kiloUnsafe = regexp.MustCompile(`[^\p{L}\p{N}_.-]+`)
var grokUnsafe = regexp.MustCompile(`[^a-z0-9]+`)

// Kilo memory storage/paths.ts uses a case-preserving display name and the
// first 12 hex digits of SHA-1 over the canonical root (not a security hash).
func kiloBucket(root string) string {
	label := strings.Trim(kiloUnsafe.ReplaceAllString(filepath.Base(root), "_"), "_")
	if label == "" {
		label = "project"
	}
	units := utf16.Encode([]rune(label))
	if len(units) > 96 {
		label = string(utf16.Decode(units[:96]))
	}
	hash := sha1.Sum([]byte(root))
	return label + "-" + hex.EncodeToString(hash[:6])
}

func grokBucket(root string) string {
	slug := grokUnsafe.ReplaceAllString(strings.ToLower(filepath.Base(root)), "-")
	slug = strings.Trim(slug[:min(40, len(slug))], "-")
	if slug == "" {
		slug = "workspace"
	}
	hash := blake3.Sum256([]byte(root))
	return slug + "-" + hex.EncodeToString(hash[:4])
}

func (d *discovery) kiloProjects(base string) {
	add := func(dir string, manual bool) {
		for _, file := range []string{"project.md", "environment.md", "corrections.md"} {
			d.candidate(filepath.Join(dir, file), "项目记忆 "+file, true, manual)
		}
	}
	if d.project != "" {
		add(filepath.Join(base, kiloBucket(d.project)), false)
	}
	if !d.in.AutoOnly {
		d.children(base, func(dir string) { add(dir, true) })
	}
}

// Claude's slug discards punctuation. Only an independent, unambiguous
// history or client registry binding for this exact account can authorize it.
func (d *discovery) claudeBindings(base string) {
	if d.project == "" || d.bindingErr != nil {
		return
	}
	expected := filepath.Join(base, "projects", claudeProjectSlug(d.project))
	memory := filepath.Join(expected, "memory")
	if info, err := d.probe.stat(memory); err != nil || !info.IsDir() {
		return
	}
	if load := d.in.LoadProjectBindings; load != nil {
		d.in.ProjectBindings, d.bindingErr = load()
		d.in.LoadProjectBindings = nil
		if d.bindingErr != nil {
			return
		}
	}
	bound := false
	for path, project := range d.in.ProjectBindings {
		if !sameNativePath(path, expected) {
			continue
		}
		if !safeBase(path) || !safeBase(project) || !sameNativePath(project, d.project) {
			return
		}
		bound = true
	}
	if d.claudeRegistryAllows(base, bound) {
		d.candidate(memory, "项目自动记忆", true, false)
	}
}
