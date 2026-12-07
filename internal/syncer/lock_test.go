package syncer

import (
	"errors"
	"testing"
)

func TestSyncLockMutualExclusion(t *testing.T) {
	home := t.TempDir()
	if IsLocked(home) {
		t.Fatalf("expected unlocked fresh dir")
	}
	lock1, err := AcquireLock(home)
	if err != nil {
		t.Fatalf("acquire lock1: %v", err)
	}
	if !IsLocked(home) {
		t.Fatalf("expected IsLocked=true while held")
	}
	if _, err := AcquireLock(home); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("expected ErrAlreadyRunning on second acquire, got %v", err)
	}
	lock1.Release()
	if IsLocked(home) {
		t.Fatalf("expected IsLocked=false after release")
	}
	lock2, err := AcquireLock(home)
	if err != nil {
		t.Fatalf("re-acquire after release: %v", err)
	}
	lock2.Release()
}
