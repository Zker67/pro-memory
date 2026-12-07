//go:build !windows

package syncer

import (
	"os/exec"
	"syscall"
)

// SpawnBackgroundSync launches `pro-memory sync --background` in a detached background session.
func SpawnBackgroundSync(binPath string) error {
	return spawnBackgroundSyncArgs(binPath, "sync", "--background")
}

// SpawnIdleBackgroundSync launches `pro-memory sync --background --wait-idle` in a detached background session.
func SpawnIdleBackgroundSync(binPath string) error {
	return spawnBackgroundSyncArgs(binPath, "sync", "--background", "--wait-idle")
}

func spawnBackgroundSyncArgs(binPath string, args ...string) error {
	cmd := exec.Command(binPath, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	return cmd.Start()
}
