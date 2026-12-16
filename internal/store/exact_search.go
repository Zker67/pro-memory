// Exact literal search with centered snippets.
//
// Ported from lonelyman0108/kioku @ 4634f1a4607486d86089f41a53b243180bee4d25 (Apache-2.0):
// apps/server/src/recall/exactSearch.ts (isExactQueryTooShort, shouldHintHybridFallback, cropAroundMatch,
// extractExactSnippet, exactSearchEntries) and apps/server/src/db/paging.ts (escapeLike).
// See NOTICE at the repository root.
package store

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	DefaultExactSearchLimit  = 10
	MaxExactSearchLimit      = 50
	MaxExactSearchOffset     = 5000
	ExactSnippetMaxRunes     = 180
	exactHybridHintMinRunes  = 12
	exactSnippetMinCapRunes  = 20
	exactSearchEllipsis      = "…"
	exactSearchLikeEscapeSQL = `ESCAPE '\'`
)

var (
	ErrExactQueryEmpty    = errors.New("exact query cannot be empty")
	ErrExactQueryTooShort = errors.New("exact query must be at least 2 characters for pure ASCII input")
)

// ExactSearchOptions scopes a literal search. ProjectKeys limits project-scoped facts; AllProjects
// lifts that limit (callers apply realm boundaries before choosing it).
type ExactSearchOptions struct {
	Query         string
	ProjectKeys   []string
	IncludeGlobal bool
	AllProjects   bool
	Limit         int
	Offset        int
}

type ExactHit struct {
	Fact    Fact   `json:"fact"`
	Snippet string `json:"snippet"`
}

type ExactSearchResult struct {
	Total  int        `json:"total"`
	Offset int        `json:"offset"`
	Hits   []ExactHit `json:"hits"`
}

// EscapeLike escapes LIKE wildcards so the query is matched literally (use with ESCAPE '\').
func EscapeLike(q string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(q)
}

func isPureASCII(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] > 0x7f {
			return false
		}
	}
	return true
}

// IsExactQueryTooShort rejects single-character ASCII queries (too broad, degrade into table scans);
// a single CJK character is still allowed.
func IsExactQueryTooShort(trimmed string) bool {
	return len(trimmed) > 0 && len(trimmed) < 2 && isPureASCII(trimmed)
}

// ShouldHintHybridFallback reports whether a zero-hit exact query looks like natural language,
// in which case the default hybrid search is the better tool.
func ShouldHintHybridFallback(trimmed string) bool {
	return strings.IndexFunc(trimmed, unicode.IsSpace) >= 0 || utf8.RuneCountInString(trimmed) >= exactHybridHintMinRunes
}

// oneLine drops control characters and folds whitespace runs into single spaces.
func oneLine(text string) string {
	clean := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && !unicode.IsSpace(r) {
			return -1
		}
		return r
	}, text)
	return strings.Join(strings.Fields(clean), " ")
}

func cropAroundMatch(text, query string, maxRunes int) string {
	clean := oneLine(text)
	needle := oneLine(query)
	if clean == "" || needle == "" {
		return ""
	}
	lowerClean := strings.ToLower(clean)
	rawIdx := strings.Index(lowerClean, strings.ToLower(needle))
	if rawIdx < 0 {
		return ""
	}
	chars := []rune(clean)
	capRunes := maxRunes
	if capRunes < exactSnippetMinCapRunes {
		capRunes = exactSnippetMinCapRunes
	}
	if len(chars) <= capRunes {
		return clean
	}
	matchIdx := utf8.RuneCountInString(lowerClean[:rawIdx])
	if matchIdx > len(chars)-1 {
		matchIdx = len(chars) - 1
	}
	needleLen := utf8.RuneCountInString(needle)
	before := (capRunes - needleLen) / 2
	if before < 0 {
		before = 0
	}
	start := matchIdx - before
	if start < 0 {
		start = 0
	}
	end := start + capRunes
	if end > len(chars) {
		end = len(chars)
	}
	if end == len(chars) {
		start = len(chars) - capRunes
		if start < 0 {
			start = 0
		}
	}
	hasLeading := start > 0
	hasTrailing := end < len(chars)
	if hasLeading {
		start++
	}
	if hasTrailing {
		end--
	}
	if matchIdx < start {
		shift := start - matchIdx
		start = matchIdx
		end -= shift
		if end < start+1 {
			end = start + 1
		}
	}
	slice := strings.TrimSpace(string(chars[start:end]))
	if hasLeading {
		slice = exactSearchEllipsis + slice
	}
	if hasTrailing {
		slice += exactSearchEllipsis
	}
	return slice
}

