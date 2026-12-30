//go:build !windows

package history

import "time"

func historyLocation() *time.Location { return time.Local }
