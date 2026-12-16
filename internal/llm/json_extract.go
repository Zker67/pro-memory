// Robust JSON extraction for model replies that wrap the payload in reasoning blocks, prose or fences.
//
// Ported from lonelyman0108/kioku @ 4634f1a4607486d86089f41a53b243180bee4d25 (Apache-2.0):
//   - apps/server/src/extraction/llmJson.ts (scanFirstJsonObject, extractLlmJsonObject)
//   - apps/server/src/models/compatibilityCache.ts (LEADING_THINK_BLOCK_RE, stripThinkTags)
//
// See NOTICE at the repository root.
package llm

import (
	"encoding/json"
	"regexp"
	"strings"
)

var (
	leadingThinkBlockRE = regexp.MustCompile(`(?is)^\s*(?:<think\b[^>]*>.*?</think>\s*)+`)
	unclosedThinkRE     = regexp.MustCompile(`(?i)^\s*<think\b`)
	codeFenceOpenRE     = regexp.MustCompile("(?im)^ {0,3}```(?:json)?[ \\t]*$")
)

const maxJSONScanAttempts = 64

// StripThinkTags removes reasoning blocks that gateways prepend before the answer without touching
// literal text inside the JSON body. A reply that is still inside an unclosed <think> (truncated
// reasoning) carries no answer, so it collapses to "".
func StripThinkTags(text string) string {
	out := strings.TrimSpace(leadingThinkBlockRE.ReplaceAllString(text, ""))
	if unclosedThinkRE.MatchString(out) && !strings.Contains(strings.ToLower(out), "</think>") {
		return ""
	}
	return out
}

// ScanFirstJSONObject returns the first balanced, valid JSON object in text. A string-literal state
// machine skips braces inside quoted values, and invalid balanced spans (e.g. "{{template}}" in a
// preamble) are skipped so scanning continues after them.
func ScanFirstJSONObject(text string) ([]byte, bool) {
	pos := 0
	for attempts := 0; pos < len(text) && attempts < maxJSONScanAttempts; attempts++ {
		rel := strings.IndexByte(text[pos:], '{')
		if rel < 0 {
			return nil, false
		}
		start := pos + rel
		depth := 0
		inString, escaped := false, false
		end := -1
		// Structural characters are ASCII, so byte-wise scanning is safe on UTF-8 input.
		for i := start; i < len(text); i++ {
			ch := text[i]
			if inString {
				switch {
				case escaped:
					escaped = false
				case ch == '\\':
					escaped = true
				case ch == '"':
					inString = false
				}
				continue
			}
			switch ch {
			case '"':
				inString = true
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 {
					end = i
				}
			}
			if end >= 0 {
				break
			}
		}
		if end < 0 {
			pos = start + 1
			continue
		}
		candidate := []byte(text[start : end+1])
		if json.Valid(candidate) {
			return candidate, true
		}
		pos = start + 1
	}
	return nil, false
}

// ExtractLLMJSONObject strips leading reasoning, then tries a direct object, fenced code blocks,
// and finally a full-text scan.
func ExtractLLMJSONObject(raw string) ([]byte, bool) {
	normalized := strings.ReplaceAll(StripThinkTags(raw), "\r\n", "\n")
	trimmed := strings.TrimSpace(normalized)
	if strings.HasPrefix(trimmed, "{") {
		if obj, ok := ScanFirstJSONObject(trimmed); ok {
			return obj, true
		}
	}
	for _, loc := range codeFenceOpenRE.FindAllStringIndex(normalized, -1) {
		if obj, ok := ScanFirstJSONObject(normalized[loc[1]:]); ok {
			return obj, true
		}
	}
	return ScanFirstJSONObject(normalized)
}
