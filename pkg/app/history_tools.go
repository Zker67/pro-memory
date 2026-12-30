package app

import (
	"context"

	"github.com/Zker67/pro-memory/internal/historysource"
	"github.com/Zker67/pro-memory/internal/native"
	"github.com/Zker67/pro-memory/internal/store"
)

// Only fixed categories and counts leave the local reader.
type HistoryToolSummary = native.ToolSummary

func HistoryToolsSupported(host string) bool {
	return historysource.ToolsSupported(host)
}

// HistoryTools is an explicit workbench action for one authorized session.
func (s *Service) HistoryTools(ctx context.Context, t HistoryThread) (HistoryToolSummary, error) {
	ctx, cancel := context.WithTimeout(ctx, historysource.ToolsTimeout)
	defer cancel()
	return readHistory(ctx, s, func(reader *store.Store, roots map[string]string) (HistoryToolSummary, error) {
		return historysource.Tools(ctx, reader, roots, t)
	})
}
