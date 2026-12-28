package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Zker67/pro-memory/internal/redact"
)

// syncJobPreviewRunes caps the redacted first-message preview of a batch.
const syncJobPreviewRunes = 200

// PendingCapture is a capture waiting in the queue for the next sync.
type PendingCapture struct {
	ID          int64  `json:"id"`
	Host        string `json:"host"`
	ProjectKey  string `json:"project_key"`
	ProjectName string `json:"project_name"`
	Role        string `json:"role"`
	Text        string `json:"text"`
	CreatedAt   int64  `json:"created_at"`
}

// ListPendingCaptures lists the unprocessed captures, newest first, without taking them.
func (s *Store) ListPendingCaptures(limit int) ([]PendingCapture, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.db.Query(`SELECT id, host, project_key, project_name, role, text, created_at
		FROM capture_queue WHERE processed = 0 ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("list captures: %w", err)
	}
	defer rows.Close()
	var out []PendingCapture
	for rows.Next() {
		var c PendingCapture
		if err := rows.Scan(&c.ID, &c.Host, &c.ProjectKey, &c.ProjectName, &c.Role, &c.Text, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SyncJobInfo describes a staged consolidation batch: how many messages it holds and for which
// projects, how often it failed, and when it runs again (Paused when it waits for a manual resume).
type SyncJobInfo struct {
	ID       int64    `json:"id"`
	Source   string   `json:"source"`
	Messages int      `json:"messages"`
	Projects []string `json:"projects"`
	Failures int      `json:"failures"`
	RetryAt  int64    `json:"retry_at"`
	Paused   bool     `json:"paused"`
	// Preview is the redacted, whitespace-collapsed first message; CursorID locates it in its source.
	Preview  string `json:"preview,omitempty"`
	CursorID int64  `json:"cursor_id,omitempty"`
	// The first message identifies its own stream, including within mixed-source jobs.
	CursorSource  string `json:"-"`
	CursorProject string `json:"-"`
	FailureKind   string `json:"failure_kind,omitempty"`
}

// ListSyncJobs lists the staged batches, paused ones first, without touching them.
func (s *Store) ListSyncJobs(limit int) ([]SyncJobInfo, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.db.Query(`SELECT id, source, messages, failures, retry_at FROM sync_jobs
		ORDER BY (retry_at < 0) DESC, id LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("list sync jobs: %w", err)
	}
	defer rows.Close()
	var out []SyncJobInfo
	for rows.Next() {
		j, err := scanSyncJobInfo(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func scanSyncJobInfo(row interface{ Scan(...any) error }) (SyncJobInfo, error) {
	var j SyncJobInfo
	var blob []byte
	if err := row.Scan(&j.ID, &j.Source, &blob, &j.Failures, &j.RetryAt); err != nil {
		return j, err
	}
	j.Paused = j.RetryAt < 0
	var msgs []struct {
		Project struct {
			Name string `json:"name"`
			Key  string `json:"key"`
		} `json:"project"`
		Text     string `json:"text"`
		CursorID int64  `json:"cursor_id"`
		Source   string `json:"source"`
	}
	if json.Unmarshal(blob, &msgs) == nil {
		j.Messages = len(msgs)
		seen := map[string]bool{}
		for _, m := range msgs {
			name := m.Project.Name
			if name == "" {
				name = m.Project.Key
			}
			if name != "" && !seen[name] {
				seen[name] = true
				j.Projects = append(j.Projects, name)
			}
		}
		if len(msgs) > 0 {
			j.Preview = syncJobPreview(msgs[0].Text)
			j.CursorID = msgs[0].CursorID
			j.CursorSource = msgs[0].Source
			j.CursorProject = msgs[0].Project.Key
		}
	}
	return j, nil
}

func syncJobPreview(text string) string {
	text = strings.Join(strings.Fields(redact.Sanitize(text)), " ")
	if r := []rune(text); len(r) > syncJobPreviewRunes {
		return string(r[:syncJobPreviewRunes]) + "…"
	}
	return text
}

// GetSyncJob describes one staged batch without touching it.
func (s *Store) GetSyncJob(id int64) (SyncJobInfo, error) {
	j, err := scanSyncJobInfo(s.db.QueryRow(`SELECT id, source, messages, failures, retry_at FROM sync_jobs WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return j, fmt.Errorf("sync job %d not found", id)
	}
	return j, err
}

// DropPausedSyncJob deletes one paused batch and returns what it held. Queued
// or delayed batches are refused so a pending consolidation is never lost.
func (s *Store) DropPausedSyncJob(id int64) (SyncJobInfo, error) {
	j, err := s.GetSyncJob(id)
	if err != nil {
		return j, err
	}
	if !j.Paused {
		return j, fmt.Errorf("sync job %d is not paused; refusing to drop it", id)
	}
	res, err := s.db.Exec(`DELETE FROM sync_jobs WHERE id = ? AND retry_at < 0`, id)
	if err != nil {
		return j, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return j, fmt.Errorf("sync job %d changed before it could be dropped", id)
	}
	return j, nil
}
