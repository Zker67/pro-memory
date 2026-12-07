package syncer

import (
	"os"
	"path/filepath"
	"time"
)

const activityFileName = "activity.ts"

// ActivityPath returns the path to the lightweight activity marker file under homeDir.
func ActivityPath(homeDir string) string {
	return filepath.Join(homeDir, activityFileName)
}

// TouchActivity records the current time as the latest conversation activity without acquiring SQLite locks.
func TouchActivity(homeDir string) error {
	return TouchActivityAt(homeDir, time.Now())
}

// TouchActivityAt sets the activity marker timestamp to t (useful for deterministic tests).
func TouchActivityAt(homeDir string, t time.Time) error {
	if err := os.MkdirAll(homeDir, 0o700); err != nil {
		return err
	}
	path := ActivityPath(homeDir)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_ = f.Close()
	return os.Chtimes(path, t, t)
}

// LastActivityTime returns the last recorded conversation activity timestamp if present.
func LastActivityTime(homeDir string) (time.Time, bool) {
	info, err := os.Stat(ActivityPath(homeDir))
	if err != nil {
		return time.Time{}, false
	}
	return info.ModTime(), true
}
