package store

import (
	"crypto/sha256"
	"errors"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/redact"
)

func profileEntry(line string) string {
	body := strings.Join(strings.Fields(line), " ")
	if strings.HasPrefix(body, "- ") || strings.HasPrefix(body, "* ") || strings.HasPrefix(body, "+ ") {
		body = body[2:]
	}
	return body
}

// WithoutGlobalProfileFacts removes exact whole entries, never a substring.
// Keep headings, unrelated lines and their original order (including blank lines).
func WithoutGlobalProfileFacts(md string, facts []Fact) string {
	return replaceGlobalProfileFacts(md, facts, "")
}

func replaceGlobalProfileFacts(md string, facts []Fact, replacement string) string {
	remove := make(map[string]bool)
	for _, f := range facts {
		if f.Scope != ScopeGlobal {
			continue
		}
		full := strings.Join(strings.Fields(redact.Sanitize(f.Content)), " ")
		for _, text := range []string{full, boundedBulletText(full)} {
			if text != "" {
				remove[strings.ToLower(text)] = true
			}
		}
	}
	if len(remove) == 0 {
		return md
	}
	lines := strings.Split(md, "\n")
	kept := lines[:0]
	for _, line := range lines {
		body := strings.ToLower(profileEntry(line))
		if strings.HasPrefix(strings.TrimSpace(line), "#") || !remove[body] && !remove[profileContent(body)] {
			kept = append(kept, line)
		} else if replacement != "" {
			kept = append(kept, replacement)
			replacement = ""
		}
	}
	return strings.Join(kept, "\n")
}

// The category is presentation metadata. A curated profile may still carry
// the previous category or casing after an in-place edit.
func profileContent(body string) string {
	if label, text, ok := strings.Cut(body, "] "); ok && strings.HasPrefix(label, "[") && IsFactCategory(label[1:]) {
		return text
	}
	return body
}

// RemoveGlobalProfileFacts avoids re-rendering a curated profile from the
// newest database records when a single global preference is withdrawn.
func RemoveGlobalProfileFacts(home string, facts []Fact, limits config.LimitsConfig) (bool, error) {
	return ApplyGlobalProfileDelta(home, facts, nil, limits)
}

func globalBudgets(limits config.LimitsConfig) (int, int) {
	lines, bytes := limits.GlobalProfileMaxLines, limits.GlobalProfileMaxBytes
	if lines <= 0 {
		lines = config.DefaultGlobalMaxLines
	}
	if bytes <= 0 {
		bytes = config.DefaultGlobalMaxBytes
	}
	return lines, bytes
}

// PreviewGlobalProfileDelta preserves the curated prefix. A qualifier at the
// end of a long preference can change its meaning, so append whole entries
// only. Overflow remains available through dynamic fact recall.
func PreviewGlobalProfileDelta(current string, retired, added []Fact, limits config.LimitsConfig) string {
	result := strings.TrimSpace(WithoutGlobalProfileFacts(current, retired))
	if len(added) == 0 && result == current {
		return result
	}
	maxLines, maxBytes := globalBudgets(limits)
	seen := make(map[string]bool)
	for _, line := range strings.Split(result, "\n") {
		body := strings.ToLower(profileEntry(line))
		seen[body], seen[profileContent(body)] = true, true
	}
	for _, f := range added {
		if f.Scope != ScopeGlobal || (f.Status != "" && f.Status != StatusActive) ||
			f.Category == CategoryPlanned || (f.Category != "" && !IsFactCategory(f.Category)) {
			continue
		}
		full := strings.Join(strings.Fields(redact.Sanitize(f.Content)), " ")
		key := strings.ToLower(full)
		if full == "" || seen[key] || seen[strings.ToLower(boundedBulletText(full))] {
			continue
		}
		prefix := "- "
		if f.Category != "" && f.Category != "fact" {
			prefix += "[" + f.Category + "] "
		}
		base := result
		if base == "" {
			base = "# Global Profile"
		}
		entry := prefix + full
		candidate := base + "\n" + entry
		if len(retired) == 1 && len(added) == 1 && result != strings.TrimSpace(current) {
			candidate = strings.TrimSpace(replaceGlobalProfileFacts(current, retired, entry))
		}
		if lines, bytes := MeasureMarkdown(candidate); lines <= maxLines && bytes <= maxBytes {
			result = candidate
			seen[key] = true
		}
	}
	if result == current {
		return current
	}
	// Match the bounded writer's blank-line normalization after retirement.
	return strings.TrimSpace(strings.Join(normalizeLines(redact.Sanitize(result)), "\n"))
}

