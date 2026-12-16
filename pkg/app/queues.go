package app

import (
	"github.com/Zker67/pro-memory/internal/ops"
	"github.com/Zker67/pro-memory/internal/store"
)

// Queue entries the organize page lists.
type (
	PendingCapture = store.PendingCapture
	SyncJobInfo    = store.SyncJobInfo
)

// PendingCaptures lists the captures waiting for the next sync, newest first (read only).
func (s *Service) PendingCaptures(limit int) ([]PendingCapture, error) {
	return s.st.ListPendingCaptures(limit)
}

// SyncJobs lists the staged consolidation batches, paused first (read only).
func (s *Service) SyncJobs(limit int) ([]SyncJobInfo, error) { return s.st.ListSyncJobs(limit) }

// DropPausedSyncJob deletes one paused batch (queued batches are refused) and records it in sync.log.
func (s *Service) DropPausedSyncJob(id int64) (SyncJobInfo, error) {
	return ops.DropPausedSyncJob(s.st, id, "gui")
}
