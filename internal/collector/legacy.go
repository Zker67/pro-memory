package collector

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/redact"
)

// LegacyBundle represents a single project's legacy .ai_memory/ directory discovered on disk.
type LegacyBundle struct {
	Project      project.Identity `json:"project"`
	LegacyDir    string           `json:"legacy_dir"`
	Files        []LegacyFile     `json:"files"`
	CombinedText string           `json:"-"`
}

type LegacyFile struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Content string `json:"-"`
	Lines   int    `json:"lines"`
}

var skipWalkDirs = map[string]bool{
	".git": true, "node_modules": true, "vendor": true, "dist": true, "build": true,
	".venv": true, "venv": true, "__pycache__": true, "target": true, ".next": true,
}

// DiscoverLegacyAIMemory scans rootDir for legacy .ai_memory directories.
// If recursive is false, it checks only rootDir/.ai_memory.
func DiscoverLegacyAIMemory(rootDir string, recursive bool, maxDepth int) ([]LegacyBundle, error) {
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, err
	}
	if !recursive {
		candidate := filepath.Join(absRoot, ".ai_memory")
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			if b, ok := readLegacyBundle(absRoot, candidate); ok {
				return []LegacyBundle{b}, nil
			}
		}
		return nil, nil
	}
	if maxDepth <= 0 {
		maxDepth = 3
	}

	rootDepth := pathDepth(absRoot)
	var bundles []LegacyBundle
	err = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		name := d.Name()
		if name == ".ai_memory" {
			projDir := filepath.Dir(path)
			if b, ok := readLegacyBundle(projDir, path); ok {
				bundles = append(bundles, b)
			}
			return filepath.SkipDir
		}
		if path != absRoot {
			if skipWalkDirs[name] || strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			if pathDepth(path)-rootDepth > maxDepth {
				return filepath.SkipDir
			}
		}
		return nil
	})
	sort.Slice(bundles, func(i, j int) bool {
		return bundles[i].Project.Root < bundles[j].Project.Root
	})
	return bundles, err
}

func readLegacyBundle(projectDir, legacyDir string) (LegacyBundle, bool) {
	entries, err := os.ReadDir(legacyDir)
	if err != nil {
		return LegacyBundle{}, false
	}
	var files []LegacyFile
	var parts []string

	// Prioritize 1_project_context.md -> 0_archive_context.md -> 2_active_task.md -> 3_work_log.md -> others.
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
			continue
		}
		if strings.EqualFold(e.Name(), "README.md") {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Slice(names, func(i, j int) bool {
		return legacyPriority(names[i]) < legacyPriority(names[j])
	})

	for _, name := range names {
		p := filepath.Join(legacyDir, name)
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		clean := strings.TrimSpace(redact.Sanitize(string(raw)))
		if isPlaceholderOnly(clean) {
			continue
		}
		lineCount := len(strings.Split(clean, "\n"))
		files = append(files, LegacyFile{
			Name:    name,
			Path:    p,
			Content: clean,
			Lines:   lineCount,
		})
		parts = append(parts, "### Source file: "+name+"\n"+clean)
	}
	if len(files) == 0 {
		return LegacyBundle{}, false
	}
	return LegacyBundle{
		Project:      project.Resolve(projectDir),
		LegacyDir:    legacyDir,
		Files:        files,
		CombinedText: strings.Join(parts, "\n\n"),
	}, true
}

func legacyPriority(name string) int {
	lower := strings.ToLower(name)
	switch {
	case strings.HasPrefix(lower, "1_"):
		return 1
	case strings.HasPrefix(lower, "0_"):
		return 2
	case strings.HasPrefix(lower, "2_"):
		return 3
	case strings.HasPrefix(lower, "3_"):
		return 4
	default:
		return 10
	}
}

// ExtractDeterministicLegacyFacts parses high-signal bullet points from legacy .ai_memory files
// when LLM consolidation is disabled or unavailable.
func ExtractDeterministicLegacyFacts(bundle LegacyBundle, maxFacts int) []string {
	if maxFacts <= 0 {
		maxFacts = 20
	}
	seen := make(map[string]bool)
	var out []string
	for _, f := range bundle.Files {
		for _, line := range strings.Split(f.Content, "\n") {
			t := strings.TrimSpace(line)
			if !strings.HasPrefix(t, "- ") && !strings.HasPrefix(t, "* ") {
				continue
			}
			item := strings.TrimSpace(t[2:])
			if len([]rune(item)) < 8 || isPlaceholderBullet(item) {
				continue
			}
			key := strings.ToLower(item)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, item)
			if len(out) >= maxFacts {
				return out
			}
		}
	}
	return out
}

func isPlaceholderOnly(content string) bool {
	if content == "" {
		return true
	}
	meaningful := 0
	for _, line := range strings.Split(content, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "<!--") || strings.HasPrefix(t, ">") || t == "---" {
			continue
		}
		if strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") {
			if isPlaceholderBullet(strings.TrimSpace(t[2:])) {
				continue
			}
		}
		meaningful++
	}
	return meaningful == 0
}

func isPlaceholderBullet(item string) bool {
	lower := strings.ToLower(strings.TrimSpace(item))
	return lower == "" || lower == "-" || lower == "tbd" || lower == "todo" || lower == "none" ||
		strings.Contains(lower, "待补充") || strings.Contains(lower, "占位") || strings.HasPrefix(lower, "[") && strings.HasSuffix(lower, "]")
}

func pathDepth(p string) int {
	clean := filepath.Clean(p)
	return strings.Count(clean, string(filepath.Separator))
}
