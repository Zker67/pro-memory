// Package nativememory reads one explicitly granted source on demand.
// It never expands session grants, follows transcript links or imports facts.
package nativememory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"runtime"
	"strings"
	"unicode/utf8"
)

type Grant struct {
	WriteEpoch string `json:"-"`
	Writable   bool   `json:"writable,omitempty"`
	ID         string `json:"id"`
	Agent      string `json:"agent"`
	Path       string `json:"path"`
	ProjectKey string `json:"project_key"`
}

type Query struct {
	AnchorRef  string `json:"-"`
	Kind       string `json:"kind,omitempty"`
	Sort       string `json:"sort,omitempty"`
	Days       int    `json:"days,omitempty"`
	ScanOffset int    `json:"scan_offset,omitempty"`
	Query      string `json:"query"`
	Limit      int    `json:"limit"`
	Offset     int    `json:"offset"`
}

// Gap identifies a partial source without exposing a path or any content.
type Gap struct {
	Agent          string `json:"agent"`
	Grant          string `json:"grant"`
	NextScanOffset int    `json:"next_scan_offset,omitempty"`
	Unavailable    bool   `json:"unavailable,omitempty"`
	Skipped        int    `json:"skipped,omitempty"`
}

type Page struct {
	DiscoveryIncomplete bool           `json:"discovery_incomplete,omitempty"`
	StartOffset         int            `json:"-"`
	Revision            string         `json:"revision,omitempty"`
	Counts              map[string]int `json:"counts,omitempty"`
	AgentCounts         map[string]int `json:"agent_counts,omitempty"`
	CodexStatus         string         `json:"codex_status,omitempty"`
	GrokStatus          string         `json:"grok_status,omitempty"`
	NativeGaps          []Gap          `json:"native_gaps,omitempty"`
	NextScanOffset      int            `json:"next_scan_offset,omitempty"`
	Unavailable         int            `json:"unavailable,omitempty"`
	Skipped             int            `json:"skipped,omitempty"`
	Items               []Item         `json:"items"`
	Total               int            `json:"total"`
	NextOffset          int            `json:"next_offset,omitempty"`
}

type Item struct {
	placeholder  bool // A generated label must not create a search hit.
	HasMemory    bool `json:"has_memory,omitempty"`
	MemoryOffset int  `json:"memory_offset,omitempty"`
	summaryBytes int  // Size before redaction, used only to find the trusted synthetic boundary.
	sectionHits  *sectionHits
	threadKey    string // Only on an exact native read, never serialized.
	Reference    string `json:"reference,omitempty"`
	CanEdit      bool   `json:"can_edit,omitempty"`
	Editable     bool   `json:"editable,omitempty"`
	dedupe       string
	Grant        string `json:"grant,omitempty"`
	Snippet      string `json:"snippet,omitempty"`
	CharOffset   int    `json:"char_offset,omitempty"`
	Ref          string `json:"ref"`
	Agent        string `json:"agent"`
	Kind         string `json:"kind"`
	Title        string `json:"title"`
	ProjectKey   string `json:"project_key"`
	Version      string `json:"version,omitempty"`
	UpdatedAt    int64  `json:"updated_at"`
}

// DedupeKey is local to the aggregator. Unlike a grant-bound Ref, it
// identifies the same file in overlapping single-file and directory grants.
// It is never serialized or accepted as authorization to read a document.
func (item Item) DedupeKey() string { return item.dedupe }

func (g Grant) localKey(path, thread string) string {
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	// Two clients can share the same file (for example GEMINI.md). Keep
	// their separate grants but show a physical document once in a mixed list.
	sum := sha256.Sum256([]byte(path + "\x00" + thread))
	return hex.EncodeToString(sum[:])
}

type Detail struct {
	Item
	Body     string `json:"body"`
	NextChar int    `json:"next_char,omitempty"`
}

const (
	maxDocument  = 2 << 20
	maxSearch    = 16 << 20
	maxEntries   = 8192
	snippetRunes = 180
)

var (
	errGrant   = errors.New("原生记忆来源不可用，请检查来源路径、客户端格式和项目范围")
	errSource  = errors.New("无法安全读取原生记忆，请检查文件权限、格式和来源位置")
	errLarge   = errors.New("原生记忆超过读取上限，请缩小来源范围或选择单个文件")
	errMissing = errors.New("在当前范围找不到该原生记忆，请重新查询")
	errRange   = errors.New("原生记忆查询参数或正文位置无效")
)

// The private grant ID, scope and path bind a reference to this authorization.
// Content changes affect only Version, so old proposals can be rechecked.
func (g Grant) reference(key string) string {
	path := g.Path
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	sum := sha256.Sum256([]byte(strings.Join([]string{"nm1", g.ID, g.Agent, path, g.ProjectKey, key}, "\x00")))
	return "nm1_" + hex.EncodeToString(sum[:16])
}

func (g Grant) item(key, kind, title string, updated int64) Item {
	return Item{Grant: g.ID, Ref: g.reference(key), Agent: g.Agent, Kind: kind, HasMemory: kind == "memory", Title: safeTitle(title), ProjectKey: g.ProjectKey, UpdatedAt: updated}
}

// With no query, inventory is metadata-only. Searching content is explicit
// and bounded, and the caller receives no body until it asks for one item.
func List(ctx context.Context, g Grant, q Query) (Page, error) {
	if q.Limit > 50 {
		return Page{}, errRange
	}
	return list(ctx, g, q)
}

