package app

import (
	"context"
	"github.com/Zker67/pro-memory/internal/historysource"
)

func SuggestedSourceRoots(host string) []string {
	return historysource.SuggestedRoots(host)
}

// Outside initial setup, discovery only proposes paths for the settings editor.
func FindLocalSources(ctx context.Context) (map[string]string, error) {
	return historysource.FindLocalSources(ctx)
}
