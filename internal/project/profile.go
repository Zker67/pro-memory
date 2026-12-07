package project

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/Zker67/pro-memory/internal/redact"
)

const (
	RoleProject   = "project"
	RoleHub       = "hub"
	RoleReference = "reference"

	StatusActive   = "active"
	StatusArchived = "archived"
)

// ProfileHints holds generic, local-only cold-start metadata sniffed from standard project files.
type ProfileHints struct {
	Summary        string   `json:"summary,omitempty"`
	Aliases        []string `json:"aliases,omitempty"`
	ContextSnippet string   `json:"context_snippet,omitempty"`
	Sources        []string `json:"sources,omitempty"`
}

// ScanOptions configures safe subproject discovery under a workspace/hub or reference directory.
type ScanOptions struct {
	Role     string // project (default) | reference
	MaxDepth int    // default 1
}

// ScannedProject represents one discovered repository during a scan.
type ScannedProject struct {
	Identity Identity     `json:"identity"`
	Role     string       `json:"role"`
	Hints    ProfileHints `json:"hints"`
}

var (
	defaultSkipDirs = map[string]bool{
		".git": true, "node_modules": true, "vendor": true, "third_party": true,
		"references": true, "_reference": true, "reference": true,
		"archive": true, "archives": true, "tmp": true, "temp": true,
		"dist": true, "build": true, "target": true, ".venv": true, "venv": true,
		"__pycache__": true, ".next": true, "bin": true, "out": true,
	}
	referenceSkipDirs = map[string]bool{
		".git": true, "node_modules": true, "vendor": true,
		"dist": true, "build": true, "target": true, ".venv": true, "venv": true,
		"__pycache__": true, ".next": true,
	}
	tomlKeyValRe       = regexp.MustCompile(`(?i)^\s*(name|description)\s*=\s*"([^"]+)"`)
	gitOriginRe        = regexp.MustCompile(`(?m)^\s*url\s*=\s*(.+)$`)
	mdLinkRe           = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
	htmlTagRe          = regexp.MustCompile(`<[^>]+>`)
	numericPrefixDirRe = regexp.MustCompile(`^(\d{1,5})[-_](.+)$`)
)

func NormalizeRole(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case RoleHub:
		return RoleHub
	case RoleReference:
		return RoleReference
	default:
		return RoleProject
	}
}

func IsValidRole(role string) bool {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case RoleProject, RoleHub, RoleReference:
		return true
	default:
		return false
	}
}

func NormalizeStatus(status string) string {
	if strings.EqualFold(strings.TrimSpace(status), StatusArchived) {
		return StatusArchived
	}
	return StatusActive
}

func IsValidStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case StatusActive, StatusArchived:
		return true
	default:
		return false
	}
}

// extractNumericPrefixAliases derives short names and 4-5 digit port/service prefixes from
// conventional "<digits>-<name>" repository folders (e.g., "20045-information-dashboard" ->
// ["information-dashboard", "20045"], "12-aigc-studio" -> ["aigc-studio"]).
func extractNumericPrefixAliases(dirName string) []string {
	m := numericPrefixDirRe.FindStringSubmatch(strings.TrimSpace(dirName))
	if len(m) != 3 {
		return nil
	}
	prefix := m[1]
	suffix := strings.TrimSpace(m[2])
	var out []string
	if len([]rune(suffix)) >= 4 {
		out = append(out, suffix)
	}
	// Keep 4-5 digit non-zero prefixes (e.g. port/service numbers like 20045), skipping placeholder zeros like 00000.
	if len(prefix) >= 4 && len(prefix) <= 5 && strings.Trim(prefix, "0") != "" {
		out = append(out, prefix)
	}
	return out
}

// IsSubPath reports whether childRoot is strictly inside parentRoot (not equal to parentRoot).
func IsSubPath(parentRoot, childRoot string) bool {
	p := normalizeForHash(parentRoot)
	c := normalizeForHash(childRoot)
	if p == "" || c == "" || p == c {
		return false
	}
	return strings.HasPrefix(c, p+"/")
}

