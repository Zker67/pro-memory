//go:build windows

package syncer

import (
	"errors"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

const (
	processTerminate               = 0x0001
	processQueryLimitedInformation = 0x1000
	stillActive                    = 259
)

var (
	kernel32DLL                = syscall.NewLazyDLL("kernel32.dll")
	procQueryFullProcessImageW = kernel32DLL.NewProc("QueryFullProcessImageNameW")
)

// isProcessAlive treats an inaccessible process as alive so a lock owned by
// another user's live process is never reclaimed.
func isProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		return errors.Is(err, syscall.ERROR_ACCESS_DENIED)
	}
	defer syscall.CloseHandle(h)
	var code uint32
	if err := syscall.GetExitCodeProcess(h, &code); err != nil {
		return true
	}
	return code == stillActive
}

func processImageName(h syscall.Handle) string {
	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	r1, _, _ := procQueryFullProcessImageW.Call(
		uintptr(h),
		0,
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
	)
	if r1 == 0 || size == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:size])
}

// terminateProMemoryProcess terminates pid only when its executable image is
// verified to be pro-memory, preventing accidental termination of reused PIDs.
func terminateProMemoryProcess(pid int) (bool, error) {
	if pid <= 0 {
		return false, nil
	}
	h, err := syscall.OpenProcess(processQueryLimitedInformation|processTerminate, false, uint32(pid))
	if err != nil {
		if !isProcessAlive(pid) {
			return false, nil
		}
		return false, err
	}
	defer syscall.CloseHandle(h)
	img := strings.ToLower(filepath.Base(processImageName(h)))
	if !strings.HasPrefix(img, "pro-memory") {
		return false, nil
	}
	if err := syscall.TerminateProcess(h, 1); err != nil {
		if !isProcessAlive(pid) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}
