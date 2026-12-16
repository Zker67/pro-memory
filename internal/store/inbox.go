package store

import (
	"encoding/json"
	"fmt"
)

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
		var j SyncJobInfo
		var blob []byte
		if err := rows.Scan(&j.ID, &j.Source, &blob, &j.Failures, &j.RetryAt); err != nil {
			return nil, err
		}
		j.Paused = j.RetryAt < 0
		var msgs []struct {
			Project struct {
				Name string `json:"name"`
				Key  string `json:"key"`
			} `json:"project"`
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
		}
		out = append(out, j)
	}
	return out, rows.Err()
}
