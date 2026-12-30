package history

import (
	"time"

	"golang.org/x/sys/windows"
)

// On localized Windows installations time.Local may scan the timezone
// registry just to find an English abbreviation. Neither numeric output
// nor local midnight needs a name. Match Go's no-transition rule exactly
// and leave all daylight-saving transitions to the standard library.
func historyLocation() *time.Location {
	var zone windows.Timezoneinformation
	if _, err := windows.GetTimeZoneInformation(&zone); err != nil {
		return time.Local
	}
	return zoneForRules(zone)
}

func zoneForRules(zone windows.Timezoneinformation) *time.Location {
	if zone.StandardDate.Month != 0 || zone.DaylightDate.Month != 0 {
		return time.Local
	}
	return time.FixedZone("", -int(zone.Bias)*60)
}
