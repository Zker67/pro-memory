package native

import (
	"io/fs"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows' os.FileInfo.Sys exposes LastWriteTime but not ChangeTime. Query
// attributes only, without opening idle logs or following reparse points.
var queryAttributes = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtQueryFullAttributesFile")

// FILE_NETWORK_OPEN_INFORMATION returned by NtQueryFullAttributesFile.
type networkOpenInfo struct {
	Created, Accessed, Written, Changed windows.Filetime
	Allocated, Size                     int64
	Attributes, Padding                 uint32
}

func fileAttributes(path string) (networkOpenInfo, bool) {
	var data networkOpenInfo
	if len(path) < 3 || path[1] != ':' || !filepath.IsAbs(path) || queryAttributes.Find() != nil {
		return data, false
	}
	name, err := windows.NewNTUnicodeString(`\??\` + strings.ReplaceAll(path, "/", `\`))
	if err != nil {
		return data, false
	}
	attr := windows.OBJECT_ATTRIBUTES{ObjectName: name, Attributes: windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE}
	attr.Length = uint32(unsafe.Sizeof(attr))
	status, _, _ := queryAttributes.Call(uintptr(unsafe.Pointer(&attr)), uintptr(unsafe.Pointer(&data)))
	return data, status == 0 && data.Attributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_DEVICE) == 0
}

func changeTime(path string, info fs.FileInfo) int64 {
	if info.Mode().IsRegular() {
		if data, ok := fileAttributes(path); ok {
			return data.Changed.Nanoseconds()
		}
	}
	return 0
}

// For Codex and Claude, which have no per-file sidecar dependencies, a
// single attributes query replaces the usual Lstat on cache hits. Cache
// misses still take the full path checks and file identity verification.
func quickLogStamp(path string) string {
	if data, ok := fileAttributes(path); ok {
		return formatVersion(data.Size, data.Written.Nanoseconds(), data.Changed.Nanoseconds(), nil, 0)
	}
	return ""
}
