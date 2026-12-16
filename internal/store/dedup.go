package store

import (
	"strings"
	"unicode"
)

// NearDuplicateJaccard is the token-set similarity at which two facts are treated as paraphrases.
const NearDuplicateJaccard = 0.72

// DedupTokens builds a lowercase token set (ASCII words >= 3 chars plus overlapping CJK bigrams)
// used for paraphrase detection across recall, static-context dedup, and hygiene checks.
func DedupTokens(s string) map[string]bool {
	tokens := make(map[string]bool)
	var asciiBuf strings.Builder
	var cjkRunes []rune

	flushASCII := func() {
		if asciiBuf.Len() >= 3 {
			tokens[asciiBuf.String()] = true
		}
		asciiBuf.Reset()
	}
	flushCJK := func() {
		if len(cjkRunes) >= 2 {
			for i := 0; i < len(cjkRunes)-1; i++ {
				tokens[string(cjkRunes[i:i+2])] = true
			}
		}
		cjkRunes = cjkRunes[:0]
	}

	for _, r := range strings.ToLower(s) {
		switch {
		case r <= unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			flushCJK()
			asciiBuf.WriteRune(r)
		case unicode.Is(unicode.Han, r):
			flushASCII()
			cjkRunes = append(cjkRunes, r)
		default:
			flushASCII()
			flushCJK()
		}
	}
	flushASCII()
	flushCJK()
	return tokens
}

// JaccardSimilarity returns |a∩b| / |a∪b| (0 when both are empty).
func JaccardSimilarity(a, b map[string]bool) float64 {
	if len(a) == 0 && len(b) == 0 {
		return 0
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	inter := 0
	for tok := range a {
		if b[tok] {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	return float64(inter) / float64(union)
}

// IsNearDuplicate reports whether two token sets are paraphrases of each other.
// Very short texts (< 3 tokens) are never treated as near-duplicates to avoid false merges.
func IsNearDuplicate(a, b map[string]bool) bool {
	return len(a) >= 3 && len(b) >= 3 && JaccardSimilarity(a, b) >= NearDuplicateJaccard
}
