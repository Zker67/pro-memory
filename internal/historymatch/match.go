// Package historymatch ranks individual visible titles or turns. It never
// joins a question in one message to a keyword in a different message.
package historymatch

import (
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxTerms     = 16
	maxQuery     = 256
	snippetRunes = 120
)

// Matcher is immutable and can be reused for an entire result set.
type Matcher struct {
	literal  term
	keywords []term
	phrases  []term
	parts    [][]term
	exact    bool
	word     bool
	short    bool
	shortHan bool
	question bool
	relaxed  *Matcher
	negative string
}

func New(query string, exact bool) (*Matcher, error) {
	query = strings.TrimSpace(query)
	if query == "" || !utf8.ValidString(query) || strings.IndexByte(query, 0) >= 0 {
		return nil, errors.New("历史搜索需要非空的有效关键词")
	}
	if utf8.RuneCountInString(query) > maxQuery {
		return nil, errors.New("历史搜索最多支持 256 个字符")
	}
	m := &Matcher{literal: compile(query), exact: exact}
	if exact {
		return m, nil
	}
	fields := strings.Fields(query)
	if len(fields) > maxTerms {
		return nil, errors.New("历史搜索最多支持 16 个关键词，请缩短查询或使用精确模式")
	}
	if len(fields) > 1 {
		m.keywords = terms(fields)
	}
	m.phrases, m.parts, m.question = chineseQuestion(query)
	m.word = m.isPlainWord()
	m.short = m.word && utf8.RuneCountInString(query) <= 4
	m.shortHan = m.short && hanOnly(m.literal.value)
	m.relaxed = m.relaxQuestion()
	return m, nil
}

func terms(fields []string) []term {
	var out []term
	for _, f := range fields {
		t := compile(f)
		if !slices.ContainsFunc(out, func(prior term) bool { return prior.value == t.value }) {
			out = append(out, t)
		}
	}
	return out
}

// ShortTerm identifies a terse query for which conversational context
// outweighs raw repetition. Longer identifiers retain normal session ranking.
func (m *Matcher) ShortTerm() bool { return m.short }

// PlainWord also covers longer technical words, but not filenames, exact
// quotations, or natural-language expansions.
func (m *Matcher) PlainWord() bool { return m.word }

// TopicHit separates a literal substring from evidence that the turn is
// about this term. Han phrases need no intervening spaces. ASCII terms earn
// both boundary bonuses only as independent identifiers, not e.g. SQLiteDB.
func (m *Matcher) TopicHit(score int) bool {
	return m.word && score > 0 && (m.shortHan || score >= 900+120)
}

func (m *Matcher) isPlainWord() bool {
	if m.exact || m.question || len(m.keywords) > 0 || len(m.phrases) > 0 {
		return false
	}
	s := m.literal.value
	n := utf8.RuneCountInString(s)
	if n < 2 || n > 16 {
		return false
	}
	letters := false
	for _, r := range s {
		if unicode.IsLetter(r) {
			letters = true
		} else if !unicode.IsDigit(r) {
			return false
		}
	}
	return n <= 3 || len(s) == n && (n <= 4 || letters)
}

// Match returns the score and a byte offset in the original text, or (0,-1).
// Keep score bands disjoint so weaker matches never displace a literal phrase.
func (m *Matcher) Match(text string) (int, int) {
	if i := m.literal.index(text); i >= 0 {
		if len(text) == len(m.literal.value) {
			return 1200, i
		}
		score := 900 + 40*len(m.literal.value)/len(text)
		bonus := m.boundaries(text, i)
		// A longer identifier can precede a standalone token (FastAPI ... API).
		// Exact search retains the first literal occurrence, including substrings.
		if bonus < 120 && m.word {
			for pos := i + 1; pos < len(text) && bonus < 120; pos++ {
				next := m.literal.index(text[pos:])
				if next < 0 {
					break
				}
				pos += next
				if b := m.boundaries(text, pos); b > bonus {
					bonus, i = b, pos
				}
			}
		}
		return score + bonus, i
	}
	if w := m.matchAll(text, m.keywords, -1); w.start >= 0 {
		return 600 + max(0, 150-2*w.gap) + w.bonus(text), w.start
	}
	if w := m.matchAll(text, m.phrases, 300); w.start >= 0 {
		return 300 + max(0, 100-w.gap)*2 + w.bonus(text), w.start
	}
	best, offset := 0, -1
	for _, parts := range m.parts {
		if w := m.matchAll(text, parts, 90); w.start >= 0 {
			if rank := 100 + max(0, 30-w.gap)*3 + w.bonus(text); rank > best {
				best, offset = rank, w.start
			}
		}
	}
	return best, offset
}

func (m *Matcher) boundaries(text string, start int) int {
	t := m.literal
	end := start + len(t.value)
	if m.shortHan {
		// Keep embedded Han compounds searchable. A quoted term or a
		// standalone label is a stronger anchor than part of a long word.
		bonus := 120
		if r, _ := utf8.DecodeLastRuneInString(text[:start]); unicode.Is(unicode.Han, r) {
			bonus -= 16
		}
		if r, _ := utf8.DecodeRuneInString(text[end:]); unicode.Is(unicode.Han, r) {
			bonus -= 16
		}
		return bonus
	}
	bonus := 0
	if start == 0 || !ident(t.value[0]) || !ident(text[start-1]) {
		bonus += 60
	}
	// A sentence-final dot does not extend a short identifier. Preserve
	// the lower score for suffixes such as SDK.json.
	if end == len(text) || !ident(text[end-1]) || !ident(text[end]) ||
		m.word && text[end] == '.' && (end+1 == len(text) || !ident(text[end+1])) {
		bonus += 60
	}
	return bonus
}

