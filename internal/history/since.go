package history

import (
	"errors"
	"strconv"
	"sync"
	"time"
)

var localZone = sync.OnceValue(historyLocation)

// LocalTime uses the same zone as date-only filters without changing the
// process-wide zone used by the host, hooks or consolidation.
func LocalTime(ts int64) time.Time {
	return time.Unix(ts, 0).In(localZone())
}

// Date-only filters use the operator's local midnight. A timestamp must
// include its timezone to be comparable between clients.
func sinceTime(s string) (int64, error) {
	if s == "" {
		return 0, nil
	}
	if len(s) == len(time.DateOnly) && s[4] == '-' && s[7] == '-' {
		if t, err := time.ParseInLocation(time.DateOnly, s, localZone()); err == nil {
			return t.Unix(), nil
		}
	} else if len(s) > len(time.DateOnly) {
		if t, err := time.ParseInLocation(time.RFC3339, s, time.UTC); err == nil {
			return t.Unix(), nil
		}
	}
	if n, err := strconv.ParseUint(s[:len(s)-1], 10, 32); err == nil && n > 0 {
		unit := map[byte]time.Duration{'m': time.Minute, 'h': time.Hour, 'd': 24 * time.Hour, 'w': 7 * 24 * time.Hour}[s[len(s)-1]]
		if unit > 0 && n <= uint64((1<<63-1)/unit) {
			return time.Now().Add(-time.Duration(n) * unit).Unix(), nil
		}
	}
	return 0, errors.New("时间范围示例为 24h、7d、2w、2026-01-01 或带时区的 RFC3339 时间")
}
