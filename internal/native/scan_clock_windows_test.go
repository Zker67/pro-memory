//go:build windows

package native

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkIdlePrimaryStamp(b *testing.B) {
	root := b.TempDir()
	paths := make([]string, 256)
	for i := range paths {
		p := filepath.Join(root, fmt.Sprintf("rollout-%d.jsonl", i))
		if err := os.WriteFile(p, []byte("{}\n"), 0600); err != nil {
			b.Fatal(err)
		}
		info, err := os.Lstat(p)
		if err != nil || quickLogStamp(p) == "" || quickLogStamp(p) != stamp("codex", root, p, info) {
			b.Fatal("clock mismatch", err)
		}
		paths[i] = p
	}
	b.Run("size-time", func(b *testing.B) {
		for b.Loop() {
			for _, path := range paths {
				info, err := os.Lstat(path)
				if err != nil {
					b.Fatal(err)
				}
				_ = fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())
			}
		}
	})
	b.Run("change-time", func(b *testing.B) {
		for b.Loop() {
			for _, path := range paths {
				if quickLogStamp(path) == "" {
					b.Fatal("missing change clock")
				}
			}
		}
	})
}
