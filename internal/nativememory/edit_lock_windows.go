package nativememory

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// Deny open writers while allowing the final same-directory rename. Lock
// a byte beyond the maximum body so concurrent readers remain unaffected.
func lockEdit(root *os.Root, name string) (*os.File, error) {
	p, err := windows.UTF16PtrFromString(filepath.Join(root.Name(), name))
	if err != nil {
		return nil, errEdit
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, errEdit
	}
	offset := uint32(maxDocument + 1)
	if strings.HasSuffix(name, ".lock") {
		offset = 0
	}
	if windows.LockFileEx(h, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{Offset: offset}) != nil {
		windows.CloseHandle(h)
		return nil, errEdit
	}
	return os.NewFile(uintptr(h), name), nil
}
