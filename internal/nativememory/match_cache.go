package nativememory

import (
	"crypto/sha256"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// The source is still opened and validated on every query. Only skip
// normalization and redaction for identical bytes in the same authorized
// document. Neither queries nor plaintext documents are stored in the key.
type matchResult struct {
	snippet string
	offset  int
	found   bool
	expires time.Time
}

// Keep several searches across large inventories without discarding every
// hot entry when a single additional document arrives. The queue contains
// digests only. Entries expire in insertion order, including misses.
const matchCacheLimit = 8192

type matchWindow struct {
	sync.Mutex
	hits  map[[32]byte]matchResult
	order [][32]byte
}

var matchCache matchWindow

func (m *matchWindow) lookup(key [32]byte) (matchResult, bool) {
	m.Lock()
	defer m.Unlock()
	v, ok := m.hits[key]
	return v, ok && time.Now().Before(v.expires)
}

func (m *matchWindow) remember(key [32]byte, result matchResult) {
	m.Lock()
	defer m.Unlock()
	now := time.Now()
	if m.hits == nil {
		m.hits = make(map[[32]byte]matchResult)
	}
	if old, ok := m.hits[key]; ok && now.Before(old.expires) {
		return // another worker already finished the same document
	}
	for len(m.order) > 0 {
		first := m.order[0]
		if len(m.order) < matchCacheLimit && now.Before(m.hits[first].expires) {
			break
		}
		delete(m.hits, first)
		m.order = m.order[1:]
	}
	result.expires = now.Add(2 * time.Minute)
	m.hits[key] = result
	m.order = append(m.order, key)
}

func cachedMatch(item Item, raw, term string) (string, int, bool) {
	if item.sections && (strings.Contains(summaryHeading, term) || strings.Contains(memoryHeading, term)) {
		// Exclude display-only headings, but retain positions in the actual
		// sanitized detail for exact, bounded read-back.
		body := safeText(raw)
		text := strings.TrimPrefix(body, summaryHeading)
		a, b, split := strings.Cut(text, memoryHeading)
		for _, part := range []string{a, b} {
			lower := strings.ToLower(part)
			if pos := strings.Index(lower, term); pos >= 0 {
				at := utf8.RuneCountInString(body[:len(body)-len(text)]) + utf8.RuneCountInString(lower[:pos])
				snippet, offset := excerpt(body, at)
				return snippet, offset, true
			}
			if !split {
				break
			}
			text = b
		}
		return "", 0, false
	}
	if len(raw) < 256 {
		return matchText(raw, term)
	}
	h := sha256.New()
	h.Write([]byte(item.Ref))
	h.Write([]byte{0})
	h.Write([]byte(term))
	h.Write([]byte{0})
	h.Write([]byte(raw))
	var key [32]byte
	h.Sum(key[:0])
	if hit, ok := matchCache.lookup(key); ok {
		return hit.snippet, hit.offset, hit.found
	}
	snippet, offset, found := matchText(raw, term)
	// excerpt returns a detached, bounded copy of the sanitized body.
	matchCache.remember(key, matchResult{snippet: snippet, offset: offset, found: found})
	return snippet, offset, found
}
