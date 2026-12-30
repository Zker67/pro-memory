package native

import (
	"encoding/json"
	"time"

	"github.com/Zker67/pro-memory/internal/store"
)

// SourceHealth is scoped to the exact grant. Times are local collection
// times in Unix seconds, never timestamps supplied by a transcript.
type SourceHealth struct {
	CheckedAt, AddedAt int64
	Files, Errors      int
	Unavailable        bool
}

func sourceHealthKey(host, root string) string {
	return "native_source_" + key(host, canonical(root))
}

// ReadSourceHealth never probes a source. A zero CheckedAt means this
// particular grant has not completed a scan yet.
func ReadSourceHealth(st *store.Store, host, root string) (SourceHealth, error) {
	var h SourceHealth
	raw, err := st.GetWatermark(sourceHealthKey(host, root))
	if err != nil || raw == "" {
		return h, err
	}
	err = json.Unmarshal([]byte(raw), &h)
	return h, err
}

func (s *scanner) saveSourceHealth(host, root string, before Report, full, unavailable bool) error {
	old, err := ReadSourceHealth(s.st, host, root)
	if err != nil {
		return err
	}
	h := SourceHealth{
		CheckedAt: time.Now().Unix(), AddedAt: old.AddedAt,
		Files: s.report.Files - before.Files, Errors: s.report.Errors - before.Errors,
		Unavailable: unavailable,
	}
	if s.report.Added > before.Added {
		h.AddedAt = h.CheckedAt
	}
	if !full {
		// A notification is only a lower bound on the inventory. It cannot
		// clear unrelated errors or establish that the whole tree is readable.
		h.Files = max(old.Files, h.Files)
		h.Errors = max(old.Errors, h.Errors)
		h.Unavailable = old.Unavailable
	}
	if old == h {
		return nil
	}
	// Preserve the old check before a notification for an unrelated file
	// advances CheckedAt. It cannot vouch for any dormant legacy stamps.
	if err := s.freezeClock(host, root, old, full && !unavailable && h.Errors == 0); err != nil {
		return err
	}
	data, err := json.Marshal(h)
	if err != nil {
		return err
	}
	return s.st.SetWatermark(sourceHealthKey(host, root), string(data))
}
