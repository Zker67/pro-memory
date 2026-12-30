package store

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// Windows permits locking a byte beyond EOF. A session owns one byte range
// only for the lifetime of the open handle, even on a forced host exit.
func lockPrompt(home string, sum [32]byte) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(home, "prompt.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	offset := windows.Overlapped{Offset: binary.LittleEndian.Uint32(sum[:4]), OffsetHigh: binary.LittleEndian.Uint32(sum[4:8]) & 0x7fffffff}
	err = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_FAIL_IMMEDIATELY|windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &offset)
	if err != nil {
		f.Close()
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return nil, nil
		}
		return nil, err
	}
	return f, nil
}
