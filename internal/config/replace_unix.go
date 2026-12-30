//go:build !windows

package config

import "os"

func replaceConfig(tmp, path string) error {
	return os.Rename(tmp, path)
}
