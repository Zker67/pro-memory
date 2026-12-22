package syncer

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	lockFileName    = "sync.lock"
	preemptFileName = "sync.preempt"
	staleLockMaxAge = 15 * time.Minute
	// A preempt request outlives the foreground poll window only briefly, so a
	// marker left by a crashed foreground cannot make later idle waiters quit.
	preemptMaxAge       = 10 * time.Second
	foregroundLockPoll  = 150 * time.Millisecond
	DefaultPreemptGrace = 2500 * time.Millisecond
)

// Lock states. A waiting holder has not started any LLM call or DB write yet
// and may hand the lock to a foreground sync; a running holder never does.
const (
	LockStateWaiting = "waiting"
	LockStateRunning = "running"
)

var ErrAlreadyRunning = errors.New("background sync already running")

// LockHeldError reports who holds the lock. It matches ErrAlreadyRunning.
type LockHeldError struct {
	PID   int
	State string
}

func (e *LockHeldError) Error() string {
	if e.State == LockStateWaiting {
		return fmt.Sprintf("sync is waiting for idle and did not release the lock in time (pid=%d, state=%s)", e.PID, e.State)
	}
	return fmt.Sprintf("sync is actively running (pid=%d, state=%s)", e.PID, e.State)
}

func (e *LockHeldError) Is(target error) bool { return target == ErrAlreadyRunning }

type Lock struct {
	path string
	pid  int
}

// LockInfo is the parsed content of sync.lock. Lock files written before the
// state line existed are treated as running.
type LockInfo struct {
	PID     int
	Time    int64
	State   string
	ModTime time.Time
}

func LockPath(homeDir string) string {
	return filepath.Join(homeDir, lockFileName)
}

func preemptPath(homeDir string) string {
	return filepath.Join(homeDir, preemptFileName)
}

// ReadLockInfo returns the current lock holder, or false when no lock file exists.
func ReadLockInfo(homeDir string) (LockInfo, bool) {
	path := LockPath(homeDir)
	info, err := os.Stat(path)
	if err != nil {
		return LockInfo{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return LockInfo{}, false
	}
	out := parseLockInfo(string(data))
	out.ModTime = info.ModTime()
	return out, true
}

func parseLockInfo(data string) LockInfo {
	out := LockInfo{State: LockStateRunning}
	for _, line := range strings.Split(data, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch key {
		case "pid":
			out.PID, _ = strconv.Atoi(value)
		case "time":
			out.Time, _ = strconv.ParseInt(value, 10, 64)
		case "state":
			if value == LockStateWaiting || value == LockStateRunning {
				out.State = value
			}
		}
	}
	return out
}

// stale reports whether the lock can be reclaimed: its owner process is gone,
// or it has not been refreshed for staleLockMaxAge (covers unreadable files).
func (i LockInfo) stale() bool {
	if time.Since(i.ModTime) >= staleLockMaxAge {
		return true
	}
	return i.PID > 0 && i.PID != os.Getpid() && !isProcessAlive(i.PID)
}

// IsLocked performs a fast read-only check whether an active sync lock exists.
func IsLocked(homeDir string) bool {
	_, ok := ActiveLockInfo(homeDir)
	return ok
}

// ActiveLockInfo returns the live (non-stale) sync lock holder, if any.
func ActiveLockInfo(homeDir string) (LockInfo, bool) {
	info, ok := ReadLockInfo(homeDir)
	if !ok || info.stale() {
		return LockInfo{}, false
	}
	return info, true
}

// StopBackground asks a waiting background sync to yield and, if needed,
// terminates a verified pro-memory worker holding sync.lock.
func StopBackground(homeDir string, grace time.Duration) (bool, error) {
	info, ok := ReadLockInfo(homeDir)
	if !ok {
		return false, nil
	}
	if info.stale() {
		_ = os.Remove(LockPath(homeDir))
		return false, nil
	}
	if grace <= 0 {
		grace = 1500 * time.Millisecond
	}
	if info.State == LockStateWaiting {
		_ = RequestPreempt(homeDir)
		defer ClearPreempt(homeDir)
		deadline := time.Now().Add(grace)
		for time.Now().Before(deadline) {
			time.Sleep(100 * time.Millisecond)
			cur, exists := ReadLockInfo(homeDir)
			if !exists || cur.PID != info.PID || cur.stale() {
				return true, nil
			}
		}
	}
	if info.PID <= 0 || info.PID == os.Getpid() {
		return false, nil
	}
	stopped, err := terminateProMemoryProcess(info.PID)
	if err != nil {
		return false, err
	}
	if stopped {
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) && isProcessAlive(info.PID) {
			time.Sleep(50 * time.Millisecond)
		}
		if cur, exists := ReadLockInfo(homeDir); exists && cur.PID == info.PID && !isProcessAlive(info.PID) {
			_ = os.Remove(LockPath(homeDir))
		}
	}
	return stopped, nil
}

