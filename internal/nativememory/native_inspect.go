package nativememory

import (
	"context"
	"strings"
	"unicode/utf8"
)

// Inspection holds only navigation data for the open, versioned document.
// It never leaves the local desktop. A file can be up to 2 MiB, so store
// the potentially dense list of matches as 32-bit character positions.
type Inspection struct {
	Hits           []int32
	Headings       []Heading
	PartialOutline bool
}

type Heading struct {
	Title  string
	Offset int
	Level  int
}

// Inspect runs only on an explicit outline or find request. Re-reading each
// 1,800 character passage separately would re-scan and redact the file for
// every passage, and could span more than one version.
func Inspect(ctx context.Context, g Grant, ref, version, term string) (Inspection, error) {
	if len(ref) != 36 || !strings.HasPrefix(ref, "nm1_") || version == "" || !utf8.ValidString(term) || strings.ContainsRune(term, 0) || utf8.RuneCountInString(term) > 256 {
		return Inspection{}, errRange
	}
	var out Inspection
	found := false
	q := selection{ref: ref, inspect: func(item Item, body string) error {
		if item.Version != version {
			return errSource
		}
		found = true
		if term == "" {
			out.outline(body)
		} else {
			out.Hits = matchOffsets(body, term)
		}
		return nil
	}}
	if err := q.run(ctx, g); err != nil {
		return Inspection{}, err
	}
	if !found {
		return Inspection{}, errMissing
	}
	return out, nil
}

// Match the native library's case-insensitive literal search. Byte counts
// may change on lowercasing, rune positions in the sanitized text don't.
func matchOffsets(body, term string) []int32 {
	if term == "" {
		return nil
	}
	lower, needle := strings.ToLower(body), strings.ToLower(term)
	var result []int32
	at, size := 0, utf8.RuneCountInString(needle)
	for {
		i := strings.Index(lower, needle)
		if i < 0 {
			return result
		}
		at += utf8.RuneCountInString(lower[:i])
		result = append(result, int32(at))
		at += size
		lower = lower[i+len(needle):]
	}
}

// Parse ATX headings outside fenced code. Keep identical titles separate
// by using the original rune position, including CRLF and indentation.
func (m *Inspection) outline(body string) {
	at := 0
	var fence byte
	var width int
	for line := range strings.SplitSeq(body, "\n") {
		start := at
		at += utf8.RuneCountInString(line) + 1
		t := strings.TrimLeft(line, " ")
		if len(line)-len(t) > 3 || len(t) == 0 {
			continue
		}
		if t[0] == '~' || t[0] == '`' {
			n := 1
			for n < len(t) && t[n] == t[0] {
				n++
			}
			if fence == 0 && n >= 3 {
				fence, width = t[0], n
			} else if fence == t[0] && n >= width && strings.TrimSpace(t[n:]) == "" {
				fence = 0
			}
			continue
		}
		if fence != 0 || t[0] != '#' {
			continue
		}
		level := len(t) - len(strings.TrimLeft(t, "#"))
		if level > 6 || level >= len(t) || t[level] != ' ' && t[level] != '\t' {
			continue
		}
		label := strings.TrimSpace(t[level:])
		if label == "" {
			continue
		}
		if len(m.Headings) >= 256 {
			m.PartialOutline = true
			return
		}
		label = safeTitle(label)
		if r := []rune(label); len(r) > 72 {
			label = string(r[:71]) + "…"
		}
		m.Headings = append(m.Headings, Heading{Title: strings.Clone(label), Offset: start, Level: level})
	}
}
