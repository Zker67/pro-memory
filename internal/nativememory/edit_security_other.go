//go:build !windows && !linux && !darwin

package nativememory

import "os"

// No verified native ACL reader for this platform.
func platformPermissions(*os.File, os.FileInfo) (editPermissions, error) {
	return editPermissions{}, errEdit
}
