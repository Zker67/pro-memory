package main

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"time"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/store"
)

type syncInputs struct {
	st              *store.Store
	wake            collector.WakeAdapter
	source          string
	limit, graceSec int
	finalOnly       bool
}

func (in syncInputs) fetch() ([]collector.Message, int64, []int64, error) {
	st, wake := in.st, in.wake
	limit, graceSec, finalOnly := in.limit, in.graceSec, in.finalOnly
	useWake := in.source == "wake" || (in.source == "auto" && wake.Available())
	useHookQueue := in.source == "hook" || in.source == "auto"
	var err error
	var msgs []collector.Message
	var wakeMaxID int64
	var queueIDs []int64
	var prevWakeCursor string

	if useWake {
		prevWakeCursor, err = st.GetWatermark(collector.WakeSourceName)
		if err != nil {
			return nil, 0, nil, err
		}
		rawLimit := limit
		if finalOnly {
			rawLimit = limit * 5
			if rawLimit > 400 {
				rawLimit = 400
			}
		}
		wMsgs, maxID, err := wake.FetchSinceWithGrace(prevWakeCursor, rawLimit, graceSec)
		if err != nil {
			return nil, 0, nil, err
		}
		msgs = append(msgs, wMsgs...)
		wakeMaxID = maxID
	}

	if useHookQueue {
		qMsgs, qIDs, err := collector.FetchHookCaptures(st, limit, graceSec, wake.Scheduled)
		if err != nil {
			return nil, 0, nil, err
		}
		msgs = append(msgs, qMsgs...)
		queueIDs = qIDs
	}

	if useWake && useHookQueue && len(msgs) > 1 {
		msgs = collector.DeduplicateCrossSource(msgs)
	}
	msgs = collector.NormalizeMessages(msgs, finalOnly)

	if strconv.FormatInt(wakeMaxID, 10) == prevWakeCursor {
		wakeMaxID = 0
	}
	return msgs, wakeMaxID, queueIDs, nil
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
		source := "hook"
		if group[0].Source == collector.WakeSourceName {
			source = "wake"
		}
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
	wakeID   int64
	captures int
}

// Recover unfinished groups before taking more messages from either source.
func (in syncInputs) next(minRequired int, dryRun bool) (syncBatch, error) {
	jobs, err := in.st.DueSyncJobs(in.source, time.Now().Unix(), in.limit)
	if err != nil || len(jobs) > 0 {
		return syncBatch{jobs: jobs}, err
	}
	msgs, wakeID, ids, err := in.fetch()
	if err != nil || (len(msgs) > 0 && len(msgs) < minRequired) || (wakeID == 0 && len(ids) == 0) {
		return syncBatch{}, err
	}
	jobs, err = projectJobs(msgs)
	if err != nil {
		return syncBatch{}, err
	}
	if !dryRun {
		if err := in.st.StageSyncJobs(jobs, ids, wakeID); err != nil {
			return syncBatch{}, fmt.Errorf("stage sync batch: %w", err)
		}
	}
	return syncBatch{jobs: jobs, wakeID: wakeID, captures: len(ids)}, nil
}

// A completed round may leave a short tail below the initial trigger threshold.
func (in syncInputs) nextRun(fullRound bool) (time.Time, bool, error) {
	next, err := in.st.NextSyncJob(in.source)
	if err != nil {
		return time.Time{}, false, err
	}
	if fullRound {
		_, wakeID, ids, err := in.fetch()
		if err != nil {
			return time.Time{}, false, err
		}
		if wakeID > 0 || len(ids) > 0 {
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
