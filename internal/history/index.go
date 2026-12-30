package history

import (
	"context"
	"maps"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
)

// Roots returns just the current local collection grants, never credentials.
func Roots(home string) (map[string]string, error) {
	cfg, err := config.Load(home)
	if err != nil || !cfg.Service.Enabled {
		return nil, err
	}
	return cfg.Collector.ActiveRoots(), nil
}

// RefreshIndex runs after collection. A separate connection keeps the
// initial snapshot off the watcher and workbench's single-connection stores.
func RefreshIndex(ctx context.Context, home string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	roots, err := Roots(home)
	if err != nil || len(roots) == 0 {
		return err
	}
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		return err
	}
	defer st.Close()
	return st.RefreshHistoryIndex(ctx)
}

// Keep text searches off the workbench's single connection and out of the
// extraction path. Drop the entire result if authorization changed mid-read.
func ReadIndex[T any](ctx context.Context, home string, query func(*store.Store, map[string]string) (T, error)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	roots, err := Roots(home)
	if err != nil {
		return zero, err
	}
	reader, err := store.OpenHistoryReader(home, config.StateDBPath(home))
	if err != nil {
		return zero, err
	}
	defer reader.Close()
	result, err := query(reader, roots)
	if err != nil {
		return zero, err
	}
	live, err := Roots(home)
	if err != nil {
		return zero, err
	}
	if !maps.Equal(roots, live) {
		return zero, store.ErrHistoryUnavailable
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	return result, nil
}
