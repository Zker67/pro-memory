package store

import "strings"

// ReadOpeningProfile is the global portion of the SessionStart header.
// It never reads a project, a native client's files or the fact database.
func ReadOpeningProfile(home string) (string, error) {
	md, err := ReadMarkdown(GlobalProfilePath(home))
	return UniqueNoteBullets(md), err
}

// UniqueNoteBullets only folds exact repeats within flat, single-line lists. Preserve the first
// occurrence and its order so appending a duplicate cannot churn the digest.
func UniqueNoteBullets(md string) string {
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
