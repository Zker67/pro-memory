package history

import (
	"testing"
	"time"
)

func TestLocalHistoryBoundaries(t *testing.T) {
	for _, s := range []string{"2024-02-29", "2025-01-02", "2026-07-03", "2025-03-09", "2025-11-02", "2026-01-02T00:00:00+05:45", "2026-02-01T19:01:40Z"} {
		layout := time.DateOnly
		if len(s) > 10 {
			layout = time.RFC3339
		}
		want, err := time.ParseInLocation(layout, s, time.Local)
		if err != nil {
			t.Fatal(err)
		}
		got, err := sinceTime(s)
		if err != nil || got != want.Unix() {
			t.Fatal(s, got, err)
		}
		for _, delta := range []int64{-1, 0, 1, 3600, 36000} {
			if LocalTime(got+delta).Format(time.RFC3339) != time.Unix(got+delta, 0).Local().Format(time.RFC3339) {
				t.Fatal(s, delta)
			}
		}
	}
	for _, s := range []string{"2025-02-29", "2025-01-01T10:00:00", "2026-05-01Z", "0m", "x"} {
		if _, err := sinceTime(s); err == nil {
			t.Fatal(s)
		}
	}
}
