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

// SnapshotInfo is one rolling snapshot kept by SnapshotFile.
type SnapshotInfo struct {
	Name    string    `json:"name"`
	Path    string    `json:"path"`
	Size    int64     `json:"size"`
	TakenAt time.Time `json:"taken_at"`
}

// ListSnapshots returns the snapshots SnapshotFile kept for label, newest first.
func ListSnapshots(homeDir, label string) ([]SnapshotInfo, error) {
	dir := SnapshotsDir(homeDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	prefix := sanitizeSnapshotLabel(label) + "-"
	var out []SnapshotInfo
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".md") {
			continue
		}
		stamp := strings.TrimSuffix(strings.TrimPrefix(name, prefix), ".md")
		// The label of another project may extend this one ("project-a" and "project-a-b"): only a bare timestamp belongs here.
		taken, err := time.ParseInLocation("20060102-150405.000000000", stamp, time.Local)
		if err != nil {
			continue
		}
		info := SnapshotInfo{Name: name, Path: filepath.Join(dir, name), TakenAt: taken}
		if fi, err := e.Info(); err == nil {
			info.Size = fi.Size()
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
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

// WriteBoundedMarkdown sanitizes content, collapses blank lines, enforces maxLines and default byte cap,
// and atomically writes the Markdown file so memory notes can never bloat unboundedly.
func WriteBoundedMarkdown(path, content string, maxLines int) (int, error) {
	return WriteBoundedMarkdownWithBytes(path, content, maxLines, config.DefaultProjectMaxBytes)
}

// WriteBoundedMarkdownWithBytes enforces both a line cap and a UTF-8 byte budget so static session headers
// stay compact even when individual bullets are verbose.
func WriteBoundedMarkdownWithBytes(path, content string, maxLines, maxBytes int) (int, error) {
	final, n := BoundMarkdown(content, maxLines, maxBytes)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return 0, fmt.Errorf("create markdown dir: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(final), 0o600); err != nil {
		return 0, fmt.Errorf("write temp markdown: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return 0, fmt.Errorf("commit markdown %s: %w", path, err)
	}
	return n, nil
}

// BoundMarkdown returns exactly what WriteBoundedMarkdownWithBytes writes for content (sanitized, blank
// runs collapsed, capped at maxLines and maxBytes) and its line count, without writing anything.
func BoundMarkdown(content string, maxLines, maxBytes int) (string, int) {
	if maxLines <= 0 {
		maxLines = config.DefaultProjectMaxLines
	}
	if maxBytes <= 0 {
		maxBytes = config.DefaultProjectMaxBytes
	}
	lines := normalizeLines(redact.Sanitize(content))
	if len(lines) > maxLines {
		lines = lines[:maxLines]
	}
	lines = trimLinesToByteBudget(lines, maxBytes)
	if len(lines) == 0 {
		return "", 0
	}
	return strings.Join(lines, "\n") + "\n", len(lines)
}

// MeasureMarkdown counts the lines and UTF-8 bytes content takes once normalized the way the bounded
// writer normalizes it (sanitized, trailing spaces trimmed, blank runs collapsed), before any cap.
func MeasureMarkdown(content string) (lines, bytes int) {
	norm := normalizeLines(redact.Sanitize(content))
	if len(norm) == 0 {
		return 0, 0
	}
	return len(norm), len(strings.Join(norm, "\n")) + 1
}

func trimLinesToByteBudget(lines []string, maxBytes int) []string {
	if maxBytes <= 0 || len(lines) == 0 {
		return lines
	}
	var kept []string
	used := 0
	for _, ln := range lines {
		lineBytes := len(ln) + 1 // trailing newline
		if used+lineBytes <= maxBytes {
			kept = append(kept, ln)
			used += lineBytes
			continue
		}
		if len(kept) == 0 {
			// Always keep at least one truncated line rather than producing an empty file.
			kept = append(kept, truncateUTF8Bytes(ln, maxBytes-1))
		}
		break
	}
	for len(kept) > 0 && kept[len(kept)-1] == "" {
		kept = kept[:len(kept)-1]
	}
	return kept
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	const ellipsis = "…"
	if maxBytes <= len(ellipsis) {
		return ""
	}
	limit := maxBytes - len(ellipsis)
	var b strings.Builder
	for _, r := range s {
		if b.Len()+len(string(r)) > limit {
			break
		}
		b.WriteRune(r)
	}
	return strings.TrimRight(b.String(), " \t") + ellipsis
}

const deterministicBulletMaxRunes = 110

func boundedBulletText(oneLine string) string {
	if runes := []rune(oneLine); len(runes) > deterministicBulletMaxRunes {
		return strings.TrimRight(string(runes[:deterministicBulletMaxRunes]), " \t，。；,;:") + "…"
	}
	return oneLine
}

// RenderDeterministicNotes builds a clean bounded Markdown note directly from active facts
// (used when LLM consolidation is disabled, as hub-route fallback, or after manual add/forget/import).
func RenderDeterministicNotes(title string, facts []Fact, maxLines int) string {
	return RenderDeterministicNotesWithBytes(title, facts, maxLines, config.DefaultProjectMaxBytes)
}

// RenderDeterministicNotesWithBytes renders active facts into compact single-line bullets bounded by
// both line count and UTF-8 byte budget so fallback notes never bloat session headers.
func RenderDeterministicNotesWithBytes(title string, facts []Fact, maxLines, maxBytes int) string {
	if maxLines <= 0 {
		maxLines = config.DefaultProjectMaxLines
	}
	if maxBytes <= 0 {
		maxBytes = config.DefaultProjectMaxBytes
	}
	lines := []string{"# " + title}
	if len(facts) == 0 {
		return strings.Join(lines, "\n")
	}
	usedBytes := len(lines[0]) + 1
	for _, f := range facts {
		if len(lines) >= maxLines {
			break
		}
		oneLine := strings.Join(strings.Fields(f.Content), " ")
		if oneLine == "" {
			continue
		}
		oneLine = boundedBulletText(oneLine)
		prefix := "- "
		if f.Category != "" && f.Category != "fact" {
			prefix = "- [" + f.Category + "] "
		}
		entry := prefix + oneLine
		if usedBytes+len(entry)+1 > maxBytes {
			break
		}
		lines = append(lines, entry)
		usedBytes += len(entry) + 1
	}
	return strings.Join(lines, "\n")
}

// SyncMarkdownFromFacts deterministically refreshes only the requested scope.
func (s *Store) SyncMarkdownFromFacts(id project.Identity, globalMax, projectMax int) error {
	if id.Key != "" && id.Key != ScopeGlobal {
		return s.SyncProjectMarkdownFromFacts(id, projectMax, config.DefaultProjectMaxBytes)
	}
	gFacts, err := s.ListFacts(ScopeGlobal, "", StatusActive, globalMax)
	if err != nil {
		return err
	}
	if len(gFacts) > 0 {
		body := RenderDeterministicNotesWithBytes("Global Profile", gFacts, globalMax, config.DefaultGlobalMaxBytes)
		if _, err := WriteBoundedMarkdownWithBytes(GlobalProfilePath(s.homeDir), body, globalMax, config.DefaultGlobalMaxBytes); err != nil {
			return err
		}
	}
	return nil
}

// SyncProjectMarkdownFromFacts refreshes the affected project's notes and
// export only. Even the last removal must clear its old generated bullet.
func (s *Store) SyncProjectMarkdownFromFacts(id project.Identity, maxLines, maxBytes int) error {
	if id.Key == "" || id.Key == ScopeGlobal {
		return errors.New("project key required")
	}
	facts, err := s.ListFacts(ScopeProject, id.Key, StatusActive, maxLines)
	if err != nil {
		return err
	}
	body := RenderDeterministicNotesWithBytes("Project Notes: "+id.Name, facts, maxLines, maxBytes)
	if _, _, err := s.WriteProjectNotesWithBytes(id, body, maxLines, maxBytes); err != nil {
		return err
	}
	if IsRepoSynced(id) {
		_, err = s.ExportProjectToRepo(id, maxLines)
	}
	return err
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

const (
	bootIndexLineMaxRunes = 90
	bootIndexFactScanCap  = 500
)

var bootIndexCategoryRank = map[string]int{
	"decision": 0, "pitfall": 1, "workflow": 2, "preference": 3, "fact": 4, "planned": 5,
}

// BuildBootIndexSection renders a tightly bounded "more facts" catalog for SessionStart: active project facts
// that are not already reflected in notes.md (skipping expired plans and recalled-but-never-used noise), or,
// for a hub with no overflow, a quick list of its active subprojects. Output is deterministic for the same
// data so the static header stays cache-friendly. Returns "" when disabled or when there is nothing to list.
// Adapted from the separate catalog budget in lonelyman0108/kioku apps/server/src/recall/boot.ts @ 4634f1a (Apache-2.0).
func (s *Store) BuildBootIndexSection(proj project.Identity, notesMD string, maxLines, maxBytes int, now int64) string {
	if maxLines <= 0 || proj.Key == "" || proj.Key == ScopeGlobal {
		return ""
	}
	if maxBytes <= 0 {
		maxBytes = config.DefaultProjectIndexBytes
	}
	facts, err := s.ListFacts(ScopeProject, proj.Key, StatusActive, bootIndexFactScanCap)
	if err != nil {
		return ""
	}
	notesLower := strings.ToLower(notesMD)
	var notesLines []map[string]bool
	for _, ln := range strings.Split(notesMD, "\n") {
		if toks := DedupTokens(ln); len(toks) >= 2 {
			notesLines = append(notesLines, toks)
		}
	}
	var overflow []Fact
	for _, f := range facts {
		if f.IsExpiredPlanned(now) || (f.RecalledCount >= 5 && f.UsedCount == 0) {
			continue
		}
		if coveredByNotes(f.Content, notesLower, notesLines) {
			continue
		}
		overflow = append(overflow, f)
	}

	var header string
	var bullets []string
	if len(overflow) > 0 {
		sort.Slice(overflow, func(i, j int) bool {
			a, b := overflow[i], overflow[j]
			if a.UsedCount != b.UsedCount {
				return a.UsedCount > b.UsedCount
			}
			ra, okA := bootIndexCategoryRank[a.Category]
			rb, okB := bootIndexCategoryRank[b.Category]
			if !okA {
				ra = len(bootIndexCategoryRank)
			}
			if !okB {
				rb = len(bootIndexCategoryRank)
			}
			if ra != rb {
				return ra < rb
			}
			return a.ID < b.ID
		})
		header = fmt.Sprintf("[More Project Facts: %d not in notes — expand with `pro-memory search <keywords>`]", len(overflow))
		for _, f := range overflow {
			bullets = append(bullets, "- ("+f.Category+") "+clipRunes(f.Content, bootIndexLineMaxRunes))
		}
	} else if rec, err := s.GetProjectByKey(proj.Key); err == nil && rec.Role == project.RoleHub {
		children, err := s.ListChildProjects(proj.Key, false)
		if err != nil || len(children) == 0 {
			return ""
		}
		sort.Slice(children, func(i, j int) bool {
			if children[i].Name != children[j].Name {
				return children[i].Name < children[j].Name
			}
			return children[i].Key < children[j].Key
		})
		header = fmt.Sprintf("[Hub Subprojects: %d — memory lives per subproject; search with `pro-memory search --project <dir> <keywords>`]", len(children))
		for _, c := range children {
			line := "- " + c.Name
			if strings.TrimSpace(c.Summary) != "" {
				line += ": " + c.Summary
			}
			bullets = append(bullets, clipRunes(line, bootIndexLineMaxRunes))
		}
	}
	if header == "" || len(bullets) == 0 {
		return ""
	}
	out := header
	used := len(header)
	count := 0
	for _, b := range bullets {
		if count >= maxLines || used+1+len(b) > maxBytes {
			break
		}
		out += "\n" + b
		used += 1 + len(b)
		count++
	}
	if count == 0 {
		return ""
	}
	return out
}

func coveredByNotes(content, notesLower string, notesLines []map[string]bool) bool {
	trimmed := strings.ToLower(strings.Join(strings.Fields(content), " "))
	if trimmed == "" {
		return true
	}
	prefix := trimmed
	if r := []rune(prefix); len(r) > 40 {
		prefix = string(r[:40])
	}
	if notesLower != "" && strings.Contains(notesLower, prefix) {
		return true
	}
	toks := DedupTokens(content)
	if len(toks) == 0 {
		return false
	}
	for _, lineToks := range notesLines {
		hit := 0
		for t := range toks {
			if lineToks[t] {
				hit++
			}
		}
		if float64(hit)/float64(len(toks)) >= 0.6 {
			return true
		}
	}
	return false
}

func clipRunes(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return strings.TrimRight(string(r[:max]), " \t，。；,;:") + "…"
}
