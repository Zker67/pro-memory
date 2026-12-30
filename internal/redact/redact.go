package redact

import (
	"regexp"
	"strings"
)

const (
	InjectOpenTag  = "<pro-memory-context>"
	InjectCloseTag = "</pro-memory-context>"
)

var (
	injectedBlockRe = regexp.MustCompile(`(?s)<pro-memory-context>.*?</pro-memory-context>`)
	secretPatterns  = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b(sk-[a-z0-9_-]{16,})\b`),
		regexp.MustCompile(`(?i)\b(ghp_[a-z0-9]{20,}|github_pat_[a-z0-9_]{20,})\b`),
		regexp.MustCompile(`(?i)\b(AIza[0-9A-Za-z\-_]{25,})\b`),
		regexp.MustCompile(`(?i)\b(AKIA[0-9A-Z]{16})\b`),
		regexp.MustCompile(`(?i)(Bearer\s+[A-Za-z0-9\-._~+/]+=*)`),
		regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`),
		regexp.MustCompile(`(?i)((?:api[_-]?key|secret|token|password|passwd)\s*[:=]\s*["']?)([^\s"',;]{8,})(["']?)`),
	}
	// Most transcript fields are IDs, paths or ordinary prose. Compile the
	// exact same patterns into one existence check rather than allocating
	// seven replacement buffers for every clean field. Keep flags scoped.
	anySecret = func() *regexp.Regexp {
		parts := make([]string, len(secretPatterns))
		for i, pattern := range secretPatterns {
			parts[i] = "(?:" + pattern.String() + ")"
		}
		return regexp.MustCompile(strings.Join(parts, "|"))
	}()
)

// StripInjected removes any previously injected <pro-memory-context>...</pro-memory-context>
// blocks before feeding conversation logs to the consolidator to prevent recursive amplification.
func StripInjected(text string) string {
	if !strings.Contains(text, InjectOpenTag) {
		return text
	}
	return strings.TrimSpace(injectedBlockRe.ReplaceAllString(text, ""))
}

// Sanitize strips injected context blocks and redacts common secret/credential patterns.
func Sanitize(text string) string {
	out := StripInjected(text)
	if !possibleSecret(out) || !anySecret.MatchString(out) {
		return out
	}
	for i, re := range secretPatterns {
		if i == len(secretPatterns)-1 {
			out = re.ReplaceAllString(out, `${1}[REDACTED]${3}`)
		} else {
			out = re.ReplaceAllString(out, "[REDACTED]")
		}
	}
	return out
}

// Every secretPatterns alternative requires one of these literals. Scan only
// for evidence that a match is possible. Boundaries, values and the actual
// replacements remain entirely up to the original regular expressions.
func possibleSecret(s string) bool {
	// Go's simple folding adds only long s and Kelvin sign to ASCII letters.
	// They change the byte length, so leave such inputs to the regexp engine.
	if len(secretPatterns) != 7 || strings.Contains(s, "ſ") || strings.Contains(s, "K") {
		return true
	}
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '-':
			if hasFoldSuffix(s[:i+1], "sk-") || strings.HasPrefix(s[i:], "-----BEGIN ") {
				return true
			}
		case '_':
			if hasFoldSuffix(s[:i+1], "ghp_") || hasFoldSuffix(s[:i+1], "github_pat_") {
				return true
			}
		case 'a', 'A':
			if hasFoldSuffix(s[:i+1], "aiza") || hasFoldSuffix(s[:i+1], "akia") {
				return true
			}
		case 'r', 'R':
			if hasFoldSuffix(s[:i+1], "bearer") {
				return true
			}
		case ':', '=':
			// RE2's \s is precisely [\t\n\f\r ]. Each whitespace run is
			// visited at most once, immediately before its delimiter.
			label := strings.TrimRight(s[:i], "\t\n\f\r ")
			if hasFoldSuffix(label, "key") || hasFoldSuffix(label, "secret") ||
				hasFoldSuffix(label, "token") || hasFoldSuffix(label, "password") || hasFoldSuffix(label, "passwd") {
				return true
			}
		}
	}
	return false
}

func hasFoldSuffix(s, suffix string) bool {
	return len(s) >= len(suffix) && strings.EqualFold(s[len(s)-len(suffix):], suffix)
}

// ContainsSecret reports whether text appears to contain an unredacted secret.
func ContainsSecret(text string) bool {
	return Sanitize(text) != StripInjected(text)
}
