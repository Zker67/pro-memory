package app

import (
	"context"

	"github.com/Zker67/pro-memory/internal/history"
	"github.com/Zker67/pro-memory/internal/store"
)

type (
	HistoryFilter  = store.HistoryFilter
	HistoryThread  = store.HistoryThread
	HistoryPage    = store.HistoryPage
	HistoryMessage = store.HistoryMessage
	Transcript     = store.Transcript
)

const HistoryUnassigned = store.HistoryUnassigned

var ErrHistoryUnavailable = store.ErrHistoryUnavailable

func historyRoots(home string) (map[string]string, error) { return history.Roots(home) }

func readHistory[T any](ctx context.Context, s *Service, query func(*store.Store, map[string]string) (T, error)) (T, error) {
	return history.ReadIndex(ctx, s.home, query)
}

func (s *Service) History(ctx context.Context, filter HistoryFilter) (HistoryPage, error) {
	return readHistory(ctx, s, func(reader *store.Store, roots map[string]string) (HistoryPage, error) {
		return reader.History(ctx, roots, filter)
	})
}

func (s *Service) Transcript(ctx context.Context, thread HistoryThread, query string, anchor int64, offset, limit int) (Transcript, error) {
	return readHistory(ctx, s, func(reader *store.Store, roots map[string]string) (Transcript, error) {
		return reader.Transcript(ctx, roots, thread, query, anchor, offset, limit)
	})
}

// PromptTranscript returns a page of the user's own turns and its hit positions.
func (s *Service) PromptTranscript(ctx context.Context, thread HistoryThread, query string, anchor int64, offset, limit int) (Transcript, error) {
	return readHistory(ctx, s, func(reader *store.Store, roots map[string]string) (Transcript, error) {
		return reader.PromptTranscript(ctx, roots, thread, query, anchor, offset, limit)
	})
}

// SetHistoryFlags serializes the short write with this workbench's grant
// changes. Reload the persisted configuration to include changes from the CLI.
func (s *Service) SetHistoryFlags(ctx context.Context, t HistoryThread, favorite, pinned bool) error {
	s.cfgWrite.Lock()
	defer s.cfgWrite.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	roots, err := history.Roots(s.home)
	if err != nil {
		return err
	}
	return s.st.SetHistoryFlags(ctx, roots, t, favorite, pinned)
}