// NormalizeAliases deduplicates and cleans comma-separated aliases.
func NormalizeAliases(parts ...string) string {
	seen := make(map[string]bool)
	var out []string
	for _, raw := range parts {
		for _, piece := range strings.Split(raw, ",") {
			t := strings.TrimSpace(piece)
			if t == "" {
				continue
			}
			key := strings.ToLower(t)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, t)
		}
	}
	return strings.Join(out, ",")
}

// Inspect reads only standard, tool-agnostic repository metadata (no personal index filenames, no deep code scan)
// to derive an initial cold-start summary, generic aliases, and a compact context snippet (<=2000 runes).
func Inspect(root string) ProfileHints {
	root = strings.TrimSpace(root)
	if root == "" {
		return ProfileHints{}
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return ProfileHints{}
	}

	var hints ProfileHints
	origBaseName := filepath.Base(filepath.Clean(root))
	baseName := strings.ToLower(origBaseName)
	aliasSet := make(map[string]bool)
	addAlias := func(a string) {
		a = strings.TrimSpace(a)
		if a == "" || len([]rune(a)) < 2 {
			return
		}
		lower := strings.ToLower(a)
		if lower == baseName || aliasSet[lower] {
			return
		}
		aliasSet[lower] = true
		hints.Aliases = append(hints.Aliases, a)
	}
	for _, derived := range extractNumericPrefixAliases(origBaseName) {
		addAlias(derived)
	}

	var snippetParts []string
	appendSnippet := func(label, body string) {
		body = strings.TrimSpace(redact.Sanitize(body))
		if body == "" {
			return
		}
		snippetParts = append(snippetParts, "["+label+"]\n"+body)
	}

	// 1) Standard repository docs: README.md (case-deduped on Windows), AGENTS.md, CLAUDE.md
	docGroups := [][]string{
		{"README.md", "readme.md"},
		{"AGENTS.md"},
		{"CLAUDE.md"},
	}
	for _, group := range docGroups {
		for _, docName := range group {
			docPath := filepath.Join(root, docName)
			raw, err := readFilePrefix(docPath, 8192)
			if err != nil || strings.TrimSpace(raw) == "" {
				continue
			}
			cleanDoc := redact.Sanitize(raw)
			summary, excerpt := extractMarkdownIntro(cleanDoc)
			if summary != "" && hints.Summary == "" {
				hints.Summary = summary
			}
			if excerpt != "" {
				hints.Sources = append(hints.Sources, docName)
				appendSnippet(docName, excerpt)
			}
			break // Found one file in this group; avoid reading README.md & readme.md twice on case-insensitive FS.
		}
		if len(snippetParts) >= 2 {
			break
		}
	}

	// 2) Standard language / deployment manifests
	if name, desc, ok := inspectPackageJSON(filepath.Join(root, "package.json")); ok {
		hints.Sources = append(hints.Sources, "package.json")
		addAlias(name)
		if desc != "" && hints.Summary == "" {
			hints.Summary = clampRunes(desc, 220)
		}
		if desc != "" {
			appendSnippet("package.json", "name="+name+" description="+desc)
		} else if name != "" {
			appendSnippet("package.json", "name="+name)
		}
	}
	if name, desc, ok := inspectTOMLManifest(filepath.Join(root, "pyproject.toml"), "project"); ok {
		hints.Sources = append(hints.Sources, "pyproject.toml")
		addAlias(name)
		if desc != "" && hints.Summary == "" {
			hints.Summary = clampRunes(desc, 220)
		}
		if desc != "" {
			appendSnippet("pyproject.toml", "name="+name+" description="+desc)
		}
	}
	if name, desc, ok := inspectTOMLManifest(filepath.Join(root, "Cargo.toml"), "package"); ok {
		hints.Sources = append(hints.Sources, "Cargo.toml")
		addAlias(name)
		if desc != "" && hints.Summary == "" {
			hints.Summary = clampRunes(desc, 220)
		}
		if desc != "" {
			appendSnippet("Cargo.toml", "name="+name+" description="+desc)
		}
	}
	if modName, ok := inspectGoMod(filepath.Join(root, "go.mod")); ok {
		hints.Sources = append(hints.Sources, "go.mod")
		parts := strings.Split(modName, "/")
		if last := parts[len(parts)-1]; last != "" {
			addAlias(last)
		}
		appendSnippet("go.mod", "module "+modName)
	}
	if services, composeFile, ok := inspectComposeServices(root); ok {
		hints.Sources = append(hints.Sources, composeFile)
		svcSummary := "Docker Compose services: " + strings.Join(services, ", ")
		if hints.Summary == "" {
			hints.Summary = clampRunes(svcSummary, 220)
		}
		appendSnippet(composeFile, svcSummary)
	}

	// 3) Git remote repository name & recent commit subjects (pure file read, no subprocess)
	if repoName := inspectGitOriginRepoName(root); repoName != "" {
		hints.Sources = append(hints.Sources, "git_remote")
		addAlias(repoName)
	}
	if commits := inspectRecentGitSubjects(root, 3); len(commits) > 0 {
		hints.Sources = append(hints.Sources, "git_log")
		appendSnippet("recent_commits", strings.Join(commits, "\n"))
	}

	// 4) Shallow top-level directory skeleton (max 15 entries, non-recursive)
	if entries := inspectTopLevelEntries(root, 15); len(entries) > 0 {
		hints.Sources = append(hints.Sources, "top_entries")
		appendSnippet("top_level_entries", strings.Join(entries, ", "))
		// Only synthesize a factual skeleton summary when no doc/manifest description existed,
		// and only if the folder actually contains meaningful files (empty folders stay blank).
		if hints.Summary == "" && len(entries) > 0 {
			hints.Summary = clampRunes("Files: "+strings.Join(entries, ", "), 180)
		}
	}

	hints.Summary = strings.TrimSpace(redact.Sanitize(hints.Summary))
	if len(snippetParts) > 0 {
		hints.ContextSnippet = clampRunes(strings.Join(snippetParts, "\n\n"), 2000)
	}
	return hints
}

