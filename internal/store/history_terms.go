package store

import (
	"strings"
	"unicode/utf8"
)

// A pair uses an impossible first rune. Include punctuation, whitespace and
// non-BMP code points, and fold exactly the same ASCII bytes as historymatch.
const historyNoRune = utf8.MaxRune + 1

func historyRune(r rune) uint32 {
	if 'A' <= r && r <= 'Z' {
		r += 'a' - 'A'
	}
	return uint32(r)
}

// A collision can only add a candidate. The reader always verifies the body
// with the original matcher. Changing this encoding requires an index rebuild.
func historyGram(a, b, c uint32) uint32 {
	return a*0x9e3779b1 ^ b*0x85ebca77 ^ c*0xc2b2ae3d
}

// Each gram is one safe bareword under FTS5's ascii tokenizer. No part of the
// user's query is ever interpreted as MATCH syntax.
func writeHistoryGram(out *strings.Builder, g uint32) {
	const alphabet = "abcdefghijklmnopqrstuvwxyz234567"
	token := [7]byte{
		alphabet[g>>30], alphabet[g>>25&31], alphabet[g>>20&31],
		alphabet[g>>15&31], alphabet[g>>10&31], alphabet[g>>5&31], alphabet[g&31],
	}
	out.Write(token[:])
}

func historyTokens(text string) string {
	var out strings.Builder
	out.Grow(min(len(text)*6, 64<<10))
	// detail=none only needs presence in this row. Bound the scratch space
	// even for long logs. Eviction just lets FTS5 see a repeated term.
	var recent [512]uint32
	emit := func(g uint32) {
		slot := &recent[g>>23]
		if g != 0 && *slot == g {
			return
		}
		*slot = g
		if out.Len() > 0 {
			out.WriteByte(' ')
		}
		writeHistoryGram(&out, g)
	}
	a, b := uint32(historyNoRune), uint32(historyNoRune)
	for _, r := range text {
		c := historyRune(r)
		if b != historyNoRune {
			emit(historyGram(historyNoRune, b, c))
			if a != historyNoRune {
				emit(historyGram(a, b, c))
			}
		}
		a, b = b, c
	}
	return out.String()
}

const maxHistoryPredicates = 96

// Each OR branch needs at least one indexed condition. Dropping a condition
// inside an AND branch is safe, dropping an entire OR branch is not. An empty
// expression asks the caller to fall back to the full authorized selection.
func historyExpression(groups [][]string) string {
	if len(groups) == 0 || len(groups) > maxHistoryPredicates {
		return ""
	}
	limit := maxHistoryPredicates / len(groups)
	var out strings.Builder
	for i, group := range groups {
		if i > 0 {
			out.WriteString(" OR ")
		}
		out.WriteByte('(')
		seen := make(map[uint32]bool)
		for j, word := range group {
			if len(seen) == limit {
				break
			}
			// Reserve space for later terms in a long multi-word query.
			budget := max(1, (limit-len(seen))/(len(group)-j))
			rs := []rune(word)
			if len(rs) < 2 {
				continue
			}
			width := min(3, len(rs))
			for n := width; n <= len(rs); n++ {
				a := uint32(historyNoRune)
				if width == 3 {
					a = historyRune(rs[n-3])
				}
				g := historyGram(a, historyRune(rs[n-2]), historyRune(rs[n-1]))
				if seen[g] {
					continue
				}
				if len(seen) > 0 {
					out.WriteString(" AND ")
				}
				writeHistoryGram(&out, g)
				seen[g] = true
				budget--
				if budget == 0 {
					break
				}
			}
		}
		if len(seen) == 0 {
			return ""
		}
		out.WriteByte(')')
	}
	return out.String()
}