func writeLockContent(f *os.File, pid int, state string) error {
	_, err := fmt.Fprintf(f, "pid=%d\ntime=%d\nstate=%s\n", pid, time.Now().Unix(), state)
	return err
}

// AcquireLock atomically creates ~/.pro-memory/sync.lock using O_CREATE|O_EXCL.
// Locks whose owner process has exited, or that are older than 15 minutes,
// are reclaimed. A new lock starts in the running state.
func AcquireLock(homeDir string) (*Lock, error) {
	if err := os.MkdirAll(homeDir, 0o700); err != nil {
		return nil, err
	}
	path := LockPath(homeDir)
	pid := os.Getpid()
	for attempt := 0; attempt < 2; attempt++ {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_ = writeLockContent(f, pid, LockStateRunning)
			_ = f.Close()
			return &Lock{path: path, pid: pid}, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		info, ok := ReadLockInfo(homeDir)
		if !ok {
			continue // released between the create attempt and the read
		}
		if info.stale() {
			_ = os.Remove(path)
			continue
		}
		return nil, &LockHeldError{PID: info.PID, State: info.State}
	}
	return nil, ErrAlreadyRunning
}

// AcquireLockForeground acquires the lock for a user-initiated sync. When the
// holder is an idle waiter, it asks the waiter to yield and polls for up to
// grace; a running holder is never preempted.
func AcquireLockForeground(homeDir string, grace time.Duration) (*Lock, error) {
	lock, err := AcquireLock(homeDir)
	if err == nil || !errors.Is(err, ErrAlreadyRunning) {
		return lock, err
	}
	var held *LockHeldError
	if !errors.As(err, &held) || held.State != LockStateWaiting {
		return nil, err
	}
	if err := RequestPreempt(homeDir); err != nil {
		return nil, err
	}
	defer ClearPreempt(homeDir)
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		time.Sleep(foregroundLockPoll)
		lock, err = AcquireLock(homeDir)
		if err == nil || !errors.Is(err, ErrAlreadyRunning) {
			return lock, err
		}
		if errors.As(err, &held) && held.State == LockStateRunning {
			return nil, err
		}
	}
	return nil, err
}

// RequestPreempt asks an idle-waiting holder to release the lock.
func RequestPreempt(homeDir string) error {
	return os.WriteFile(preemptPath(homeDir), []byte(strconv.FormatInt(time.Now().Unix(), 10)+"\n"), 0o600)
}

// PreemptRequested reports a fresh preempt request.
func PreemptRequested(homeDir string) bool {
	info, err := os.Stat(preemptPath(homeDir))
	return err == nil && time.Since(info.ModTime()) < preemptMaxAge
}

func ClearPreempt(homeDir string) {
	_ = os.Remove(preemptPath(homeDir))
}

// SetState rewrites the lock content in place and refreshes its mtime. It never
// recreates a lock that was removed, and never overwrites another owner's lock.
func (l *Lock) SetState(state string) error {
	if l == nil || l.path == "" {
		return nil
	}
	if state != LockStateWaiting && state != LockStateRunning {
		return fmt.Errorf("invalid lock state %q", state)
	}
	data, err := os.ReadFile(l.path)
	if err != nil {
		return err
	}
	if owner := parseLockInfo(string(data)).PID; owner != l.pid {
		return fmt.Errorf("sync lock is owned by pid %d", owner)
	}
	f, err := os.OpenFile(l.path, os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if err := writeLockContent(f, l.pid, state); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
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
