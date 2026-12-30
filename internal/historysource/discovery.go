package historysource

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/native"
)

// FindLocalSources checks directory entries only. No transcript is opened.
func FindLocalSources(ctx context.Context) (map[string]string, error) {
	found := map[string]string{}
	for _, spec := range config.Sources() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		roots := SuggestedRoots(spec.ID)
		if spec.ID == "doubao" {
			for _, d := range roots {
				base := filepath.Clean(filepath.Join(d, "../../../../.."))
				if !native.LocalDirectory(base) {
					continue
				}
				items, _ := os.ReadDir(base)
				for _, profile := range items {
					if profile.IsDir() && strings.HasPrefix(profile.Name(), "Profile ") {
						roots = append(roots, filepath.Join(base, profile.Name(), ".doubao", "agent_mode", "workspace", ".sessions"))
					}
				}
			}
		}
		for _, root := range roots {
			if native.HasSourceFiles(ctx, spec.ID, root) {
				found[spec.ID] = root
				break
			}
		}
	}
	return found, ctx.Err()
}

// FreshProfile excludes an existing database with a temporarily missing
// config. Never infer permission to expand an older profile on recovery.
func FreshProfile(home string) bool {
	for _, path := range []string{config.ConfigPath(home), config.StateDBPath(home)} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			return false
		}
	}
	return true
}

// SetInitialRoots runs at setup, never on a hook or a lookup. The first
// matching local directory is the primary account. Additional accounts
// always keep their own explicit grant. Never replace a custom location.
func SetInitialRoots(ctx context.Context, cfg *config.Config) error {
	if cfg.Collector.Mode != "native" || !cfg.Service.Enabled {
		return nil
	}
	found, err := FindLocalSources(ctx)
	if err != nil {
		return err
	}
	for _, id := range config.SourceIDs() {
		if dir := found[id]; dir != "" && cfg.Collector.Roots[id] == "" && len(cfg.Collector.ExtraRoots[id]) == 0 {
			if err := cfg.SetKey("collector.root."+id, dir); err != nil {
				return err
			}
		}
	}
	return nil
}
