package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/hook"
	"github.com/Zker67/pro-memory/internal/llm"
	"github.com/Zker67/pro-memory/internal/redact"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/syncer"
)

type syncProjectError struct {
	ProjectKey string `json:"project_key"`
	Project    string `json:"project"`
	Kind       string `json:"kind"`
	Error      string `json:"error"`
	Source     string `json:"source,omitempty"`
	CursorID   int64  `json:"cursor_id,omitempty"`
}

type syncWorker struct {
	st                 *store.Store
	cons               *llm.Consolidator
	lock               *syncer.Lock
	background, dryRun bool
	cooldown           int
	messages           int
	splits             int
	sizeSplits         int
	scheduled          collector.ScheduledPrompts
	filtered           int
	summaries          []llm.ApplySummary
	failures           []syncProjectError
}

func (w *syncWorker) recordFailure(group []collector.Message, err error) {
	proj := group[0].Project
	kind := "llm_error"
	switch {
	case llm.IsParseError(err):
		kind = "parse_error"
	case llm.IsTruncated(err):
		kind = "output_truncated"
	case llm.IsQuotaError(err):
		kind = "quota_error"
	case llm.IsContextLengthError(err):
		kind = "context_length"
	}
	detail := redact.Sanitize(err.Error())
	source, cursorID := group[0].Source, group[0].CursorID
	if llm.IsContentRejection(err) {
		kind = "content_rejection"
		detail = "provider rejected consolidation input"
	}
	mode := "background"
	if !w.background {
		mode = "foreground"
		w.failures = append(w.failures, syncProjectError{
			ProjectKey: proj.Key, Project: proj.Name, Kind: kind, Error: detail,
			Source: source, CursorID: cursorID,
		})
	}
	if w.dryRun {
		return
	}
	_ = w.st.SetWatermark(syncer.LastSyncErrorKey, fmt.Sprintf("project=%s (%s): %s", proj.Name, kind, detail))
	_ = w.st.SetWatermark(syncer.LastSyncErrorAtKey, strconv.FormatInt(time.Now().Unix(), 10))
	syncer.AppendSyncLog(w.st.HomeDir(), syncer.SyncLogEntry{
		Level: "error", Mode: mode, ProjectKey: proj.Key, Project: proj.Name,
		Kind: kind, Messages: len(group), Detail: detail, Source: source, CursorID: cursorID,
	})
}

// process returns a shared failure to the round scheduler. Input-specific
// failures stay in the durable queue and do not interrupt sibling projects.
func (w *syncWorker) process(job store.SyncJob) error {
	var group []collector.Message
	if err := json.Unmarshal(job.Messages, &group); err != nil || len(group) == 0 {
		return fmt.Errorf("invalid sync job %d", job.ID)
	}
	// Jobs persisted before filtering was enabled bypass the source collectors.
	kept := group[:0]
	for _, msg := range group {
		matched := w.scheduled.Matches(msg.SessionKey, msg.Role, msg.Text)
		if msg.Source == collector.WakeSourceName {
			matched = w.scheduled.MatchesWake(msg.SessionKey, msg.AgentID, msg.Role, msg.Text)
		}
		if matched {
			w.filtered++
			continue
		}
		kept = append(kept, msg)
	}
	group = kept
	if len(group) == 0 {
		if w.dryRun {
			return nil
		}
		return w.st.FinishSyncJob(job.ID)
	}
	w.messages += len(group)
	return w.processGroup(job, group)
}

func (w *syncWorker) processGroup(job store.SyncJob, group []collector.Message) error {
	proj := group[0].Project
	_, summary, err := w.cons.ConsolidateMessages(context.Background(), proj, group, w.dryRun)
	if w.lock != nil {
		_ = w.lock.Touch()
	}
	if err != nil {
		if !w.dryRun && len(group) > 1 && llm.IsInputError(err) && !llm.IsQuotaError(err) {
			switch {
			case llm.IsContentRejection(err):
				w.splits++
				return w.splitRejectedGroup(job, group)
			case llm.IsContextLengthError(err), llm.IsTruncated(err):
				// Retrying the same oversized group consumes the same budget.
				w.sizeSplits++
				return w.splitRejectedGroup(job, group)
			}
		}
		w.recordFailure(group, err)
		if !llm.IsInputError(err) {
			return fmt.Errorf("consolidate project %s: %w", proj.Name, err)
		}
		if w.dryRun {
			return nil
		}
		retryAt := int64(-1)
		if !llm.IsContentRejection(err) && job.Failures+1 < maxSyncFailures {
			retryAt = time.Now().Add(retryDelay(w.cooldown, job.Failures+1)).Unix()
		}
		return w.st.FailSyncJob(job.ID, retryAt)
	}
	if !w.background {
		w.summaries = append(w.summaries, summary)
	}
	if w.dryRun {
		return nil
	}
	if err := w.st.FinishSyncJob(job.ID); err != nil {
		return err
	}
	return w.st.SetWatermark(hook.LastSyncWatermarkKey, strconv.FormatInt(time.Now().Unix(), 10))
}

// Bisect only between normalized messages. Never rewrite a rejected message
// or split its text. A shared failure leaves unfinished children recoverable.
func (w *syncWorker) splitRejectedGroup(parent store.SyncJob, group []collector.Message) error {
	mid := len(group) / 2
	halves := [][]collector.Message{group[:mid], group[mid:]}
	children := make([]store.SyncJob, len(halves))
	for i, half := range halves {
		data, err := json.Marshal(half)
		if err != nil {
			return err
		}
		children[i] = store.SyncJob{Source: parent.Source, Messages: data}
	}
	if err := w.st.SplitSyncJob(parent, children); err != nil {
		return err
	}
	for i, child := range children {
		if err := w.processGroup(child, halves[i]); err != nil {
			return err
		}
	}
	return nil
}
