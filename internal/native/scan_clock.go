package native

import (
	"io/fs"
	"os"
	"strconv"
	"strings"
	"time"
)

// Keep size:mtime[:wal-size:wal-mtime] first for existing history consumers.
// The independent change token precedes adapter metadata, so an append does
// not reset the parser state or invalidate an unchanged workspace sidecar.
func stampedVersion(path string, info fs.FileInfo) string {
	var side fs.FileInfo
	var wal int64
	if sqliteFile(path) {
		if w, err := os.Lstat(path + "-wal"); err == nil {
			side = w
			wal = changeTime(path+"-wal", w)
		}
	}
	return formatVersion(info.Size(), info.ModTime().UnixNano(), changeTime(path, info), side, wal)
}

func formatVersion(size, modified, changed int64, side fs.FileInfo, wal int64) string {
	var buf [128]byte
	b := strconv.AppendInt(buf[:0], size, 10)
	b = strconv.AppendInt(append(b, ':'), modified, 10)
	if side != nil {
		b = strconv.AppendInt(append(b, ':'), side.Size(), 10)
		b = strconv.AppendInt(append(b, ':'), side.ModTime().UnixNano(), 10)
	}
	if changed != 0 || wal != 0 {
		b = strconv.AppendInt(append(b, "|ct="...), changed, 16)
		if wal != 0 {
			b = strconv.AppendInt(append(b, ':'), wal, 16)
		}
	}
	return string(b)
}

func splitStamp(tag string) (base, clock, meta string) {
	base, meta, _ = strings.Cut(tag, "|")
	if value, ok := strings.CutPrefix(meta, "ct="); ok {
		clock, meta, _ = strings.Cut(value, "|")
	}
	return
}

// A legacy check only recorded whole seconds. A rewrite later in that
// same second must be reconciled once. Unknown legacy progress is unsafe
// to skip, whereas a fresh complete sweep has observed its own checkpoints.
func (s *scanner) freezeClock(host, root string, h SourceHealth, complete bool) error {
	if s.legacyCheck != 0 {
		return nil
	}
	cutoff := int64(1)
	if h.CheckedAt > 0 {
		cutoff = min(time.Now().UnixNano(), h.CheckedAt*1e9)
	} else if complete {
		cutoff = time.Now().UnixNano()
	}
	frozen, err := s.st.FreezeNativeClock(s.ctx, key(host, canonical(root)), cutoff)
	if err != nil {
		return err
	}
	// The preview rounded a whole-second check up to the final nanosecond.
	if frozen%1e9 == 1e9-1 {
		frozen -= 1e9 - 1
	}
	s.legacyCheck = frozen
	return nil
}

// Do not reparse an entire pre-upgrade library to seed change tokens.
// Legacy rows keep the old fast path until their first observed change.
func (s *scanner) sameStamp(host, root, old, current string) bool {
	if old == current {
		return true
	}
	if old == "" || strings.Contains(old, "|ct=") {
		return false
	}
	base, clock, meta := splitStamp(current)
	prior, _, priorMeta := splitStamp(old)
	if clock == "" || base != prior || meta != priorMeta {
		return false
	}
	if s.legacyCheck == 0 {
		h, err := ReadSourceHealth(s.st, host, root)
		if err != nil || s.freezeClock(host, root, h, false) != nil {
			return false
		}
	}
	a, b, _ := strings.Cut(clock, ":")
	changed, _ := strconv.ParseInt(a, 16, 64)
	wal, _ := strconv.ParseInt(b, 16, 64)
	return s.legacyCheck != 0 && max(changed, wal) < s.legacyCheck
}
