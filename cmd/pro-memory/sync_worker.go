package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/hook"
	"github.com/Zker67/pro-memory/internal/hostprompt"
	"github.com/Zker67/pro-memory/internal/llm"
	"github.com/Zker67/pro-memory/internal/nativeclaim"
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
	folderRules        []config.FolderRule
	scheduled          collector.ScheduledPrompts
	authorize          func([]collector.Message) bool
	filtered           int
	summaries          []llm.ApplySummary
	failures           []syncProjectError
}

func (w *syncWorker) recordFailure(group []collector.Message, err error) {
	proj := group[0].Project
	kind := "llm_error"
	switch {
	case errors.Is(err, llm.ErrAuthorizationRevoked):
		kind = "authorization_revoked"
	case errors.Is(err, llm.ErrApplyFailed):
		kind = "apply_failed"
	case llm.IsParseError(err):
		kind = "parse_error"
	case llm.IsTruncated(err):
		kind = "output_truncated"
	case llm.IsQuotaError(err):
		kind = "quota_error"
	case llm.IsContextLengthError(err):
		kind = "context_length"
	case !llm.IsProviderFailure(err):
		kind = "outcome_unknown"
	}
	detail := redact.Sanitize(err.Error())
	switch kind {
	case "outcome_unknown":
		detail = "model outcome unknown; review before resubmitting"
	case "apply_failed":
		detail = "model responded but local persistence failed; review before resubmitting"
	}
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
	blocked, err := w.restrictedFolders(group)
	if err != nil {
		return err
	}
	kept := group[:0]
	for i, msg := range group {
		if blocked[i] {
			w.filtered++
			continue
		}
		session := msg.SessionKey
		if msg.Source == "wake" { // Legacy queued jobs used a host prefix.
			session = strings.TrimPrefix(session, msg.AgentID+":")
		}
		if (msg.Role == "user" && hostprompt.AppGenerated(msg.Text)) || w.scheduled.Matches(session, msg.Role, msg.Text) {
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
		return w.st.DiscardDueSyncJob(job)
	}
	w.messages += len(group)
	return w.processGroup(job, group)
}

// Existing normalized turns can span several folders. Keep a whole turn
// private if any of its inputs is excluded, without dropping sibling turns.
func (w *syncWorker) restrictedFolders(group []collector.Message) (map[int]bool, error) {
	if len(w.folderRules) == 0 {
		return nil, nil
	}
	refs := make([][]nativeclaim.Row, len(group))
	for i, msg := range group {
		if msg.Source == "native" {
			refs[i] = nativeclaim.Sources(msg.NativeRows, msg.CursorID, msg.AgentID, msg.OriginRoot, msg.SessionKey, msg.Project.Root, msg.Role, msg.Text)
		}
	}
	blocked, err := w.st.RestrictedNativeGroups(refs, w.folderRules)
	if err != nil {
		return nil, err
	}
	cfg := config.Config{FolderRules: w.folderRules}
	for i, msg := range group {
		if msg.Source != "native" && cfg.FolderMode(msg.Project.Root) != "normal" {
			if blocked == nil {
				blocked = map[int]bool{}
			}
			blocked[i] = true
		}
	}
	return blocked, nil
}

func (w *syncWorker) processGroup(job store.SyncJob, group []collector.Message) error {
	proj := group[0].Project
	if !w.dryRun {
		if err := w.st.ClaimSyncJob(job); err != nil {
			return err
		}
	}
	allowed := func() bool { return w.authorize == nil || w.authorize(group) }
	if !allowed() {
		return w.pauseUnauthorized(job, group)
	}
	ctx := llm.WithRequestAuthorization(context.Background(), allowed)
	_, summary, err := w.cons.ConsolidateMessages(ctx, proj, group, w.dryRun)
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
		if errors.Is(err, llm.ErrAuthorizationRevoked) {
			return w.pauseUnauthorized(job, group)
		}
		w.recordFailure(group, err)
		if !llm.IsInputError(err) {
			// Only a definite rejection returns ownership to the retry loop.
			// Unknown outcomes and failed local writes retain the durable claim.
			if !w.dryRun && llm.IsProviderFailure(err) {
				if failErr := w.st.ReleaseSyncJob(job.ID); failErr != nil {
					return failErr
				}
			}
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
		w.recordFailure(group, llm.ErrApplyFailed)
		return fmt.Errorf("%w: finish sync job %d: %w", llm.ErrApplyFailed, job.ID, err)
	}
	return w.st.SetWatermark(hook.LastSyncWatermarkKey, strconv.FormatInt(time.Now().Unix(), 10))
}

func (w *syncWorker) pauseUnauthorized(job store.SyncJob, group []collector.Message) error {
	w.recordFailure(group, llm.ErrAuthorizationRevoked)
	if w.dryRun {
		return llm.ErrAuthorizationRevoked
	}
	return w.st.FailSyncJob(job.ID, -1)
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
