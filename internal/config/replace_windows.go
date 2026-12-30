package config

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// A concurrent Load may hold config.json without FILE_SHARE_DELETE. Retry
// only the rename, never remove the previous configuration or its grants.
func replaceConfig(tmp, path string) error {
	err := os.Rename(tmp, path)
	for delay := time.Millisecond; delay <= 32*time.Millisecond; delay *= 2 {
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			break
		}
		time.Sleep(delay)
		err = os.Rename(tmp, path)
	}
	return err
}
