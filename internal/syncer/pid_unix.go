//go:build !windows

package syncer

import (
	"errors"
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