func extractSnippetFromField(field, query string, maxRunes int) string {
	if field == "" {
		return ""
	}
	lowerQuery := strings.ToLower(query)
	if !strings.ContainsAny(query, "\r\n") {
		for _, line := range strings.Split(strings.ReplaceAll(field, "\r\n", "\n"), "\n") {
			if strings.Contains(strings.ToLower(line), lowerQuery) {
				if snippet := cropAroundMatch(line, query, maxRunes); snippet != "" {
					return snippet
				}
			}
		}
	}
	if strings.Contains(strings.ToLower(field), lowerQuery) {
		return cropAroundMatch(field, query, maxRunes)
	}
	return ""
}

// ExtractExactSnippet returns a one-line excerpt centered on the query, preferring content over tags.
func ExtractExactSnippet(f Fact, rawQuery string, maxRunes int) string {
	query := strings.TrimSpace(rawQuery)
	if query == "" {
		return ""
	}
	if maxRunes <= 0 {
		maxRunes = ExactSnippetMaxRunes
	}
	for _, field := range []string{f.Content, f.Tags, f.ID} {
		if snippet := extractSnippetFromField(field, query, maxRunes); snippet != "" {
			return snippet
		}
	}
	return ""
}

// ExactSearch matches the literal query against id, tags and content of active facts, bypassing
// tokenization and score gating. Ranking: exact id > id/tags substring > content, then newest first.
func (s *Store) ExactSearch(ctx context.Context, opts ExactSearchOptions) (ExactSearchResult, error) {
	query := strings.TrimSpace(opts.Query)
	if query == "" {
		return ExactSearchResult{}, ErrExactQueryEmpty
	}
	if IsExactQueryTooShort(query) {
		return ExactSearchResult{}, ErrExactQueryTooShort
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = DefaultExactSearchLimit
	}
	if limit > MaxExactSearchLimit {
		limit = MaxExactSearchLimit
	}
	offset := opts.Offset
	if offset < 0 {
		offset = 0
	}
	if offset > MaxExactSearchOffset {
		offset = MaxExactSearchOffset
	}

	var scopeClause string
	var scopeArgs []any
	if opts.AllProjects {
		scopeClause = "scope = 'project'"
		if opts.IncludeGlobal {
			scopeClause = "1 = 1"
		}
	} else {
		scopeClause, scopeArgs = buildProjectScopeClause("", dedupeNonEmptyStrings(opts.ProjectKeys), opts.IncludeGlobal)
		if scopeClause == "" {
			return ExactSearchResult{Offset: offset}, nil
		}
	}

	pattern := "%" + EscapeLike(query) + "%"
	match := `(id LIKE ? ` + exactSearchLikeEscapeSQL + ` OR tags LIKE ? ` + exactSearchLikeEscapeSQL + ` OR content LIKE ? ` + exactSearchLikeEscapeSQL + `)`
	where := `status = ? AND (` + scopeClause + `) AND ` + match
	whereArgs := append([]any{StatusActive}, scopeArgs...)
	whereArgs = append(whereArgs, pattern, pattern, pattern)

	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM facts WHERE `+where, whereArgs...).Scan(&total); err != nil {
		return ExactSearchResult{}, err
	}
	res := ExactSearchResult{Total: total, Offset: offset}
	if total == 0 || offset >= total {
		return res, nil
	}

	args := append([]any{}, whereArgs...)
	args = append(args, query, pattern, pattern, limit, offset)
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+factColumns+`
		FROM facts
		WHERE `+where+`
		ORDER BY CASE
			WHEN lower(id) = lower(?) THEN 0
			WHEN id LIKE ? `+exactSearchLikeEscapeSQL+` OR tags LIKE ? `+exactSearchLikeEscapeSQL+` THEN 1
			ELSE 2
		END ASC, updated_at DESC, id DESC
		LIMIT ? OFFSET ?
	`, args...)
	if err != nil {
		return ExactSearchResult{}, err
	}
	defer rows.Close()
	facts, err := scanFacts(rows)
	if err != nil {
		return ExactSearchResult{}, err
	}
	for _, f := range facts {
		res.Hits = append(res.Hits, ExactHit{Fact: f, Snippet: ExtractExactSnippet(f, query, ExactSnippetMaxRunes)})
	}
	return res, nil
}
