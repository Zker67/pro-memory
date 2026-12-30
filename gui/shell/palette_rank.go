package shell

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui/command"
)

// rankPalette filters local commands and projects only. Each term may match
// either the title or an alias. Keep the caller's order for equal scores.
func rankPalette(items []command.Item, query string) []command.Item {
	terms := strings.Fields(strings.ToLower(query))
	if len(terms) == 0 {
		return slices.Clone(items)
	}
	type match struct{ index, score int }
	hits := make([]match, 0, len(items))
	phrase := strings.Join(terms, " ")
nextItem:
	for i, item := range items {
		title, aliases := paletteField(item.Title), paletteField(item.Keywords)
		score := 0
		for _, term := range terms {
			// Match quality takes precedence, then the visible title.
			t, a := title.quality(term), aliases.quality(term)
			if t == 0 && a == 0 {
				continue nextItem
			}
			score += max(2*t+1, 2*a)
		}
		if len(terms) > 1 && (title.folded == phrase || aliases.folded == phrase) {
			// An exact phrase outranks the same words in scattered fields.
			score = 2 * paletteExact * len(terms)
			if title.folded == phrase {
				score += len(terms)
			}
		}
		hits = append(hits, match{i, score})
	}
	slices.SortStableFunc(hits, func(a, b match) int { return cmp.Compare(b.score, a.score) })
	out := make([]command.Item, len(hits))
	for i, hit := range hits {
		out[i] = items[hit.index]
	}
	return out
}

type paletteText struct {
	original, folded string
}

const (
	paletteSubsequence = iota + 1
	paletteSubstring
	paletteWordStart
	paletteExact
)

func paletteField(value string) paletteText {
	value = strings.Join(strings.Fields(value), " ")
	return paletteText{value, strings.ToLower(value)}
}

func (field paletteText) quality(term string) int {
	if field.folded == term {
		return paletteExact
	}
	if strings.HasPrefix(field.folded, term) {
		return paletteWordStart
	}
	if strings.Contains(field.folded, term) {
		var prev rune
		rest := field.folded
		for _, r := range field.original {
			if (!unicode.IsLetter(prev) && !unicode.IsDigit(prev) || unicode.IsLower(prev) && unicode.IsUpper(r)) &&
				strings.HasPrefix(rest, term) {
				return paletteWordStart
			}
			_, n := utf8.DecodeRuneInString(rest)
			rest = rest[n:]
			prev = r
		}
		return paletteSubstring
	}
	// Abbreviations such as 原忆 can match 原生记忆 in reading order.
	rest := field.folded
	for _, r := range term {
		_, suffix, ok := strings.Cut(rest, string(r))
		if !ok {
			return 0
		}
		rest = suffix
	}
	return paletteSubsequence
}
