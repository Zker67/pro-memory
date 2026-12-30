//go:build !windows

package store

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

func historyOpenSlot(context.Context, string, string) func() { return nil }

func promptOpenSlot(context.Context, string) (func(), bool, error) { return nil, false, nil }

func receiptWriteSlot(context.Context, string) (func(), error) { return nil, nil }

// Keep the lock inode stable across competing processes, independent of
// SQLite's writer lock. Different sessions must never drop each other's turn.
func lockPrompt(home string, sum [32]byte) (*os.File, error) {
	path := filepath.Join(home, "prompt-locks")
	if err := os.MkdirAll(path, 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(path, hex.EncodeToString(sum[:16])), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, nil
		}
		return nil, err
	}
	return f, nil
}
