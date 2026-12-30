package app

import (
	"context"

	"github.com/Zker67/pro-memory/internal/historysource"
	"github.com/Zker67/pro-memory/internal/store"
)

type HistoryActions = historysource.HistoryActions

func (s *Service) HistoryActions(ctx context.Context, t HistoryThread) (HistoryActions, error) {
	return readHistory(ctx, s, func(reader *store.Store, roots map[string]string) (HistoryActions, error) {
		a, err := historysource.Actions(ctx, reader, roots, t)
		if link := historysource.BackupLink(a); link != "" {
			// The desktop menu offers a warned copy only, never a launch.
			a.ResumeLink = link
		}
		return a, err
	})
}
