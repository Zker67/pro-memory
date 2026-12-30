package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// A large burst of processes opening the same SQLite WAL on Windows can
// spend the entire prompt budget in the initial schema read. Three concurrent
// openers kept more throughput than serializing them or admitting the burst.
// These are process-scoped handles only. The OS abandons a dead owner's mutex.
// If the optional throttle is unavailable, preserve the normal SQLite path.
const promptOpenSlots = 3

func promptOpenSlot(ctx context.Context, path string) (release func(), queued bool, err error) {
	return windowsOpenSlot(ctx, "", path)
}

// Contention on the main WAL and on the detached search index is independent.
// Neither set of readers may occupy a prompt slot. Abandon the optimization
// after a short wait, leaving the request's original SQL deadline in force.
func historyOpenSlot(ctx context.Context, group, home string) func() {
	wait, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	release, _, _ := windowsOpenSlot(wait, group, home)
	return release
}

func windowsOpenSlot(ctx context.Context, group, path string) (func(), bool, error) {
	return windowsSlot(ctx, group, path, promptOpenSlots)
}

// SQLite has one WAL writer. Let Windows hand off that slot to the next
// replay instead of waking a burst of competing CLI processes together.
// Keep this separate from opening a database or delivering a first reply.
func receiptWriteSlot(ctx context.Context, home string) (func(), error) {
	release, _, err := windowsSlot(ctx, "receipt:", home, 1)
	return release, err
}

func windowsSlot(ctx context.Context, group, path string, slots int) (release func(), queued bool, err error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	sum := sha256.Sum256([]byte(group + strings.ToLower(filepath.Clean(path))))
	handles := make([]windows.Handle, 0, slots)
	for i := 0; i < slots; i++ {
		name, _ := windows.UTF16PtrFromString(fmt.Sprintf("Local\\pro-memory.open.%x.%d", sum[:16], i))
		h, err := windows.CreateMutex(nil, false, name)
		if h != 0 && (err == nil || errors.Is(err, windows.ERROR_ALREADY_EXISTS)) {
			handles = append(handles, h)
		}
	}
	closeAll := func() {
		for _, h := range handles {
			_ = windows.CloseHandle(h)
		}
	}
	if len(handles) == 0 {
		return nil, false, nil
	}
	// Win32 mutex ownership belongs to the waiting OS thread.
	runtime.LockOSThread()
	index, err := windows.WaitForMultipleObjects(handles, false, 0)
	deadline, bounded := ctx.Deadline()
	if index == uint32(windows.WAIT_TIMEOUT) {
		queued = true
		wait := 150 * time.Millisecond
		if bounded {
			wait = max(0, time.Until(deadline))
		}
		index, err = windows.WaitForMultipleObjects(handles, false, uint32(wait/time.Millisecond))
	}
	if index >= windows.WAIT_ABANDONED && index < windows.WAIT_ABANDONED+uint32(len(handles)) {
		index -= windows.WAIT_ABANDONED
	}
	if err != nil || index >= uint32(len(handles)) {
		runtime.UnlockOSThread()
		closeAll()
		if bounded && index == uint32(windows.WAIT_TIMEOUT) {
			return nil, queued, context.DeadlineExceeded
		}
		return nil, false, nil
	}
	return func() {
		_ = windows.ReleaseMutex(handles[index])
		runtime.UnlockOSThread()
		closeAll()
	}, queued, nil
}
