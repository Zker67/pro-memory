//go:build windows

package syncer

import (
	"os/exec"
	"syscall"
)

const (
	createNoWindow  = 0x08000000
	detachedProcess = 0x00000008
)

// SpawnBackgroundSync launches `pro-memory sync --background` completely detached without a console window.
func SpawnBackgroundSync(binPath string) error {
	return spawnBackgroundSyncArgs(binPath, "sync", "--background")
}

// SpawnIdleBackgroundSync launches `pro-memory sync --background --wait-idle` completely detached without a console window.
func SpawnIdleBackgroundSync(binPath string) error {
	return spawnBackgroundSyncArgs(binPath, "sync", "--background", "--wait-idle")
}

func spawnBackgroundSyncArgs(binPath string, args ...string) error {
	cmd := exec.Command(binPath, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: createNoWindow | detachedProcess,
		HideWindow:    true,
	}
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	return cmd.Start()
}
