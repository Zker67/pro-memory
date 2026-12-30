package nativememory

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Zker67/pro-memory/internal/redact"
)

// A global source can contain links to unrelated private workspaces. Treat
// the rest of a line as private once a locator starts, even for paths with
// spaces. Never resolve or follow a link embedded in a memory.
var privatePath = regexp.MustCompile(`(?im)([a-z][a-z0-9+.-]*://|[a-z]:[\\/]|\\\\|/(?:home|users|mnt|private|root|tmp|workspace)/|(?:^|[\s\x60\[\(=,，：:"'])~?/[^\s])[^\n]*`)
var privateKey = regexp.MustCompile(`(?m)-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*`)
var extraSecret = regexp.MustCompile(`\b(?:xox[baprs]-[A-Za-z0-9-]{10,}|gh[ousr]_[A-Za-z0-9_]{20,})\b`)

func withoutControls(s string) string {
	return strings.Map(func(r rune) rune {
		if (unicode.IsControl(r) && r != '\t' && r != '\n') || (r >= 0xAD && unicode.Is(unicode.Cf, r)) {
			return -1
		}
		return r
	}, s)
}

func safeText(s string) string { return sanitizeBody(withoutControls(s)) }

func sanitizeBody(s string) string {
	s = redact.Sanitize(s)
	if i := strings.Index(s, redact.InjectOpenTag); i >= 0 {
		s = s[:i]
	}
	if strings.Contains(s, "-----BEGIN ") {
		s = privateKey.ReplaceAllString(s, "[REDACTED]")
	}
	if strings.Contains(s, "xox") || strings.Contains(s, "gh") {
		s = extraSecret.ReplaceAllString(s, "[REDACTED]")
	}
	if strings.ContainsAny(s, "/\\") {
		s = privatePath.ReplaceAllString(s, "[私有位置]")
	}
	return strings.TrimSpace(s)
}

func safeTitle(title string) string {
	t := strings.Join(strings.Fields(safeText(title)), " ")
	if t == "" {
		t = "原生记忆"
	}
	if utf8.RuneCountInString(t) > 100 {
		t = string([]rune(t)[:100]) + "…"
	}
	return t
}

// Queries are already lowercased. A term made entirely of Han characters
// or ASCII digits cannot match a casing variant, even in mixed-script text.
// Count the hit in the same string used for the lookup (K and İ can shrink).
func searchText(body, term string) string {
	for _, r := range term {
		if (r < '0' || r > '9') && !unicode.Is(unicode.Han, r) {
			return strings.ToLower(body)
		}
	}
	return body
}

// Only deletion of control characters and complete injected blocks can join
// two previously separate parts of the text without a marker. All subsequent
// substitutions introduce a bracketed mask. Never report a hit before
// rechecking the fully sanitized body, even if the raw term is present.
func searchCandidate(plain, term string) (int, bool) {
	visible := redact.StripInjected(plain)
	lower := searchText(visible, term)
	first := strings.Index(lower, term)
	return first, first >= 0 || strings.ContainsAny(term, "[]") ||
		strings.Contains("redacted", term) || strings.Contains("私有位置", term)
}

func matchText(raw, term string) (snippet string, offset int, found bool) {
	plain := withoutControls(raw)
	first, possible := searchCandidate(plain, term)
	if !possible {
		return "", 0, false
	}
	if prefix := searchPrefix(plain, first); prefix != "" {
		part, start, ok := matchSanitized(sanitizeBody(prefix), term)
		if ok && utf8.RuneCountInString(part) == snippetRunes {
			return part, start, true
		}
	}
	return matchSanitized(sanitizeBody(plain), term)
}

func matchSanitized(body, term string) (string, int, bool) {
	lower := searchText(body, term)
	at := strings.Index(lower, term)
	if at < 0 {
		return "", 0, false
	}
	snippet, offset := excerpt(body, utf8.RuneCountInString(lower[:at]))
	return snippet, offset, true
}

// For a large document a hit near the beginning should not require applying
// every regexp to the remaining megabytes. Only cut at the end of a complete
// line. A nonempty punctuation/digit ending cannot continue a Bearer prefix
// or an unfinished credential assignment across the newline. Multiline keys
// and context blocks always use full-text sanitization. The first matching
// byte in lower-case text is just a hint (Unicode casing can move it).
func searchPrefix(plain string, first int) string {
	const probe = 8 << 10
	if first < 0 || len(plain) < 64<<10 || first+3*probe >= len(plain) ||
		strings.Contains(plain, "-----BEGIN ") || strings.Contains(plain, redact.InjectOpenTag) {
		return ""
	}
	for i, end := first+probe, first+2*probe; i < end; {
		n := strings.IndexByte(plain[i:end], '\n')
		if n < 0 {
			break
		}
		i += n
		last, _ := utf8.DecodeLastRuneInString(plain[:i])
		if strings.ContainsRune(".,!?。！，？；、)]}0123456789", last) {
			return plain[:i]
		}
		i++
	}
	return ""
}

// SafeConclusion checks whether a short, manually authored conclusion can be
// copied into a different scope without exposing a redacted value or a path.
func SafeConclusion(s string) bool { return s == safeText(s) }
