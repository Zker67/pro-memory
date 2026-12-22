//go:build !windows

package syncer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// isProcessAlive treats EPERM as alive: the process exists but belongs to another user.
func isProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func terminateProMemoryProcess(pid int) (bool, error) {
	if pid <= 0 {
		return false, nil
	}
	// On Linux verify /proc/<pid>/exe when available so a recycled PID is never signaled.
	if exe, err := os.Readlink("/proc/" + itoa(pid) + "/exe"); err == nil {
		base := strings.ToLower(filepath.Base(exe))
		if !strings.HasPrefix(base, "pro-memory") {
			return false, nil
		}
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
