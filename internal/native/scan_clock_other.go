//go:build !windows && !linux && !darwin

package native

import "io/fs"

func changeTime(_ string, _ fs.FileInfo) int64 { return 0 }
