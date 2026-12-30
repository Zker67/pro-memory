package nativememory

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkDiscoverAuto(b *testing.B) {
	for _, populated := range []bool{false, true} {
		name := "empty"
		if populated {
			name = "populated"
		}
		b.Run(name, func(b *testing.B) {
			home := b.TempDir()
			project := filepath.Join(home, "dev", "workspace", "project")
			if err := os.MkdirAll(project, 0700); err != nil {
				b.Fatal(err)
			}
			if populated {
				for _, file := range []string{".codex/memories/MEMORY.md", ".codex/memories/memory_summary.md", ".codex/rules/default.rules", ".grok/memory/MEMORY.md", ".hermes/memories/USER.md", ".openclaw/workspace/MEMORY.md", ".config/alma/MEMORY.md", "dev/workspace/project/AGENTS.md"} {
					path := filepath.Join(home, file)
					if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
						b.Fatal(err)
					}
					if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
						b.Fatal(err)
					}
				}
			}
			in := DiscoveryInput{Home: home, ProjectRoot: project, AutoOnly: true}
			for _, mode := range []struct {
				name  string
				limit int
			}{{"uncached", 0}, {"cached", 128}} {
				b.Run(mode.name, func(b *testing.B) {
					for range b.N {
						page, err := discover(context.Background(), in, mode.limit)
						if err != nil || populated && len(page.Items) < 7 {
							b.Fatal(page, err)
						}
					}
				})
			}
		})
	}
}
