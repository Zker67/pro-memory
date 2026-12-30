//go:build linux || darwin

package nativememory

import (
	"os"
	"syscall"
)

func platformPermissions(f *os.File, info os.FileInfo) (editPermissions, error) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return editPermissions{}, errEdit
	}
	acl, err := editACL(int(f.Fd()))
	return editPermissions{uid: stat.Uid, gid: stat.Gid, acl: acl}, err
}
