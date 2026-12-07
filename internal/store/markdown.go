package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/redact"
)

func GlobalProfilePath(homeDir string) string {
	return filepath.Join(config.MemoryRoot(homeDir), "global", "profile.md")
}

func ProjectNotesPath(homeDir, projectKey string) string {
	return filepath.Join(config.MemoryRoot(homeDir), "projects", projectKey, "notes.md")
}

func SnapshotsDir(homeDir string) string {
	return filepath.Join(homeDir, "snapshots")
}

// SnapshotFile saves a rolling local backup of srcPath under ~/.pro-memory/snapshots/ (never inside project repos)
// before LLM consolidation overwrites Markdown notes, keeping at most maxKeep recent snapshots per label.
func SnapshotFile(homeDir, label, srcPath string, maxKeep int) error {
	if strings.TrimSpace(homeDir) == "" || strings.TrimSpace(srcPath) == "" {
		return nil
	}
	raw, err := os.ReadFile(srcPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	if maxKeep <= 0 {
		maxKeep = 5
	}
	safeLabel := sanitizeSnapshotLabel(label)
	dir := SnapshotsDir(homeDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	name := fmt.Sprintf("%s-%s.md", safeLabel, time.Now().Format("20060102-150405.000000000"))
	if err := os.WriteFile(filepath.Join(dir, name), raw, 0o600); err != nil {
		return err
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	prefix := safeLabel + "-"
	var matched []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), prefix) && strings.HasSuffix(e.Name(), ".md") {
			matched = append(matched, e.Name())
		}
	}
	sort.Strings(matched)
	if len(matched) > maxKeep {
		for _, old := range matched[:len(matched)-maxKeep] {
			_ = os.Remove(filepath.Join(dir, old))
		}
	}
	return nil
}

func sanitizeSnapshotLabel(label string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(label)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "note"
	}
	return out
}

func ReadMarkdown(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}

// WriteBoundedMarkdown sanitizes content, collapses blank lines, enforces maxLines hard cap,
// and atomically writes the Markdown file so memory notes can never bloat unboundedly.
func WriteBoundedMarkdown(path, content string, maxLines int) (int, error) {
	if maxLines <= 0 {
		maxLines = 40
	}
	clean := redact.Sanitize(content)
	lines := normalizeLines(clean)
	if len(lines) > maxLines {
		lines = lines[:maxLines]
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return 0, fmt.Errorf("create markdown dir: %w", err)
	}
	final := ""
	if len(lines) > 0 {
		final = strings.Join(lines, "\n") + "\n"
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(final), 0o600); err != nil {
		return 0, fmt.Errorf("write temp markdown: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return 0, fmt.Errorf("commit markdown %s: %w", path, err)
	}
	return len(lines), nil
}

// RenderDeterministicNotes builds a clean bounded Markdown note directly from active facts
// (used when LLM consolidation is disabled or immediately after manual add/forget/import).
func RenderDeterministicNotes(title string, facts []Fact, maxLines int) string {
	if maxLines <= 0 {
		maxLines = 40
	}
	var lines []string
	lines = append(lines, "# "+title)
	if len(facts) == 0 {
		return strings.Join(lines, "\n")
	}
	for _, f := range facts {
		if len(lines) >= maxLines {
			break
		}
		oneLine := strings.Join(strings.Fields(f.Content), " ")
		if oneLine == "" {
			continue
		}
		prefix := "- "
		if f.Category != "" && f.Category != "fact" {
			prefix = "- [" + f.Category + "] "
		}
		lines = append(lines, prefix+oneLine)
	}
	return strings.Join(lines, "\n")
}

// SyncMarkdownFromFacts deterministically refreshes global/project Markdown files from active facts.
func (s *Store) SyncMarkdownFromFacts(id project.Identity, globalMax, projectMax int) error {
	gFacts, err := s.ListFacts(ScopeGlobal, "", StatusActive, globalMax)
	if err != nil {
		return err
	}
	if len(gFacts) > 0 {
		body := RenderDeterministicNotes("Global Profile", gFacts, globalMax)
		if _, err := WriteBoundedMarkdown(GlobalProfilePath(s.homeDir), body, globalMax); err != nil {
			return err
		}
	}
	if id.Key != "" && id.Key != ScopeGlobal {
		pFacts, err := s.ListFacts(ScopeProject, id.Key, StatusActive, projectMax)
		if err != nil {
			return err
		}
		if len(pFacts) > 0 {
			body := RenderDeterministicNotes("Project Notes: "+id.Name, pFacts, projectMax)
			if _, _, err := s.WriteProjectNotes(id, body, projectMax); err != nil {
				return err
			}
		}
		if IsRepoSynced(id) {
			if _, err := s.ExportProjectToRepo(id, projectMax); err != nil {
				return err
			}
		}
	}
	return nil
}

func normalizeLines(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	raw := strings.Split(text, "\n")
	var out []string
	prevBlank := true
	for _, l := range raw {
		trimmed := strings.TrimRight(l, " \t")
		if strings.TrimSpace(trimmed) == "" {
			if !prevBlank {
				out = append(out, "")
				prevBlank = true
			}
			continue
		}
		out = append(out, trimmed)
		prevBlank = false
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}