// ScanSubprojects discovers nested Git repositories under rootDir safely.
// For RoleProject (default), common third-party/reference/archive directories are skipped automatically.
// For RoleReference, external reference repositories can be explicitly registered as read-only references.
func ScanSubprojects(rootDir string, opts ScanOptions) ([]ScannedProject, error) {
	absRoot, err := filepath.Abs(strings.TrimSpace(rootDir))
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(absRoot)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, os.ErrInvalid
	}

	role := NormalizeRole(opts.Role)
	if role == RoleHub {
		role = RoleProject
	}
	maxDepth := opts.MaxDepth
	if maxDepth <= 0 {
		maxDepth = 1
	}
	if maxDepth > 5 {
		maxDepth = 5
	}

	skipSet := defaultSkipDirs
	if role == RoleReference {
		skipSet = referenceSkipDirs
	}

	rootDepth := pathDepth(absRoot)
	var out []ScannedProject
	err = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || !d.IsDir() {
			return nil
		}
		if path == absRoot {
			return nil
		}
		name := d.Name()
		lower := strings.ToLower(name)
		if strings.HasPrefix(name, ".") || skipSet[lower] {
			return filepath.SkipDir
		}
		depth := pathDepth(path) - rootDepth
		if depth > maxDepth {
			return filepath.SkipDir
		}

		// Check whether this directory is itself a Git repo (supports .git dir or worktree .git file).
		if _, statErr := os.Stat(filepath.Join(path, ".git")); statErr == nil {
			id := Resolve(path)
			out = append(out, ScannedProject{
				Identity: id,
				Role:     role,
				Hints:    Inspect(id.Root),
			})
			return filepath.SkipDir
		}
		if depth == maxDepth {
			return filepath.SkipDir
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Identity.Name) < strings.ToLower(out[j].Identity.Name)
	})
	return out, err
}

func pathDepth(p string) int {
	clean := filepath.Clean(p)
	return strings.Count(clean, string(filepath.Separator))
}

func readFilePrefix(path string, maxBytes int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	buf := make([]byte, maxBytes)
	n, err := f.Read(buf)
	if n == 0 && err != nil {
		return "", err
	}
	return string(buf[:n]), nil
}

