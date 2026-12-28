package hook

import "strings"

// Only fold exact repeats within flat, single-line lists. Preserve the first
// occurrence and its order so appending a duplicate cannot churn the digest.
func uniqueNoteBullets(md string) string {
	if !strings.Contains(md, "- ") || strings.Contains(md, "```") || strings.Contains(md, "~~~") {
		return md
	}
	lines := strings.Split(md, "\n")
	seen := make(map[string]bool)
	out := lines[:0]
	for i, line := range lines {
		if !strings.HasPrefix(line, "- ") {
			clear(seen)
		} else if i+1 < len(lines) && lines[i+1] != "" && !strings.HasPrefix(lines[i+1], "- ") {
			// A nested list or continuation can change the meaning of its parent.
			clear(seen)
		} else if seen[line] {
			continue
		} else {
			seen[line] = true
		}
		out = append(out, line)
	}
	if len(out) == len(lines) {
		return md
	}
	return strings.Join(out, "\n")
}

// Preserve case, values, negations, and technical punctuation while comparing
// inline Markdown code spans with the plain prose used by the recall engine.
func comparableBullet(s string) string {
	s = strings.TrimSuffix(strings.TrimSpace(s), "。")
	if strings.Count(s, "`")%2 != 0 {
		return s
	}
	return strings.ReplaceAll(s, "`", "")
}
