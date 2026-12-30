package nativememory

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const MaxDays = 36500

func (q Query) ValidFilters() bool {
	switch q.Kind {
	case "", "memory", "summary", "instruction", "document":
	default:
		return false
	}
	switch q.Sort {
	case "", "updated", "oldest", "title":
	default:
		return false
	}
	return q.Days >= 0 && q.Days <= MaxDays
}

// A thread is still one readable item. Its summary and memory can independently
// match a query. Store only bounded, sanitized excerpts for the selected tab.
type sectionHits struct {
	summary, memory string
	offset          int
}

// Use the boundary inserted by threadBody, never a heading in a user's text.
// Full-body redaction can hide that boundary altogether. In that case a
// separate memory jump would bypass the displayed document's coordinates.
func (item *Item) memoryStart(raw, body string) int {
	const label = "\n\n## 原生记忆"
	end := len(summaryHeading) + item.summaryBytes + len(label)
	if end > len(raw) {
		return -1
	}
	prefix := safeText(raw[:end])
	if !strings.HasSuffix(prefix, label) || !strings.HasPrefix(body, prefix) {
		return -1
	}
	start := len(prefix) - len(label)
	item.MemoryOffset = utf8.RuneCountInString(body[:start+2])
	return start
}

func (item *Item) matchSections(raw, term string) bool {
	hit := cachedResult(*item, raw, term, func() matchResult {
		plain := withoutControls(raw)
		if _, possible := searchCandidate(plain, term); !possible {
			return matchResult{}
		}
		return item.sectionResult(raw, sanitizeBody(plain), term)
	})
	item.sectionHits = hit.sections
	item.MemoryOffset = hit.memoryOffset
	item.CharOffset = hit.offset
	return hit.found
}

func (item Item) sectionResult(raw, body, term string) matchResult {
	at := item.memoryStart(raw, body)
	summary, memory := body, ""
	if at >= 0 {
		summary = body[:at]
		if strings.HasPrefix(body[at:], memoryHeading) {
			memory = body[at+len(memoryHeading):]
		}
	}
	summary = strings.TrimPrefix(summary, summaryHeading)
	hits := &sectionHits{}
	hits.summary, item.CharOffset, _ = matchSanitized(summary, term)
	if hits.summary != "" {
		item.CharOffset += utf8.RuneCountInString(summaryHeading)
	}
	if memory != "" {
		hits.memory, hits.offset, _ = matchSanitized(memory, term)
		hits.offset += utf8.RuneCountInString(body[:len(body)-len(memory)])
	}
	if hits.summary == "" && hits.memory == "" {
		return matchResult{}
	}
	return matchResult{found: true, sections: hits, offset: item.CharOffset, memoryOffset: item.MemoryOffset}
}

// Filter always runs on the complete visible batch, after authorization and
// deduplication but before pagination. Counts ignore only the selected kind.
func (p *Page) Filter(q Query) {
	p.Counts = map[string]int{"all": 0}
	p.AgentCounts = make(map[string]int)
	var since int64
	if q.Days > 0 {
		since = time.Now().Add(-time.Duration(q.Days) * 24 * time.Hour).Unix()
	}
	kept := p.Items[:0]
	for _, item := range p.Items {
		if q.Days > 0 && item.UpdatedAt < since {
			continue
		}
		p.Counts["all"]++
		include := q.Kind == ""
		if item.Kind == "summary" && item.HasMemory {
			hits := item.sectionHits
			summary, memory := hits == nil || hits.summary != "", hits == nil || hits.memory != ""
			if summary {
				p.Counts["summary"]++
			}
			if memory {
				p.Counts["memory"]++
			}
			include = include || summary && q.Kind == "summary" || memory && q.Kind == "memory"
			if hits != nil {
				item.Snippet = hits.summary
				if q.Kind == "memory" || !summary {
					item.Snippet, item.CharOffset = hits.memory, hits.offset
				}
			}
		} else {
			p.Counts[item.Kind]++
			include = include || item.Kind == q.Kind
		}
		if include {
			p.AgentCounts[item.Agent]++
			kept = append(kept, item)
		}
	}
	clear(p.Items[len(kept):])
	p.Items = kept
	p.Total = len(kept)
	slices.SortFunc(p.Items, func(a, b Item) int {
		var c int
		switch q.Sort {
		case "title":
			c = strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
		case "oldest":
			c = cmp.Compare(a.UpdatedAt, b.UpdatedAt)
		default:
			c = cmp.Compare(b.UpdatedAt, a.UpdatedAt)
		}
		if c != 0 {
			return c
		}
		return cmp.Or(strings.Compare(a.Agent, b.Agent), strings.Compare(a.Ref, b.Ref))
	})
}

func (p *Page) Paginate(offset, limit int, anchor string) error {
	if limit <= 0 || offset < 0 {
		return errRange
	}
	if anchor != "" {
		at := slices.IndexFunc(p.Items, func(i Item) bool { return i.Ref == anchor })
		if at < 0 {
			return errMissing
		}
		offset = at / limit * limit
	}
	// Bind continuations to the actual ordered result, including rows
	// outside this page. This is not a grant or a content version.
	h := sha256.New()
	var timestamp [8]byte
	for _, item := range p.Items {
		h.Write([]byte(item.Ref))
		binary.LittleEndian.PutUint64(timestamp[:], uint64(item.UpdatedAt))
		h.Write(timestamp[:])
	}
	p.Revision = "nl1_" + hex.EncodeToString(h.Sum(nil)[:16])
	start := min(offset, len(p.Items))
	p.StartOffset = start
	end := min(start+limit, len(p.Items))
	p.Items = append([]Item{}, p.Items[start:end]...)
	p.NextOffset = 0
	if end < p.Total {
		p.NextOffset = end
	}
	return nil
}