func ident(c byte) bool {
	return 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '_' || c == '-' || c == '.'
}

// Avoid lowercasing entire transcripts. Mirror SQLite's ASCII case folding
// while preserving byte offsets for all other scripts.
type term struct {
	value  string
	prefix []int
	skip   *[256]uint16
}

func lower(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

func compile(s string) term {
	if !strings.ContainsFunc(s, func(r rune) bool { return 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' }) {
		return term{value: s}
	}
	// An input like "aaaa...ab" against a repeated log must not recheck its
	// entire prefix for each byte. Build the KMP failure table once per query.
	b := []byte(s)
	prefix := make([]int, len(b))
	for i := range b {
		b[i] = lower(b[i])
		if i == 0 {
			continue
		}
		n := prefix[i-1]
		for n > 0 && b[i] != b[n] {
			n = prefix[n-1]
		}
		if b[i] == b[n] {
			n++
		}
		prefix[i] = n
	}
	t := term{value: string(b), prefix: prefix}
	// Skip full stretches of a transcript that cannot contain this ASCII
	// identifier. A bounded comparison budget keeps the KMP worst case.
	if len(b) >= 3 && len(b) <= 65535 {
		t.skip = new([256]uint16)
		for i := range t.skip {
			t.skip[i] = uint16(len(b))
		}
		for i, c := range b[:len(b)-1] {
			d := uint16(len(b) - 1 - i)
			t.skip[c] = d
			if c >= 'a' && c <= 'z' {
				t.skip[c-32] = d
			}
		}
	}
	return t
}

func (t term) index(s string) int {
	if t.prefix == nil {
		return strings.Index(s, t.value)
	}
	start := 0
	if t.skip != nil && len(s) > 64 {
		last := len(t.value) - 1
		budget := len(s) / 2
		for start+last < len(s) && budget > 0 {
			c := s[start+last]
			if lower(c) == t.value[last] {
				i := 0
				for i < last && lower(s[start+i]) == t.value[i] {
					i++
				}
				if i == last {
					return start
				}
				budget -= i + 1
			}
			start += int(t.skip[c])
		}
		if start+last >= len(s) {
			return -1
		}
	}
	n := 0
	for i := start; i < len(s); i++ {
		c := lower(s[i])
		for n > 0 && c != t.value[n] {
			n = t.prefix[n-1]
		}
		if c == t.value[n] {
			n++
		}
		if n == len(t.value) {
			return i + 1 - n
		}
	}
	return -1
}

type window struct {
	start, end, gap, width int
	ordered                bool
}

// Keep this below 100 so the four match bands never overlap. A terse,
// ordered request is usually better evidence than a passing mention in a log.
func (w window) bonus(text string) int {
	score := 55 * min(w.width, len(text)) / len(text)
	if w.ordered {
		score += 15
	}
	return score
}

// Find a compact group of occurrences so a repeated early word in a banner
// does not steal the excerpt. Bound the work on logs full of repeated tokens.
func (m *Matcher) matchAll(text string, terms []term, maxGapBytes int) window {
	best := window{start: -1}
	if len(terms) == 0 {
		return best
	}
	var at [maxTerms]int
	width, characters := 0, 0
	for i, t := range terms {
		at[i] = t.index(text)
		if at[i] < 0 {
			return best
		}
		width += len(t.value)
		characters += utf8.RuneCountInString(t.value)
	}
	best.gap = len(text) + 1
	for range 48 {
		first, end := 0, 0
		ordered := true
		for i, t := range terms {
			if at[i] < at[first] {
				first = i
			}
			end = max(end, at[i]+len(t.value))
			if i > 0 && at[i] < at[i-1] {
				ordered = false
			}
		}
		// Count characters only inside a bounded window, and never scan a
		// long gap between unrelated terms repeatedly.
		d := end - at[first] - width
		if maxGapBytes < 0 || d <= maxGapBytes {
			if d <= 400 {
				d = max(0, utf8.RuneCountInString(text[at[first]:end])-characters)
			}
			w := window{at[first], end, d, width, ordered}
			if (d < best.gap || d == best.gap && ordered && !best.ordered) && m.accepts(text, w) {
				best = w
			}
		}
		if best.gap <= len(terms)-1 {
			break
		}
		next := at[first] + len(terms[first].value)
		// The right edge can only move forward. Earlier occurrences
		// cannot reach the proximity band and must not exhaust the 48
		// windows before a compact late hit. Unbounded keyword searches
		// already retained a distant match above as a fallback.
		reach := maxGapBytes
		if reach < 0 {
			reach = 400
		}
		next = max(next, end-width-reach)
		j := terms[first].index(text[next:])
		if j < 0 {
			break
		}
		at[first] = next + j
	}
	return best
}

// Snippet returns one line with at most 120 runes. Decode only the area
// around the hit, including when it lies late in a very long message.
func (m *Matcher) Snippet(text string, start int) string {
	start = min(max(0, start), len(text))
	for start > 0 && start < len(text) && !utf8.RuneStart(text[start]) {
		start--
	}
	before := min(42, max(0, snippetRunes-2-utf8.RuneCountInString(m.literal.value)))
	for ; before > 0 && start > 0; before-- {
		_, n := utf8.DecodeLastRuneInString(text[:start])
		start -= n
	}
	var out strings.Builder
	out.Grow(min(len(text), 3*snippetRunes))
	left := snippetRunes - 1
	if start > 0 {
		out.WriteRune('…')
		left--
	}
	space := false
	for _, r := range text[start:] {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			space = out.Len() > 0
			continue
		}
		if left == 0 || left == 1 && space {
			out.WriteRune('…')
			break
		}
		if space {
			out.WriteByte(' ')
			space = false
			left--
		}
		out.WriteRune(r)
		left--
	}
	return out.String()
}
