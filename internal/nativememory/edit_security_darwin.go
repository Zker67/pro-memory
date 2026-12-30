package nativememory

import (
	"encoding/binary"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

func editACL(fd int) (string, error) {
	attrs := unix.Attrlist{Bitmapcount: unix.ATTR_BIT_MAP_COUNT, Commonattr: unix.ATTR_CMN_EXTENDED_SECURITY}
	var data [65536]byte
	// fgetattrlist returns the byte count followed by an attrreference and
	// its kauth_filesec payload. Request the full size to detect truncation.
	_, _, errno := syscall.Syscall6(unix.SYS_FGETATTRLIST, uintptr(fd), uintptr(unsafe.Pointer(&attrs)),
		uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), unix.FSOPT_REPORT_FULLSIZE, 0)
	n := binary.NativeEndian.Uint32(data[:4])
	if errno != 0 || n < 12 || n > uint32(len(data)) {
		return "", errEdit
	}
	return string(data[:n]), nil
}