// Scan returns the first budgeted batch for a local multi-grant merge.
// To continue one grant, call List with this page's NextScanOffset.
func Scan(ctx context.Context, g Grant, query string) (Page, error) {
	return list(ctx, g, Query{Query: query, Limit: maxEntries})
}

// Prefix lets a local aggregator merge sorted pages across grants without
// re-scanning each source every 50 hits. All normal read limits still apply.
func Prefix(ctx context.Context, g Grant, query string, n int) (Page, error) {
	if n <= 0 {
		return Page{}, errRange
	}
	return list(ctx, g, Query{Query: query, Limit: min(n, maxEntries)})
}

func list(ctx context.Context, g Grant, q Query) (Page, error) {
	if !q.ValidFilters() || q.Limit < 0 || q.Offset < 0 || q.ScanOffset < 0 || strings.IndexByte(q.Query, 0) >= 0 || len(q.Query) > 1024 || !utf8.ValidString(q.Query) ||
		utf8.RuneCountInString(q.Query) > 256 || q.Query != "" && strings.TrimSpace(q.Query) == "" {
		return Page{}, errRange
	}
	if q.Limit == 0 {
		q.Limit = 10
	}
	request := selection{term: strings.ToLower(strings.TrimSpace(q.Query)), scanOffset: q.ScanOffset}
	if err := request.run(ctx, g); err != nil {
		return Page{}, err
	}
	p := Page{Items: request.items, Skipped: request.skipped, NextScanOffset: request.nextScanOffset}
	p.Filter(q)
	if err := p.Paginate(q.Offset, q.Limit, q.AnchorRef); err != nil {
		return Page{}, err
	}
	return p, nil
}

func Read(ctx context.Context, g Grant, ref string, offset, chars int) (Detail, error) {
	if len(ref) != 36 || !strings.HasPrefix(ref, "nm1_") || strings.Trim(ref[4:], "0123456789abcdef") != "" {
		return Detail{}, errMissing
	}
	if offset < 0 || chars < 0 || chars > 4096 {
		return Detail{}, errRange
	}
	if chars == 0 {
		chars = 1000
	}
	request := selection{ref: ref, offset: offset, chars: chars}
	if err := request.run(ctx, g); err != nil {
		return Detail{}, err
	}
	if request.detail.Ref == "" {
		return Detail{}, errMissing
	}
	return request.detail, nil
}

type selection struct {
	inspect                    func(Item, string) error
	firstOnly                  bool
	scanOffset, nextScanOffset int
	ref, term                  string
	offset, chars              int
	scanned, skipped           int
	items                      []Item
	detail                     Detail
}

func (s *selection) run(ctx context.Context, g Grant) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	g, err := validatePath(g)
	if err != nil {
		return err
	}
	if fileKind(g, g.Path) == "database" {
		err = withMemoryDB(ctx, g, s)
	} else {
		err = s.files(ctx, g)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// Do not pass filesystem, SQL or decoder errors to a remote caller.
	switch err {
	case nil, errMissing, errLarge, errRange, errGrant:
		return err
	default:
		return errSource
	}
}

func (s *selection) consider(item Item, size int64, load func() (string, error)) error {
	if s.ref != "" && s.ref != item.Ref {
		return nil
	}
	if s.ref == "" && (s.term == "" || !item.placeholder && strings.Contains(strings.ToLower(item.Title), s.term)) {
		s.items = append(s.items, item)
		return nil
	}
	if size < 0 || size > maxDocument || s.scanned+int(size) > maxSearch {
		return errLarge
	}
	s.scanned += int(size)
	raw, err := load()
	if err != nil {
		return err
	}
	if !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) {
		if s.ref == "" {
			s.skipped++
			return nil
		}
		return errSource
	}
	if s.ref == "" {
		if item.summaryBytes > 0 {
			if item.matchSections(raw, s.term) {
				s.items = append(s.items, item)
			}
			return nil
		}
		if snippet, offset, ok := cachedMatch(item, raw, s.term); ok {
			item.Snippet, item.CharOffset = snippet, offset
			s.items = append(s.items, item)
		}
		return nil
	}
	body := safeText(raw)
	if item.summaryBytes > 0 {
		item.memoryStart(raw, body)
	}
	item.Version = editVersion(item, raw)
	s.detail = Detail{Item: item}
	if s.inspect != nil {
		return s.inspect(item, body)
	}
	start := -1
	n := 0
	for i := range body {
		if n == s.offset {
			start = i
		}
		if start >= 0 && n-s.offset == s.chars {
			s.detail.Body, s.detail.NextChar = strings.Clone(body[start:i]), n
			return nil
		}
		n++
	}
	if start < 0 {
		if s.offset == 0 {
			return nil
		}
		return errRange
	}
	s.detail.Body = strings.Clone(body[start:])
	return nil
}

// excerpt uses the sanitized body's rune coordinates, exactly as Read does.
// Lower-casing can change the byte length of a character. The caller passes
// a character position so mixed scripts stay aligned with the original text.
func excerpt(body string, hit int) (string, int) {
	const before, limit = 40, snippetRunes
	offset := max(0, hit-before)
	start := 0
	for i := 0; i < offset; i++ {
		_, size := utf8.DecodeRuneInString(body[start:])
		start += size
	}
	end := start
	for i := 0; i < limit && end < len(body); i++ {
		_, size := utf8.DecodeRuneInString(body[end:])
		end += size
	}
	return strings.Clone(body[start:end]), offset
}
