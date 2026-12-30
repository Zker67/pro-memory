package native

import (
	"io/fs"
	"syscall"
)

func changeTime(_ string, info fs.FileInfo) int64 {
	if s, ok := info.Sys().(*syscall.Stat_t); ok {
		return s.Ctimespec.Nano()
	}
	return 0
}
