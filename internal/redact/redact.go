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
	for i, re := range secretPatterns {
		if i == len(secretPatterns)-1 {
			out = re.ReplaceAllString(out, `${1}[REDACTED]${3}`)
		} else {
			out = re.ReplaceAllString(out, "[REDACTED]")
		}
	}
	return out
}

// ContainsSecret reports whether text appears to contain an unredacted secret.
func ContainsSecret(text string) bool {
	return Sanitize(text) != StripInjected(text)
}
