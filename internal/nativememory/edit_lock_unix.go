//go:build !windows

package nativememory

import (
	"golang.org/x/sys/unix"
	"os"
)

func lockEdit(root *os.Root, name string) (*os.File, error) {
	f, err := root.Open(name)
	if err != nil {
		return nil, errEdit
	}
	if unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		f.Close()
		return nil, errEdit
	}
	return f, nil
}
