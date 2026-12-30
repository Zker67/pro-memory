package historysource

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"

	"github.com/Zker67/pro-memory/internal/native"
)

// SQLite clients can modify a session without writing the main database.
func liveHistoryStamp(dir *os.Root, rel string, info os.FileInfo) string {
	stamp := FileStamp(info)
	switch strings.ToLower(filepath.Ext(rel)) {
	case ".sqlite", ".sqlite3", ".db", ".vscdb":
		if wal, err := sourceStat(dir, rel+"-wal"); err == nil {
			stamp += ":" + FileStamp(wal)
		} else if !errors.Is(err, os.ErrNotExist) {
			return ""
		}
	}
	return stamp
}

// FileStamp identifies a scanned file by size and modification time.
func FileStamp(info os.FileInfo) string {
	return fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())
}

// SafeName rejects control characters, traversal and memory storage paths.
func SafeName(name string) bool {
	if strings.ContainsFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
		return false
	}
	for _, part := range strings.Split(filepath.ToSlash(name), "/") {
		if part == ".." || strings.EqualFold(part, ".pro-memory") || strings.EqualFold(part, ".ai_memory") {
			return false
		}
	}
	return true
}

func openHistoryRoot(root string) (*os.Root, error) {
	if !SafeName(root) || !native.LocalDirectory(root) {
		return nil, os.ErrPermission
	}
	return os.OpenRoot(root)
}

// Root confines lookups even if a component is replaced concurrently.
// Also reject links pointing inside the root: the scanner does not follow them.
func sourceStat(root *os.Root, name string) (os.FileInfo, error) {
	if !filepath.IsLocal(name) || filepath.Clean(name) != name || !SafeName(name) {
		return nil, os.ErrPermission
	}
	path := ""
	var info os.FileInfo
	for _, part := range strings.Split(filepath.ToSlash(name), "/") {
		path = filepath.Join(path, part)
		var err error
		info, err = root.Lstat(path)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, os.ErrPermission
		}
	}
	if !info.Mode().IsRegular() {
		return nil, os.ErrPermission
	}
	return info, nil
}

// SamePath compares already-cleaned paths using local case rules.
func SamePath(a, b string) bool {
	return a == b || runtime.GOOS == "windows" && strings.EqualFold(a, b)
}

// Recheck identity after opening a file inside the authorized directory.
func openCheckedFile(root *os.Root, rel string, info os.FileInfo) (*os.File, error) {
	file, err := root.Open(rel)
	if err != nil {
		return nil, err
	}
	current, err := file.Stat()
	if err != nil || !os.SameFile(info, current) || current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()) {
		file.Close()
		return nil, os.ErrInvalid
	}
	return file, nil
}
