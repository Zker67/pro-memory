package syncer

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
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

func writeTestLock(t *testing.T, home string, pid int, state string) {
	t.Helper()
	content := fmt.Sprintf("pid=%d\ntime=%d\n", pid, time.Now().Unix())
	if state != "" {
		content += "state=" + state + "\n"
	}
	if err := os.WriteFile(LockPath(home), []byte(content), 0o600); err != nil {
		t.Fatalf("write lock: %v", err)
	}
}

// exitedPID returns the PID of a child process that has already exited.
func exitedPID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatalf("run helper: %v", err)
	}
	return cmd.Process.Pid
}

func TestDeadOwnerLockIsReclaimedImmediately(t *testing.T) {
	home := t.TempDir()
	writeTestLock(t, home, exitedPID(t), LockStateRunning)
	if IsLocked(home) {
		t.Fatalf("expected a fresh lock of an exited process to read as unlocked")
	}
	lock, err := AcquireLock(home)
	if err != nil {
		t.Fatalf("expected orphan lock to be reclaimed, got %v", err)
	}
	defer lock.Release()
	info, ok := ReadLockInfo(home)
	if !ok || info.PID != os.Getpid() || info.State != LockStateRunning {
		t.Fatalf("expected lock rewritten for current pid in running state, got %+v ok=%v", info, ok)
	}
}

func TestLiveOwnerLockIsKept(t *testing.T) {
	home := t.TempDir()
	writeTestLock(t, home, os.Getppid(), "")
	if !IsLocked(home) {
		t.Fatalf("expected live owner lock to read as locked")
	}
	_, err := AcquireLock(home)
	var held *LockHeldError
	if !errors.Is(err, ErrAlreadyRunning) || !errors.As(err, &held) {
		t.Fatalf("expected LockHeldError matching ErrAlreadyRunning, got %v", err)
	}
	if held.PID != os.Getppid() || held.State != LockStateRunning {
		t.Fatalf("legacy lock without state should be running, got %+v", held)
	}
	if _, err := os.Stat(LockPath(home)); err != nil {
		t.Fatalf("live owner lock must not be removed: %v", err)
	}
}

func TestForegroundPreemptsWaitingHolder(t *testing.T) {
	home := t.TempDir()
	writeTestLock(t, home, os.Getppid(), LockStateWaiting)
	// Simulated idle waiter: releases the lock once asked to yield.
	done := make(chan struct{})
	go func() {
		defer close(done)
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if PreemptRequested(home) {
				_ = os.Remove(LockPath(home))
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	start := time.Now()
	lock, err := AcquireLockForeground(home, DefaultPreemptGrace)
	<-done
	if err != nil {
		t.Fatalf("expected foreground to take over a waiting holder, got %v", err)
	}
	defer lock.Release()
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("takeover took too long: %v", elapsed)
	}
	if PreemptRequested(home) {
		t.Fatalf("expected preempt marker cleared after takeover")
	}
}

func TestForegroundDoesNotPreemptRunningHolder(t *testing.T) {
	home := t.TempDir()
	writeTestLock(t, home, os.Getppid(), LockStateRunning)
	start := time.Now()
	_, err := AcquireLockForeground(home, DefaultPreemptGrace)
	if !errors.Is(err, ErrAlreadyRunning) || !strings.Contains(err.Error(), "actively running") ||
		!strings.Contains(err.Error(), fmt.Sprintf("pid=%d", os.Getppid())) {
		t.Fatalf("expected clear running-holder error, got %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("running holder must be reported without polling")
	}
	if PreemptRequested(home) {
		t.Fatalf("running holder must not receive a preempt request")
	}
	if _, err := os.Stat(LockPath(home)); err != nil {
		t.Fatalf("running holder lock must stay: %v", err)
	}
}

func TestLockSetStateRoundTrip(t *testing.T) {
	home := t.TempDir()
	lock, err := AcquireLock(home)
	if err != nil {
		t.Fatalf("AcquireLock: %v", err)
	}
	defer lock.Release()
	if err := lock.SetState(LockStateWaiting); err != nil {
		t.Fatalf("SetState: %v", err)
	}
	if info, _ := ReadLockInfo(home); info.State != LockStateWaiting || info.PID != os.Getpid() {
		t.Fatalf("expected waiting state, got %+v", info)
	}
	// Never overwrite a lock that now belongs to someone else.
	writeTestLock(t, home, os.Getppid(), LockStateRunning)
	if err := lock.SetState(LockStateWaiting); err == nil {
		t.Fatalf("expected SetState to refuse a foreign lock")
	}
	if info, _ := ReadLockInfo(home); info.PID != os.Getppid() {
		t.Fatalf("foreign lock must be untouched, got %+v", info)
	}
}

func TestStalePreemptMarkerIsIgnored(t *testing.T) {
	home := t.TempDir()
	if err := RequestPreempt(home); err != nil {
		t.Fatalf("RequestPreempt: %v", err)
	}
	if !PreemptRequested(home) {
		t.Fatalf("expected fresh marker to count")
	}
	old := time.Now().Add(-time.Minute)
	if err := os.Chtimes(preemptPath(home), old, old); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	if PreemptRequested(home) {
		t.Fatalf("expected a leftover marker to be ignored")
	}
}