func extractMarkdownIntro(raw string) (summary string, excerpt string) {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	var cleanLines []string
	var title string
	var firstPara string
	inFence := false
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") {
			inFence = !inFence
			continue
		}
		if inFence || t == "" || t == "---" || t == "***" {
			continue
		}
		if strings.HasPrefix(t, "<!--") || strings.HasPrefix(t, "![") || strings.HasPrefix(t, "[![") {
			continue
		}
		stripped := strings.TrimSpace(htmlTagRe.ReplaceAllString(t, ""))
		stripped = mdLinkRe.ReplaceAllString(stripped, "$1")
		stripped = strings.ReplaceAll(stripped, "**", "")
		stripped = strings.ReplaceAll(stripped, "__", "")
		stripped = strings.TrimSpace(strings.TrimLeft(stripped, ">*•- "))
		if stripped == "" {
			continue
		}
		if strings.HasPrefix(t, "#") {
			heading := strings.TrimSpace(strings.TrimLeft(t, "# "))
			heading = strings.TrimSpace(htmlTagRe.ReplaceAllString(heading, ""))
			heading = strings.ReplaceAll(heading, "**", "")
			if heading != "" {
				if title == "" {
					title = heading
				}
				cleanLines = append(cleanLines, "# "+heading)
			}
			continue
		}
		// Skip pure navigation bars like "Quick Start · Docs · API"
		if strings.Count(stripped, "·") >= 3 || strings.Count(stripped, "|") >= 3 {
			continue
		}
		// Skip boilerplate agent/handoff notice lines (e.g. "> AI 助手：请先阅读 AGENTS.md...") when picking project summary.
		isAgentNotice := strings.HasPrefix(t, ">") && (strings.Contains(stripped, "AGENTS.md") || strings.Contains(stripped, "CLAUDE.md"))
		if firstPara == "" && !isAgentNotice && len([]rune(stripped)) >= 8 {
			firstPara = stripped
		}
		cleanLines = append(cleanLines, stripped)
		if len(cleanLines) >= 12 {
			break
		}
	}
	if title != "" && firstPara != "" && !strings.EqualFold(title, firstPara) {
		summary = clampRunes(title+" — "+firstPara, 220)
	} else if firstPara != "" {
		summary = clampRunes(firstPara, 220)
	} else if title != "" {
		summary = clampRunes(title, 220)
	}
	if len(cleanLines) > 0 {
		excerpt = clampRunes(strings.Join(cleanLines, "\n"), 700)
	}
	return summary, excerpt
}

func inspectPackageJSON(path string) (name, desc string, ok bool) {
	raw, err := readFilePrefix(path, 16384)
	if err != nil {
		return "", "", false
	}
	var pkg struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal([]byte(raw), &pkg); err != nil {
		return "", "", false
	}
	name = strings.TrimSpace(pkg.Name)
	desc = strings.TrimSpace(pkg.Description)
	if name == "" && desc == "" {
		return "", "", false
	}
	return name, desc, true
}

func inspectTOMLManifest(path, section string) (name, desc string, ok bool) {
	raw, err := readFilePrefix(path, 8192)
	if err != nil {
		return "", "", false
	}
	inSection := false
	target := "[" + strings.ToLower(section) + "]"
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "[") {
			inSection = strings.EqualFold(t, target)
			continue
		}
		if !inSection {
			continue
		}
		if m := tomlKeyValRe.FindStringSubmatch(t); len(m) == 3 {
			switch strings.ToLower(m[1]) {
			case "name":
				if name == "" {
					name = strings.TrimSpace(m[2])
				}
			case "description":
				if desc == "" {
					desc = strings.TrimSpace(m[2])
				}
			}
		}
	}
	if name == "" && desc == "" {
		return "", "", false
	}
	return name, desc, true
}

func inspectGoMod(path string) (string, bool) {
	raw, err := readFilePrefix(path, 2048)
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "module ") {
			mod := strings.TrimSpace(strings.TrimPrefix(t, "module "))
			mod = strings.Trim(mod, `"`)
			if mod != "" {
				return mod, true
			}
		}
	}
	return "", false
}

