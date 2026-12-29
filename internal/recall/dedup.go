package recall

import (
	"regexp"
	"strings"

	"github.com/Zker67/pro-memory/internal/store"
)

// Token overlap alone ignores short numbers and reversals such as "do not".
// Compare these separately before suppressing a near-duplicate.
var qualifiers = regexp.MustCompile(`(?i)[0-9]+(?:[.:][0-9]+)*|\b(?:never|not|without|disable[ds]?|false|off|no|must|only)\b|禁止|不得|不要|不能|不再|关闭|禁用|必须|仅限`)

type fingerprint struct {
	text, qualifiers string
	tokens           map[string]bool
}

func describe(text string) fingerprint {
	text = strings.TrimSpace(text)
	return fingerprint{text, qualifierKey(text), store.DedupTokens(text)}
}

func qualifierKey(text string) string {
	return strings.Join(qualifiers.FindAllString(text, -1), " ")
}

func tokenizeStaticLines(staticContext string) []fingerprint {
	var out []fingerprint
	for _, line := range strings.Split(staticContext, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		out = append(out, describe(line))
	}
	return out
}

func isCoveredByStaticContext(staticContext string, staticLines []fingerprint, content string) bool {
	if strings.TrimSpace(staticContext) == "" || strings.TrimSpace(content) == "" {
		return false
	}
	text := strings.TrimSpace(content)
	conditions := qualifierKey(text)
	var tokens map[string]bool
	for _, line := range staticLines {
		if line.qualifiers != conditions {
			continue
		}
		if strings.Contains(line.text, text) {
			return true
		}
		if len(line.tokens) < 3 {
			continue
		}
		// Most numbered or negated cards have no compatible static line.
		if tokens == nil {
			tokens = store.DedupTokens(text)
		}
		if len(tokens) < 4 {
			continue
		}
		matched := 0
		for tok := range tokens {
			if line.tokens[tok] {
				matched++
			}
		}
		if float64(matched)/float64(len(tokens)) >= 0.85 {
			return true
		}
	}
	return false
}

// Deduplicate before taking the selection limit so the next distinct verified
// card can still occupy a slot. Never merge independent sources or categories.
type cardSet []cardFingerprint
type cardFingerprint struct {
	scope, project, category string
	fp                       fingerprint
}

func (seen *cardSet) accept(f store.Fact) bool {
	fp := describe(f.Content)
	for _, v := range *seen {
		if v.scope != f.Scope || v.project != f.ProjectKey || v.category != f.Category || v.fp.qualifiers != fp.qualifiers {
			continue
		}
		if v.fp.text == fp.text || store.IsNearDuplicate(fp.tokens, v.fp.tokens) {
			return false
		}
	}
	*seen = append(*seen, cardFingerprint{f.Scope, f.ProjectKey, f.Category, fp})
	return true
}
