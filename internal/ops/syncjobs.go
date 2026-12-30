package ops

import (
	"fmt"
	"strings"

	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/syncer"
)

// DropPausedSyncJob deletes one paused batch, records a job_dropped audit line in
// sync.log, and clears the stale last-error marker once no batch is left. mode
// is "foreground" for the CLI and "gui" for the desktop app.
func DropPausedSyncJob(st *store.Store, id int64, mode string) (store.SyncJobInfo, error) {
	if id <= 0 {
		return store.SyncJobInfo{}, fmt.Errorf("invalid sync job id %d", id)
	}
	// A running request is already marked for review in case of a crash.
	// Hold the same lock as dispatch until deletion and audit are complete.
	lock, err := syncer.AcquireLock(st.HomeDir())
	if err != nil {
		return store.SyncJobInfo{}, err
	}
	defer lock.Release()
	job, err := st.DropPausedSyncJob(id)
	if err != nil {
		return job, err
	}
	syncer.AppendSyncLog(st.HomeDir(), syncer.SyncLogEntry{
		Level: "info", Mode: mode, Kind: "job_dropped", Project: strings.Join(job.Projects, ","),
		Messages: job.Messages, Source: job.Source, CursorID: job.CursorID,
		Detail: fmt.Sprintf("dropped paused sync job %d after %d failures", job.ID, job.Failures),
	})
	if stats, err := st.Stats(""); err == nil && stats.PausedSyncJobs == 0 && stats.PendingSyncJobs == 0 {
		_ = st.DeleteWatermark(syncer.LastSyncErrorKey)
		_ = st.DeleteWatermark(syncer.LastSyncErrorAtKey)
	}
	return job, nil
}