func inspectComposeServices(root string) ([]string, string, bool) {
	for _, fname := range []string{"docker-compose.yml", "docker-compose.yaml", "compose.yml", "compose.yaml"} {
		raw, err := readFilePrefix(filepath.Join(root, fname), 8192)
		if err != nil {
			continue
		}
		var services []string
		inServices := false
		serviceIndent := -1
		for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			indent := len(line) - len(strings.TrimLeft(line, " "))
			if indent == 0 {
				inServices = strings.HasPrefix(trimmed, "services:")
				serviceIndent = -1
				continue
			}
			if !inServices {
				continue
			}
			if serviceIndent == -1 {
				serviceIndent = indent
			}
			if indent == serviceIndent && strings.HasSuffix(trimmed, ":") {
				svc := strings.TrimSpace(strings.TrimSuffix(trimmed, ":"))
				if svc != "" && !strings.Contains(svc, " ") {
					services = append(services, svc)
				}
			}
		}
		if len(services) > 0 {
			if len(services) > 8 {
				services = services[:8]
			}
			return services, fname, true
		}
	}
	return nil, "", false
}

func inspectGitOriginRepoName(root string) string {
	gitDir := resolveGitDir(root)
	if gitDir == "" {
		return ""
	}
	raw, err := readFilePrefix(filepath.Join(gitDir, "config"), 8192)
	if err != nil {
		return ""
	}
	inOrigin := false
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "[") {
			inOrigin = strings.Contains(strings.ToLower(t), `remote "origin"`)
			continue
		}
		if !inOrigin {
			continue
		}
		if m := gitOriginRe.FindStringSubmatch(line); len(m) == 2 {
			u := strings.TrimSpace(m[1])
			u = strings.TrimSuffix(u, ".git")
			u = strings.TrimRight(u, "/")
			idx := strings.LastIndexAny(u, "/:")
			if idx >= 0 && idx+1 < len(u) {
				return strings.TrimSpace(u[idx+1:])
			}
		}
	}
	return ""
}

func inspectRecentGitSubjects(root string, maxCount int) []string {
	gitDir := resolveGitDir(root)
	if gitDir == "" || maxCount <= 0 {
		return nil
	}
	raw, err := readFilePrefix(filepath.Join(gitDir, "logs", "HEAD"), 32768)
	if err != nil || strings.TrimSpace(raw) == "" {
		return nil
	}
	lines := strings.Split(strings.ReplaceAll(strings.TrimSpace(raw), "\r\n", "\n"), "\n")
	var subjects []string
	seen := make(map[string]bool)
	for i := len(lines) - 1; i >= 0 && len(subjects) < maxCount; i-- {
		parts := strings.SplitN(lines[i], "\t", 2)
		if len(parts) != 2 {
			continue
		}
		msg := strings.TrimSpace(parts[1])
		for _, prefix := range []string{"commit (initial): ", "commit: ", "commit (amend): "} {
			if strings.HasPrefix(msg, prefix) {
				subj := strings.TrimSpace(strings.TrimPrefix(msg, prefix))
				if subj != "" && !seen[subj] {
					seen[subj] = true
					subjects = append(subjects, clampRunes(subj, 120))
				}
				break
			}
		}
	}
	return subjects
}

func resolveGitDir(root string) string {
	dotGit := filepath.Join(root, ".git")
	info, err := os.Stat(dotGit)
	if err != nil {
		return ""
	}
	if info.IsDir() {
		return dotGit
	}
	// Handle git worktree/submodule pointer files ("gitdir: ...")
	raw, err := readFilePrefix(dotGit, 1024)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(raw, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(strings.ToLower(t), "gitdir:") {
			target := strings.TrimSpace(t[len("gitdir:"):])
			if !filepath.IsAbs(target) {
				target = filepath.Join(root, target)
			}
			return filepath.Clean(target)
		}
	}
	return ""
}

func inspectTopLevelEntries(root string, maxEntries int) []string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || defaultSkipDirs[strings.ToLower(name)] {
			continue
		}
		if e.IsDir() {
			name += "/"
		}
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) > maxEntries {
		names = names[:maxEntries]
	}
	return names
}

func clampRunes(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if maxRunes <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return strings.TrimSpace(string(r[:maxRunes])) + "…"
}
