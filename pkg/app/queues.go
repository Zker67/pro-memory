package app

import (
	"maps"
	"slices"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/ops"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/syncer"
)

const SyncJobNeedsReview = store.SyncJobNeedsReview

// Queue entries the organize page lists.
type (
	PendingCapture = store.PendingCapture
	SyncJobInfo    = store.SyncJobInfo
)

func extractionRoots(home string) (map[string]string, []config.FolderRule, error) {
	cfg, err := config.Load(home)
	if err != nil || !cfg.Service.Enabled {
		return nil, nil, err
	}
	return cfg.Collector.ExtractRoots(), cfg.FolderRules, nil
}

// PendingCaptures lists the captures waiting for the next sync, newest first (read only).
func (s *Service) PendingCaptures(limit int) ([]PendingCapture, error) {
	roots, rules, err := extractionRoots(s.home)
	if err != nil || len(roots) == 0 {
		return nil, err
	}
	rows, err := s.st.ListNativePendingFor(roots, limit, rules...)
	if err != nil {
		return nil, err
	}
	live, liveRules, err := extractionRoots(s.home)
	if err != nil {
		return nil, err
	}
	if !maps.Equal(live, roots) || !slices.Equal(rules, liveRules) {
		return nil, ErrHistoryUnavailable
	}
	return rows, nil
}

// SyncJobs lists the staged consolidation batches, paused first (read only).
func (s *Service) SyncJobs(limit int) ([]SyncJobInfo, error) {
	roots, rules, err := extractionRoots(s.home)
	if err != nil {
		return nil, err
	}
	var kinds map[syncer.FailureTarget]string
	jobs, err := s.st.ListSyncJobsWithDiagnostics(roots, limit, func(source, project string, cursor int64, count int) string {
		if kinds == nil {
			kinds = syncer.RecentFailureKinds(s.home)
		}
		return kinds[syncer.FailureTarget{Source: source, ProjectKey: project, CursorID: cursor, Messages: count}]
	}, rules...)
	if err != nil {
		return nil, err
	}
	live, liveRules, err := extractionRoots(s.home)
	if err != nil {
		return nil, err
	}
	if !maps.Equal(live, roots) || !slices.Equal(rules, liveRules) {
		return nil, ErrHistoryUnavailable
	}
	return jobs, nil
}

// DropPausedSyncJob deletes one paused batch (queued batches are refused) and records it in sync.log.
func (s *Service) DropPausedSyncJob(id int64) (SyncJobInfo, error) {
	return ops.DropPausedSyncJob(s.st, id, "gui")
}
