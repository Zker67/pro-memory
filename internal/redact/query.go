// Outbound query secret stripping (no placeholders).
//
// Approach adapted from lonelyman0108/kioku @ 4634f1a4607486d86089f41a53b243180bee4d25 (Apache-2.0):
// apps/server/src/credential/secretScrubber.ts (prepareEmbeddingQuery, mergeRedactSpans, applyRedactSpans,
// extendUnclosedPemEnd). See NOTICE at the repository root.
package redact

import (
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// QueryScrubScanMaxBytes bounds how much of an outbound query is scanned for secrets.
const QueryScrubScanMaxBytes = 32 * 1024

var (
	// Extra high-confidence prefixes only used for outbound queries so Sanitize output stays unchanged.
	queryOnlyPatterns = []*regexp.Regexp{
		regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}`),
		regexp.MustCompile(`\bgh[ousr]_[A-Za-z0-9]{20,}`),
	}
	pemBeginRe     = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)
	pemEndRe       = regexp.MustCompile(`-----END [A-Z ]*PRIVATE KEY-----`)
	multiSpaceRe   = regexp.MustCompile(`[ \t]{2,}`)
	spaceNewlineRe = regexp.MustCompile(`[ \t]*\n[ \t]*`)
	manyNewlinesRe = regexp.MustCompile(`\n{3,}`)
	blankLineRe    = regexp.MustCompile(`\r?\n[ \t]*\r?\n`)
)

type span struct{ start, end int }

// StripSecretsForQuery prepares text that is about to leave the machine for an external recall/routing
// model. High-confidence secrets are replaced by a single space instead of "[REDACTED]" so placeholder
// tokens never skew semantic matching. Text without secrets is returned trimmed and truncated only.
func StripSecretsForQuery(text string, maxRunes int) (string, bool) {
	trimmed := strings.TrimSpace(StripInjected(text))
	if trimmed == "" {
		return "", false
	}
	window := trimmed
	if len(window) > QueryScrubScanMaxBytes {
		cut := QueryScrubScanMaxBytes
		for cut > 0 && !utf8.RuneStart(window[cut]) {
			cut--
		}
		window = window[:cut]
	}
	spans := collectSecretSpans(window)
	if len(spans) == 0 {
		return truncateRunes(trimmed, maxRunes), false
	}
	var b strings.Builder
	cursor := 0
	for _, sp := range mergeSpans(spans) {
		b.WriteString(window[cursor:sp.start])
		b.WriteByte(' ')
		cursor = sp.end
	}
	b.WriteString(window[cursor:])
	cleaned := multiSpaceRe.ReplaceAllString(b.String(), " ")
	cleaned = spaceNewlineRe.ReplaceAllString(cleaned, "\n")
	cleaned = manyNewlinesRe.ReplaceAllString(cleaned, "\n\n")
	cleaned = strings.TrimSpace(truncateRunes(strings.TrimSpace(cleaned), maxRunes))
	return cleaned, true
}

func collectSecretSpans(text string) []span {
	var spans []span
	for i, re := range secretPatterns {
		keyValue := i == len(secretPatterns)-1
		for _, m := range re.FindAllStringSubmatchIndex(text, -1) {
			if keyValue {
				// Keep the "api_key=" label (harmless, still informative), strip only the value.
				if len(m) >= 6 && m[4] >= 0 {
					spans = append(spans, span{m[4], m[5]})
				}
				continue
			}
			spans = append(spans, span{m[0], m[1]})
		}
	}
	for _, re := range queryOnlyPatterns {
		for _, m := range re.FindAllStringIndex(text, -1) {
			spans = append(spans, span{m[0], m[1]})
		}
	}
	// Truncated PEM blocks (no END marker) are stripped through the end of the key body.
	for _, m := range pemBeginRe.FindAllStringIndex(text, -1) {
		if pemEndRe.MatchString(text[m[1]:]) {
			continue
		}
		spans = append(spans, span{m[0], unclosedPemEnd(text, m[1])})
	}
	return spans
}

// unclosedPemEnd extends from the BEGIN marker to the first blank line (or end of text).
func unclosedPemEnd(text string, from int) int {
	if loc := blankLineRe.FindStringIndex(text[from:]); loc != nil {
		return from + loc[0]
	}
	return len(text)
}

func mergeSpans(spans []span) []span {
	sort.Slice(spans, func(i, j int) bool {
		if spans[i].start != spans[j].start {
			return spans[i].start < spans[j].start
		}
		return spans[i].end > spans[j].end
	})
	merged := []span{spans[0]}
	for _, sp := range spans[1:] {
		last := &merged[len(merged)-1]
		if sp.start < last.end {
			if sp.end > last.end {
				last.end = sp.end
			}
			continue
		}
		merged = append(merged, sp)
	}
	return merged
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	return string(r[:maxRunes])
}
