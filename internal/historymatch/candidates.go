package historymatch

import (
	"slices"
	"strings"
)

// Exact disables both query expansion and matching across turns.
func (m *Matcher) Exact() bool { return m.exact }

// Question reports an explicit natural-language question or lookup request.
// Contextual fillers alone never enable adjacent-turn expansion.
func (m *Matcher) Question() bool { return m.question }

// Relaxed is an optional second pass for explicit questions with too few hits.
// Its candidates still need Match to check proximity and negation in the text.
func (m *Matcher) Relaxed() *Matcher { return m.relaxed }

// Words exposes the original search concepts for ranking, including negation.
// It does not change which turns qualify as evidence.
func (m *Matcher) Words() []string {
	if m.negative != "" {
		return append([]string{m.negative}, m.concepts()...)
	}
	return m.concepts()
}

func (m *Matcher) concepts() []string {
	switch {
	case len(m.parts) != 0:
		return values(m.parts[0])
	case len(m.phrases) != 0:
		return values(m.phrases)
	case len(m.keywords) != 0:
		return values(m.keywords)
	default:
		return []string{m.literal.value}
	}
}

func values(group []term) []string {
	out := make([]string, 0, len(group))
	for _, t := range group {
		if !slices.Contains(out, t.value) {
			out = append(out, t.value)
		}
	}
	return out
}

// Candidates returns OR groups of required literal substrings for this pass.
// The index may broaden or skip unsupported terms, but must not reject an
// entire group because one term is too short. Always verify with Match.
func (m *Matcher) Candidates() [][]string {
	var out [][]string
	add := func(group []term) {
		if len(group) == 0 {
			return
		}
		words := values(group)
		for _, prev := range out {
			if implies(words, prev) {
				return
			}
		}
		// A literal query already contains its individual keywords. Likewise
		// a complete Chinese phrase contains all its two/three-rune splits.
		out = slices.DeleteFunc(out, func(prev []string) bool { return implies(prev, words) })
		out = append(out, words)
	}
	add([]term{m.literal})
	add(m.keywords)
	add(m.phrases)
	for _, group := range m.parts {
		add(group)
	}
	return out
}

func implies(have, need []string) bool {
	for _, s := range need {
		if !slices.ContainsFunc(have, func(v string) bool { return strings.Contains(v, s) }) {
			return false
		}
	}
	return true
}
