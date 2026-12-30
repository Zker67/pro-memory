package nativememory

import (
	"encoding/binary"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

func restrictEditFixture(t *testing.T, path string) {
	t.Helper()
	// Linux POSIX ACL xattr version 2. A named entry with an empty mask
	// changes the ACL while preserving mode 0600 and granting no new rights.
	const unset = ^uint32(0)
	data := binary.LittleEndian.AppendUint32(nil, 2)
	for _, entry := range [][3]uint32{
		{1, 6, unset}, {2, 0, uint32(os.Getuid()) + 1}, {4, 0, unset}, {16, 0, unset}, {32, 0, unset},
	} {
		data = binary.LittleEndian.AppendUint16(data, uint16(entry[0]))
		data = binary.LittleEndian.AppendUint16(data, uint16(entry[1]))
		data = binary.LittleEndian.AppendUint32(data, entry[2])
	}
	if err := unix.Setxattr(path, "system.posix_acl_access", data, 0); err != nil {
		t.Fatal(err)
	}
}
