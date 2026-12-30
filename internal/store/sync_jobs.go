package store

import (
	"database/sql"
	"fmt"
	"strconv"
	"time"
)

// SyncJobNeedsReview is written before dispatch. A crash cannot distinguish
// "request never sent" from "model succeeded but acknowledgement was lost".
const SyncJobNeedsReview int64 = -2

// SyncJob holds one normalized project group. A negative retry_at pauses
// automatic attempts while retaining the original input for manual recovery.
type SyncJob struct {
	ID       int64
	Source   string
	Messages []byte
	Failures int
}

// StageSyncJobs transfers ownership of both input streams to durable jobs.
// A crash before commit leaves both cursors intact, after commit jobs survive.
func (s *Store) StageSyncJobs(jobs []SyncJob, captureIDs []int64, wakeID int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := insertSyncJobs(tx, jobs); err != nil {
		return err
	}
	if wakeID > 0 {
		_, err := tx.Exec(`INSERT INTO watermarks(source,cursor,updated_at) VALUES ('wake',?,?)
			ON CONFLICT(source) DO UPDATE SET cursor=excluded.cursor, updated_at=excluded.updated_at`,
			strconv.FormatInt(wakeID, 10), time.Now().Unix())
		if err != nil {
			return err
		}
	}
	for _, id := range captureIDs {
		if _, err := tx.Exec(`UPDATE capture_queue SET processed=1 WHERE id=?`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func insertSyncJobs(tx *sql.Tx, jobs []SyncJob) error {
	for i := range jobs {
		err := tx.QueryRow(`INSERT INTO sync_jobs(source,messages) VALUES (?,?) RETURNING id`,
			jobs[i].Source, jobs[i].Messages).Scan(&jobs[i].ID)
		if err != nil {
			return err
		}
	}
	return nil
}

// ClaimSyncJob atomically takes one due job. Compare the input as well as
// the ID because SQLite can reuse a deleted row ID.
func (s *Store) ClaimSyncJob(job SyncJob) error {
	return s.changeDueSyncJob(job, "UPDATE sync_jobs SET retry_at=?", SyncJobNeedsReview)
}

// DiscardDueSyncJob settles a completely filtered batch without claiming it.
// A stale worker must not remove a replacement job or another worker's claim.
func (s *Store) DiscardDueSyncJob(job SyncJob) error {
	return s.changeDueSyncJob(job, "DELETE FROM sync_jobs")
}

func (s *Store) changeDueSyncJob(job SyncJob, statement string, args ...any) error {
	args = append(args, job.ID, job.Source, job.Messages, job.Failures, time.Now().Unix())
	res, err := s.db.Exec(statement+` WHERE id=? AND source=? AND messages=?
		AND failures=? AND retry_at BETWEEN 0 AND ?`, args...)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return fmt.Errorf("sync job %d is no longer available", job.ID)
	}
	return nil
}

// SplitSyncJob commits both children before either is submitted. Inserting
// first also prevents SQLite from reusing the parent ID for a child.
func (s *Store) SplitSyncJob(parent SyncJob, children []SyncJob) error {
	if len(children) != 2 {
		return fmt.Errorf("expected two children for sync job %d", parent.ID)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := insertSyncJobs(tx, children); err != nil {
		return err
	}
	var removed int64
	err = tx.QueryRow(`DELETE FROM sync_jobs WHERE id=? AND messages=? AND retry_at=? RETURNING id`, parent.ID, parent.Messages, SyncJobNeedsReview).Scan(&removed)
	if err != nil {
		return fmt.Errorf("replace sync job %d: %w", parent.ID, err)
	}
	return tx.Commit()
}

const syncJobScope = `(?='auto' OR source=?)`

func (s *Store) DueSyncJobs(source string, now int64, limit int) ([]SyncJob, error) {
	rows, err := s.db.Query(`SELECT id,source,messages,failures FROM sync_jobs WHERE `+syncJobScope+
		` AND retry_at BETWEEN 0 AND ? ORDER BY id LIMIT ?`, source, source, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []SyncJob
	for rows.Next() {
		var job SyncJob
		if err := rows.Scan(&job.ID, &job.Source, &job.Messages, &job.Failures); err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	return jobs, rows.Err()
}

func (s *Store) NextSyncJob(source string) (int64, error) {
	var next int64
	err := s.db.QueryRow(`SELECT COALESCE(MIN(retry_at),-1) FROM sync_jobs WHERE `+syncJobScope+
		` AND retry_at>=0`, source, source).Scan(&next)
	return next, err
}

// Explicit bulk retries only include known failures. In-flight and uncertain
// outcomes require reconciliation before any further submission.
func (s *Store) ResumeSyncJobs(source string) error {
	_, err := s.db.Exec(`UPDATE sync_jobs SET failures=0,retry_at=0 WHERE `+syncJobScope+
		` AND retry_at<>0 AND retry_at<>?`, source, source, SyncJobNeedsReview)
	return err
}

// ReleaseSyncJob restores a definitively rejected request without consuming
// the input-specific retry budget. The scheduler counts service outages.
func (s *Store) ReleaseSyncJob(id int64) error {
	_, err := s.db.Exec(`UPDATE sync_jobs SET retry_at=0 WHERE id=? AND retry_at=?`, id, SyncJobNeedsReview)
	return err
}

func (s *Store) FailSyncJob(id, retryAt int64) error {
	_, err := s.db.Exec(`UPDATE sync_jobs SET failures=failures+1,retry_at=? WHERE id=?`, retryAt, id)
	return err
}

func (s *Store) FinishSyncJob(id int64) error {
	_, err := s.db.Exec(`DELETE FROM sync_jobs WHERE id=?`, id)
	return err
}
