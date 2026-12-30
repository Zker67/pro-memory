package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"time"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/nativeclaim"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

type syncInputs struct {
	st              *store.Store
	cfg             config.Config
	scheduled       collector.ScheduledPrompts
	limit, graceSec int
}

func (in syncInputs) fetch() ([]collector.Message, []store.NativeMessage, error) {
	roots := in.cfg.Collector.ExtractRoots()
	rows, err := in.st.NativeBatch(roots, in.limit, in.graceSec, in.cfg.FolderRules...)
	if err != nil {
		return nil, nil, err
	}
	msgs := make([]collector.Message, 0, len(rows))
	resolved := map[string]project.Identity{}
	c := in.cfg.Collector
	for i, m := range rows {
		clean, ok := collector.PrepareForConsolidation(m.Role, m.Body)
		if !ok || in.scheduled.Matches(m.Session, m.Role, clean) || !filepath.IsAbs(m.CWD) ||
			m.Subagent && c.SkipSubagents || c.MaxMessageAgeDays > 0 && time.Now().Unix()-m.TS > int64(c.MaxMessageAgeDays)*86400 {
			rows[i].Status = "filtered"
			continue
		}
		p, found := resolved[m.CWD]
		if !found {
			p = project.Resolve(m.CWD)
			rec, err := in.st.GetProjectByKey(p.Key)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, nil, err
			}
			if err == nil && (rec.Role == project.RoleReference || rec.Status == project.StatusArchived) {
				p = project.Identity{}
			}
			resolved[m.CWD] = p
		}
		if p.Key == "" {
			rows[i].Status = "filtered"
			continue
		}
		row := nativeclaim.Row{ID: m.ID, Revision: m.Revision,
			Digest: nativeclaim.Material(m.Host, m.Root, m.Session, m.CWD, m.Role, m.Body, m.Subagent, m.Files)}
		msgs = append(msgs, collector.Message{Source: "native", OriginRoot: m.Root, CursorID: m.ID, NativeRows: []nativeclaim.Row{row},
			SessionKey: m.Session, AgentID: m.Host, Project: p, Role: m.Role, Text: clean, Timestamp: m.TS, ModifiedFiles: m.Files})
	}
	msgs = collector.NormalizeMessages(msgs, c.FinalAssistantOnly)
	// A normalized turn can own multiple user inputs or file changes from
	// earlier assistant turns. Only those receipts belong to the staged job.
	owned := make(map[int64]bool, len(rows))
	for _, msg := range msgs {
		for _, row := range msg.NativeRows {
			owned[row.ID] = true
		}
	}
	for i := range rows {
		if !owned[rows[i].ID] {
			rows[i].Status = "filtered"
		}
	}
	return msgs, rows, nil
}

func projectJobs(msgs []collector.Message) ([]store.SyncJob, error) {
	grouped := collector.GroupByProject(msgs)
	keys := make([]string, 0, len(grouped))
	for key := range grouped {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	jobs := make([]store.SyncJob, 0, len(keys))
	for _, key := range keys {
		group := grouped[key]
		source := group[0].Source
		for _, m := range group[1:] {
			if m.Source != group[0].Source {
				source = "auto"
				break
			}
		}
		data, err := json.Marshal(group)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, store.SyncJob{Source: source, Messages: data})
	}
	return jobs, nil
}

type syncBatch struct {
	jobs     []store.SyncJob
	captures int
}

// Recover unfinished groups before taking more messages from native history.
func (in syncInputs) next(minRequired int, dryRun bool) (syncBatch, error) {
	// The watcher can finish a streaming revision between fetch and claim.
	// Re-read both the durable jobs and current revisions. Never dispatch
	// the stale group, and do not leave unrelated projects waiting a full tick.
	for attempt := 0; ; attempt++ {
		batch, err := in.claimBatch(minRequired, dryRun)
		if !errors.Is(err, store.ErrNativeConflict) || attempt >= 2 {
			return batch, err
		}
	}
}

func (in syncInputs) claimBatch(minRequired int, dryRun bool) (syncBatch, error) {
	jobs, err := in.st.DueSyncJobs("auto", time.Now().Unix(), in.limit)
	if err != nil || len(jobs) > 0 {
		return syncBatch{jobs: jobs}, err
	}
	msgs, rows, err := in.fetch()
	if err != nil || len(rows) == 0 || (len(msgs) > 0 && len(rows) < min(minRequired, in.limit)) {
		return syncBatch{}, err
	}
	jobs, err = projectJobs(msgs)
	if err != nil {
		return syncBatch{}, err
	}
	if !dryRun {
		if err := in.st.StageNativeJobs(jobs, rows); err != nil {
			return syncBatch{}, fmt.Errorf("stage sync batch: %w", err)
		}
	}
	return syncBatch{jobs: jobs, captures: len(rows)}, nil
}

// A completed round may leave a short tail below the initial trigger threshold.
func (in syncInputs) nextRun(fullRound bool) (time.Time, bool, error) {
	next, err := in.st.NextSyncJob("auto")
	if err != nil {
		return time.Time{}, false, err
	}
	if fullRound {
		_, rows, err := in.fetch()
		if err != nil {
			return time.Time{}, false, err
		}
		if len(rows) > 0 {
			return time.Time{}, true, nil
		}
	}
	return time.Unix(next, 0), next >= 0, nil
}

const maxSyncFailures = 3

func retryDelay(cooldownSeconds, failures int) time.Duration {
	base := max(1, cooldownSeconds)
	return time.Duration(base<<(failures-1)) * time.Second
}