// ApplyGlobalProfileDelta reads at apply time so edits made during a model
// request survive. Only an actual change consumes a rolling snapshot.
func ApplyGlobalProfileDelta(home string, retired, added []Fact, limits config.LimitsConfig) (bool, error) {
	if len(retired) == 0 && len(added) == 0 {
		return false, nil
	}
	path := GlobalProfilePath(home)
	current, err := ReadMarkdown(path)
	if err != nil {
		return false, err
	}
	return writeGlobalProfileDelta(home, current, retired, added, limits)
}

// RefreshGlobalProfile serializes post-commit profile edits from independent
// clients. Recheck each committed row after waiting: a delayed add must not
// put a forgotten entry back, or a delayed forget undo a later restoration.
func (s *Store) RefreshGlobalProfile(retired, added []Fact, limits config.LimitsConfig) (bool, error) {
	if len(retired) == 0 && len(added) == 0 {
		return false, nil
	}
	// Reuse the cross-process byte-range reservation with a dedicated key.
	// No database writer is held during file I/O.
	key := sha256.Sum256([]byte("\x00pro-memory/global-profile"))
	deadline := time.Now().Add(2 * time.Second)
	for {
		lock, err := lockPrompt(s.homeDir, key)
		if err != nil {
			return false, err
		}
		if lock != nil {
			defer lock.Close()
			break
		}
		if time.Now().After(deadline) {
			return false, errors.New("global profile update in progress")
		}
		time.Sleep(5 * time.Millisecond)
	}
	current, err := ReadMarkdown(GlobalProfilePath(s.homeDir))
	if err != nil {
		return false, err
	}
	var remove, insert []Fact
	hidden := make(map[string]bool)
	for _, f := range retired {
		if f.Scope != ScopeGlobal {
			continue
		}
		live, err := s.GetFact(f.ID)
		if err != nil {
			return false, err
		}
		if live.Status == StatusDeleted {
			// A manual re-add may have a new ID but own the same entry.
			var active bool
			if err := s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM facts WHERE scope='global' AND status='active' AND content_hash=?)`,
				NormalizeContentHash(f.Content)).Scan(&active); err != nil {
				return false, err
			}
			if active {
				continue
			}
		}
		replacement := live.SupersededBy
		if live.Status == StatusActive {
			replacement = live.ID
		}
		if h, known := hidden[replacement]; replacement != "" && (!known || h) {
			hidden[replacement] = WithoutGlobalProfileFacts(current, []Fact{f}) == current
		}
		if live.Status == StatusActive && live.Category == f.Category && live.Content == f.Content && live.Scope == f.Scope {
			continue
		}
		remove = append(remove, f)
	}
	for _, f := range added {
		// A dynamic-only edit should not change the header or prevent
		// unrelated new preferences in the same batch from appearing.
		if f.Scope != ScopeGlobal || hidden[f.ID] {
			continue
		}
		live, err := s.GetFact(f.ID)
		if err != nil {
			return false, err
		}
		if live.Scope == ScopeGlobal && live.Status == StatusActive {
			insert = append(insert, live)
		}
	}
	return writeGlobalProfileDelta(s.homeDir, current, remove, insert, limits)
}

func writeGlobalProfileDelta(home, current string, retired, added []Fact, limits config.LimitsConfig) (bool, error) {
	path := GlobalProfilePath(home)
	filtered := PreviewGlobalProfileDelta(current, retired, added, limits)
	if filtered == current {
		return false, nil
	}
	maxLines, maxBytes := globalBudgets(limits)
	if lines, bytes := MeasureMarkdown(filtered); lines > maxLines || bytes > maxBytes {
		// A newly reduced budget cannot prevent a withdrawal or truncate
		// unrelated curated lines. Preview admits no additions over budget.
		maxLines, maxBytes = max(maxLines, lines), max(maxBytes, bytes)
	}
	if err := SnapshotFile(home, "global-profile", path, 5); err != nil {
		return false, err
	}
	_, err := WriteBoundedMarkdownWithBytes(path, filtered, maxLines, maxBytes)
	return err == nil, err
}
