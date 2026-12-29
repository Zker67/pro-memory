package store

import (
	"errors"
	"strings"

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
		full := strings.Join(strings.Fields(f.Content), " ")
		for _, text := range []string{full, boundedBulletText(full)} {
			if text != "" {
				remove[text] = true
				if f.Category != "" {
					remove["["+f.Category+"] "+text] = true
				}
			}
		}
	}
	if len(remove) == 0 {
		return md
	}
	lines := strings.Split(md, "\n")
	kept := lines[:0]
	for _, line := range lines {
		body := profileEntry(line)
		if !remove[body] || strings.HasPrefix(strings.TrimSpace(line), "#") {
			kept = append(kept, line)
		} else if replacement != "" {
			kept = append(kept, replacement)
			replacement = ""
		}
	}
	return strings.Join(kept, "\n")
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
		body := profileEntry(line)
		if strings.HasPrefix(body, "[") {
			if _, text, ok := strings.Cut(body, "] "); ok {
				body = text
			}
		}
		seen[strings.ToLower(body)] = true
	}
	for _, f := range added {
		if f.Scope != ScopeGlobal || (f.Status != "" && f.Status != StatusActive) {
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
	filtered := PreviewGlobalProfileDelta(current, retired, added, limits)
	if filtered == current {
		return false, nil
	}
	maxLines, maxBytes := globalBudgets(limits)
	if lines, bytes := MeasureMarkdown(filtered); lines > maxLines || bytes > maxBytes {
		return false, errors.New("existing global profile exceeds budget after removal")
	}
	if err := SnapshotFile(home, "global-profile", path, 5); err != nil {
		return false, err
	}
	_, err = WriteBoundedMarkdownWithBytes(path, filtered, maxLines, maxBytes)
	return err == nil, err
}
