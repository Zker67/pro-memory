//go:build windows

package app

import (
	"os/exec"
	"syscall"
)

// hideWindow keeps a console program started from the GUI from flashing a console window.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000, HideWindow: true} // CREATE_NO_WINDOW
}
