package nativememory

import "golang.org/x/sys/unix"

func editACL(fd int) (string, error) {
	var data [65536]byte
	n, err := unix.Fgetxattr(fd, "system.posix_acl_access", data[:])
	if err == unix.ENODATA {
		return "", nil
	}
	if err != nil || n <= 0 || n > len(data) {
		return "", errEdit
	}
	return string(data[:n]), nil
}
