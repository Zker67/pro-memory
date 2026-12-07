//go:build !windows

package syncer

import (
	"os/exec"
	"syscall"
)

// SpawnBackgroundSync launches `pro-memory sync --background` in a detached background session.
func SpawnBackgroundSync(binPath string) error {
	cmd := exec.Command(binPath, "sync", "--background")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	return cmd.Start()
}
