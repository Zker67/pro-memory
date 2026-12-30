package store

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/nativeclaim"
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
	nativeRows    []nativeclaim.Row
	Hidden        bool   `json:"-"`
	FailureKind   string `json:"failure_kind,omitempty"`
}

// ListSyncJobsFor masks content from withdrawn directories, while preserving
// a durable batch ID so the owner can still identify and discard a paused job.
func (s *Store) ListSyncJobsFor(roots map[string]string, limit int) ([]SyncJobInfo, error) {
	return s.listSyncJobs(roots, limit, nil, nil)
}

// ListSyncJobs lists the staged batches, paused ones first, without touching them.
func (s *Store) ListSyncJobs(limit int) ([]SyncJobInfo, error) {
	return s.currentSyncJobs(limit, nil)
}

// CLI previews and deletion receipts have no caller-provided grant snapshot.
// Check both sides of the read just as the workbench does for ListSyncJobsFor.
func (s *Store) currentSyncJobs(limit int, id *int64) ([]SyncJobInfo, error) {
	grants := func() (map[string]string, []config.FolderRule, error) {
		cfg, err := config.Load(s.HomeDir())
		if err != nil || !cfg.Service.Enabled {
			return nil, nil, err
		}
		return cfg.Collector.ActiveRoots(), cfg.FolderRules, nil
	}
	roots, rules, err := grants()
	if err != nil {
		return nil, err
	}
	out, err := s.listSyncJobs(roots, limit, id, nil, rules...)
	if err != nil {
		return nil, err
	}
	live, liveRules, err := grants()
	if err != nil {
		return nil, err
	}
	if !maps.Equal(roots, live) || !slices.Equal(rules, liveRules) {
		return nil, ErrHistoryUnavailable
	}
	return out, nil
}

// FailureLookup resolves a fixed diagnostic kind before the source cursor
// and project are hidden. Never include message text or log details.
type FailureLookup func(source, project string, cursor int64, count int) string

func (s *Store) ListSyncJobsWithDiagnostics(roots map[string]string, limit int, lookup FailureLookup, rules ...config.FolderRule) ([]SyncJobInfo, error) {
	return s.listSyncJobs(roots, limit, nil, lookup, rules...)
}

func (s *Store) listSyncJobs(roots map[string]string, limit int, id *int64, lookup FailureLookup, rules ...config.FolderRule) ([]SyncJobInfo, error) {
	if limit <= 0 {
		limit = 200
	}
	query := "SELECT id, source, messages, failures, retry_at FROM sync_jobs"
	var args []any
	if id != nil {
		query += " WHERE id = ?"
		args = append(args, *id)
	}
	rows, err := s.db.Query(query+" ORDER BY (retry_at < 0) DESC, id LIMIT ?", append(args, limit)...)
	if err != nil {
		return nil, fmt.Errorf("list sync jobs: %w", err)
	}
	defer rows.Close()
	var out []SyncJobInfo
	for rows.Next() {
		j, err := scanSyncJobInfo(rows, roots, lookup, config.Config{FolderRules: rules})
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	groups := make([][]nativeclaim.Row, len(out))
	for i := range out {
		groups[i] = out[i].nativeRows
		out[i].nativeRows = nil
	}
	changed, err := s.changedNativeJobs(groups)
	if err != nil {
		return nil, err
	}
	blocked, err := s.RestrictedNativeGroups(groups, rules)
	if err != nil {
		return nil, err
	}
	for i := range blocked {
		out[i].hide("目录已关闭提炼，内容已隐藏")
	}
	for i := range changed {
		out[i].hide("会话已撤回或变更，内容已隐藏")
	}
	return out, nil
}

func (j *SyncJobInfo) hide(reason string) {
	j.Projects = nil
	j.Hidden = true
	j.Preview = reason
	j.CursorID, j.CursorSource, j.CursorProject = 0, "", ""
	j.nativeRows = nil
}

func scanSyncJobInfo(row interface{ Scan(...any) error }, roots map[string]string, lookup FailureLookup, cfg config.Config) (SyncJobInfo, error) {
	var j SyncJobInfo
	var blob []byte
	if err := row.Scan(&j.ID, &j.Source, &blob, &j.Failures, &j.RetryAt); err != nil {
		return j, err
	}
	j.Paused = j.RetryAt < 0
	var msgs []struct {
		Host    string `json:"agent_id"`
		Root    string `json:"origin_root"`
		Project struct {
			Name string `json:"name"`
			Key  string `json:"key"`
			Root string `json:"root"`
		} `json:"project"`
		NativeRows []nativeclaim.Row `json:"native_rows,omitempty"`
		Session    string            `json:"session_key"`
		Role       string            `json:"role"`
		Text       string            `json:"text"`
		CursorID   int64             `json:"cursor_id"`
		Source     string            `json:"source"`
	}
	if json.Unmarshal(blob, &msgs) == nil {
		j.Messages = len(msgs)
		if len(msgs) > 0 {
			// Used only to match a paused batch with its diagnostic.
			j.CursorID = msgs[0].CursorID
			j.CursorSource = msgs[0].Source
			j.CursorProject = msgs[0].Project.Key
			if j.Paused && lookup != nil {
				j.FailureKind = lookup(j.CursorSource, j.CursorProject, j.CursorID, j.Messages)
			}
		}
		seen := map[string]bool{}
		for _, m := range msgs {
			// A staged batch may mix native and legacy streams. Apply the
			// worker's account check to every message before showing any preview.
			if _, ok := config.ResolveJobSource(roots, m.Source, m.Host, m.Root); !ok {
				j.hide("来源已停用、撤权或归属不明，内容已隐藏")
				return j, nil
			}
			if m.Source == "native" {
				j.nativeRows = append(j.nativeRows, nativeclaim.Sources(m.NativeRows, m.CursorID, m.Host, m.Root, m.Session, m.Project.Root, m.Role, m.Text)...)
			}
			if m.Source != "native" && cfg.FolderMode(m.Project.Root) != "normal" {
				j.hide("目录已关闭提炼，内容已隐藏")
				return j, nil
			}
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
	jobs, err := s.currentSyncJobs(1, &id)
	if err != nil {
		return SyncJobInfo{}, err
	}
	if len(jobs) == 0 {
		return SyncJobInfo{}, fmt.Errorf("sync job %d not found", id)
	}
	return jobs[0], nil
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
