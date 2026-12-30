package history

import (
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestZoneForRules(t *testing.T) {
	for _, bias := range []int32{-480, 0, -345, 210, 420} {
		zone := zoneForRules(windows.Timezoneinformation{Bias: bias, StandardBias: 60})
		_, offset := time.Unix(0, 0).In(zone).Zone()
		if offset != -int(bias)*60 {
			t.Fatal(bias, offset)
		}
	}
	var rule windows.Timezoneinformation
	rule.StandardDate.Month = 11
	rule.DaylightDate.Month = 3
	if zoneForRules(rule) != time.Local {
		t.Fatal("DST rules must come from the system")
	}
}
