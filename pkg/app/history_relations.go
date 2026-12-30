package app

import (
	"context"

	"github.com/Zker67/pro-memory/internal/store"
)

type HistoryRelation = store.HistoryRelation

func (s *Service) HistoryRelations(ctx context.Context, t HistoryThread) ([]HistoryRelation, error) {
	return readHistory(ctx, s, func(st *store.Store, roots map[string]string) ([]HistoryRelation, error) {
		return st.HistoryRelations(ctx, roots, t)
	})
}

func (s *Service) ResolveHistoryRelation(ctx context.Context, t HistoryThread, r HistoryRelation) (HistoryThread, error) {
	return readHistory(ctx, s, func(st *store.Store, roots map[string]string) (HistoryThread, error) {
		return st.ResolveHistoryRelation(ctx, roots, t, r)
	})
}
