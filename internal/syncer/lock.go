package syncer

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	lockFileName    = "sync.lock"
	staleLockMaxAge = 15 * time.Minute
)

var ErrAlreadyRunning = errors.New("background sync already running")

type Lock struct {
	path string
}

func LockPath(homeDir string) string {
	return filepath.Join(homeDir, lockFileName)
}

// IsLocked performs a fast read-only check whether an active (non-stale) sync lock exists.
func IsLocked(homeDir string) bool {
	info, err := os.Stat(LockPath(homeDir))
	if err != nil {
		return false
	}
	return time.Since(info.ModTime()) < staleLockMaxAge
}

// AcquireLock atomically creates ~/.pro-memory/sync.lock using O_CREATE|O_EXCL.
// Stale locks older than 15 minutes are reclaimed safely.
func AcquireLock(homeDir string) (*Lock, error) {
	if err := os.MkdirAll(homeDir, 0o700); err != nil {
		return nil, err
	}
	path := LockPath(homeDir)
	for attempt := 0; attempt < 2; attempt++ {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = fmt.Fprintf(f, "pid=%d\ntime=%d\n", os.Getpid(), time.Now().Unix())
			_ = f.Close()
			return &Lock{path: path}, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		info, statErr := os.Stat(path)
		if statErr == nil && time.Since(info.ModTime()) >= staleLockMaxAge {
			_ = os.Remove(path)
			continue
		}
		return nil, ErrAlreadyRunning
	}
	return nil, ErrAlreadyRunning
}

func (l *Lock) Touch() error {
	if l == nil || l.path == "" {
		return nil
	}
	now := time.Now()
	return os.Chtimes(l.path, now, now)
}

func (l *Lock) Release() {
	if l == nil || l.path == "" {
		return
	}
	_ = os.Remove(l.path)
}
