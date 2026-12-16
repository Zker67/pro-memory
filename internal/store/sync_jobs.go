package store

import (
	"database/sql"
	"fmt"
	"strconv"
	"time"
)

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
	err = tx.QueryRow(`DELETE FROM sync_jobs WHERE id=? AND messages=? RETURNING id`, parent.ID, parent.Messages).Scan(&removed)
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

func (s *Store) ResumeSyncJobs(source string) error {
	_, err := s.db.Exec(`UPDATE sync_jobs SET failures=0,retry_at=0 WHERE `+syncJobScope+
		` AND retry_at<>0`, source, source)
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
