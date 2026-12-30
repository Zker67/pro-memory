//go:build !windows

package nativememory

import (
	"os"
	"syscall"
)

func linked(info os.FileInfo) bool {
	return info.Mode()&os.ModeSymlink != 0
}

func singleLink(file *os.File) bool {
	info, err := file.Stat()
	if err != nil {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink == 1
}
