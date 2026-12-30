package nativememory

import (
	"crypto/sha256"
	"encoding/binary"
	"sync"
	"time"
)

// The source is still opened and validated on every query. Only skip
// normalization and redaction for identical bytes in the same authorized
// document. Neither queries nor plaintext documents are stored in the key.
type matchResult struct {
	snippet      string
	offset       int
	found        bool
	sections     *sectionHits
	memoryOffset int
	expires      time.Time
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
	hit := cachedResult(item, raw, term, func() matchResult {
		snippet, offset, found := matchText(raw, term)
		return matchResult{snippet: snippet, offset: offset, found: found}
	})
	return hit.snippet, hit.offset, hit.found
}

func cachedResult(item Item, raw, term string, match func() matchResult) matchResult {
	if len(raw) < 256 {
		return match()
	}
	h := sha256.New()
	h.Write([]byte(item.Ref))
	// The same rendered text can have a different section boundary if the
	// user entered a heading that looks like the synthetic separator.
	h.Write(binary.LittleEndian.AppendUint64(nil, uint64(item.summaryBytes)))
	h.Write([]byte{0})
	h.Write([]byte(term))
	h.Write([]byte{0})
	h.Write([]byte(raw))
	var key [32]byte
	h.Sum(key[:0])
	if hit, ok := matchCache.lookup(key); ok {
		return hit
	}
	hit := match()
	// excerpt returns a detached, bounded copy of the sanitized body.
	matchCache.remember(key, hit)
	return hit
}
