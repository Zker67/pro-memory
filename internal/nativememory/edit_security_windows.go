package nativememory

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func platformPermissions(f *os.File, _ os.FileInfo) (editPermissions, error) {
	const fields = windows.OWNER_SECURITY_INFORMATION | windows.GROUP_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION
	sd, err := windows.GetSecurityInfo(windows.Handle(f.Fd()), windows.SE_FILE_OBJECT, fields)
	if err != nil || sd == nil || !sd.IsValid() {
		return editPermissions{}, errEdit
	}
	control, _, err := sd.Control()
	if err != nil || control&windows.SE_SELF_RELATIVE == 0 {
		return editPermissions{}, errEdit
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !owner.IsValid() {
		return editPermissions{}, errEdit
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil {
		return editPermissions{}, errEdit
	}
	// GetSecurityInfo returns a Go-owned, contiguous self-relative descriptor.
	// Its bytes include control flags, owner and group SIDs and every ACE.
	return editPermissions{acl: string(unsafe.Slice((*byte)(unsafe.Pointer(sd)), sd.Length()))}, nil
}
