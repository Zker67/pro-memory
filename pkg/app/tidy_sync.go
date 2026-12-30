package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/hook"
	"github.com/Zker67/pro-memory/internal/llm"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/syncer"
	"github.com/Zker67/pro-memory/internal/tidy"
)

// TidyScope selects what a hygiene sweep covers: one project (Key) or every project with active
// facts (Key ""), optionally with the global profile.
type TidyScope struct {
	Key           string
	IncludeGlobal bool
	// IncludeDismissed keeps findings ignored with DismissFinding.
	IncludeDismissed bool
}

func (s *Service) tidyOptions(sc TidyScope) tidy.Options {
	opts := tidy.Options{IncludeGlobal: sc.IncludeGlobal, IncludeDismissed: sc.IncludeDismissed}
	if sc.Key == "" || sc.Key == GlobalKey {
		opts.IncludeRegistry = true
	} else {
		opts.ProjectKeys = []string{sc.Key}
	}
	return opts
}

func (s *Service) tidyTarget(sc TidyScope) tidy.Target {
	if sc.Key == "" || sc.Key == GlobalKey {
		return tidy.Target{}
	}
	id, err := s.identity(sc.Key)
	if err != nil {
		return tidy.Target{}
	}
	path, _ := store.ResolveProjectNotesPath(s.home, id)
	notes, _ := store.ReadMarkdown(path)
	return tidy.Target{Project: id, NotesMD: notes}
}

// Inspect runs the zero-LLM hygiene sweep (milliseconds, never writes).
func (s *Service) Inspect(sc TidyScope) (TidyReport, error) {
	return tidy.Inspect(s.st, s.tidyOptions(sc))
}

// LLMReady reports why the consolidation model cannot run, nil when it can.
func (s *Service) LLMReady() error { return llm.NewClient(s.home, s.Config()).Ready() }

// TidyNotes is the project notes a proposal for sc may rewrite ("" for a sweep of every project).
func (s *Service) TidyNotes(sc TidyScope) string { return s.tidyTarget(sc).NotesMD }

// PlanTidy asks the model for merge and retire proposals over the report's candidates. Nothing is
// written; ctx cancels the request.
func (s *Service) PlanTidy(ctx context.Context, sc TidyScope, r TidyReport) (TidyProposal, error) {
	cfg := s.Config()
	ctx, cancel := context.WithTimeout(ctx, time.Duration(cfg.LLM.TimeoutS+30)*time.Second)
	defer cancel()
	return tidy.Plan(ctx, s.home, cfg, r, s.tidyTarget(sc))
}

// ApplyTidy writes a proposal: merged and retired facts are superseded (never deleted) and the
// project's notes are snapshotted before they are rewritten.
func (s *Service) ApplyTidy(sc TidyScope, r TidyReport, p TidyProposal) (TidyApplyResult, error) {
	return tidy.Apply(s.st, s.Config(), r, p, s.tidyTarget(sc))
}

// SyncStatus is the state of the background consolidation pipeline.
type SyncStatus struct {
	SourceDirectories map[string]SourceStatus `json:"-"`
	Sources           []SourceStatus          `json:"sources,omitempty"`
	LoadError         string                  `json:"load_error,omitempty"`
	PendingCaptures   int64                   `json:"pending_captures"`
	PendingJobs       int64                   `json:"pending_jobs"`
	PausedJobs        int64                   `json:"paused_jobs"`
	ReviewJobs        int64                   `json:"review_jobs"`
	LastSyncAt        time.Time               `json:"last_sync_at"`
	LastError         string                  `json:"last_error,omitempty"`
	LastErrorAt       time.Time               `json:"last_error_at"`
	Running           bool                    `json:"running"`
	LLMError          string                  `json:"llm_error,omitempty"`
}

// RetryableJobs excludes requests whose result has not been confirmed.
func (s SyncStatus) RetryableJobs() int64 { return max(0, s.PausedJobs-s.ReviewJobs) }

// SyncStatus reads queue sizes, the last run and the last error.
func (s *Service) SyncStatus() (SyncStatus, error) {
	var out SyncStatus
	if err := s.sourceStatus(&out); err != nil {
		return SyncStatus{}, err
	}
	var err error
	out.PendingJobs, out.PausedJobs, out.ReviewJobs, err = s.st.JobCounts()
	if err != nil {
		return SyncStatus{}, err
	}
	if v, _ := s.st.GetWatermark(hook.LastSyncWatermarkKey); v != "" {
		if ts, err := strconv.ParseInt(v, 10, 64); err == nil && ts > 0 {
			out.LastSyncAt = time.Unix(ts, 0)
		}
	}
	if msg, at, _ := s.st.GetWatermarkWithTime(syncer.LastSyncErrorKey); msg != "" {
		out.LastError = msg
		if at > 0 {
			out.LastErrorAt = time.Unix(at, 0)
		}
	}
	out.Running = syncer.IsLocked(s.home)
	if err := s.LLMReady(); err != nil {
		out.LLMError = err.Error()
	}
	return out, nil
}

// SyncLog returns up to limit entries of sync.log (and its rotated sibling), newest first.
func (s *Service) SyncLog(limit int) ([]SyncLogEntry, error) {
	if limit <= 0 {
		limit = 100
	}
	path := filepath.Join(s.home, "sync.log")
	var out []SyncLogEntry
	for _, p := range []string{path, path + ".1"} {
		entries, err := readSyncLog(p)
		if err != nil {
			return out, err
		}
		for i := len(entries) - 1; i >= 0 && len(out) < limit; i-- {
			out = append(out, entries[i])
		}
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func readSyncLog(path string) ([]SyncLogEntry, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []SyncLogEntry
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var e SyncLogEntry
		if json.Unmarshal(sc.Bytes(), &e) == nil && e.Timestamp != "" {
			out = append(out, e)
		}
	}
	return out, nil
}

// RunSync runs `pro-memory sync` (with --retry-failed to resume paused batches) as the CLI does it,
// returning its output. ctx cancels it.
func (s *Service) RunSync(ctx context.Context, retryFailed bool) (string, error) {
	result, err := s.RunSyncReport(ctx, retryFailed)
	return result.Output, err
}

// SyncResult keeps completion distinct from partial scans and failures that
// affected one batch but did not stop the rest of the run.
type SyncResult struct {
	Output        string
	Warning       bool
	FailedBatches int
}

func syncResult(output, stderr string) SyncResult {
	var report struct {
		Errors []json.RawMessage `json:"errors"`
	}
	_ = json.Unmarshal([]byte(output), &report)
	return SyncResult{Output: output, Warning: strings.TrimSpace(stderr) != "", FailedBatches: len(report.Errors)}
}

func (s *Service) RunSyncReport(ctx context.Context, retryFailed bool) (SyncResult, error) {
	args := []string{"sync"}
	if retryFailed {
		args = append(args, "--retry-failed")
	}
	bin, err := s.CLIPath()
	if err != nil {
		return SyncResult{}, err
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = append(os.Environ(), config.EnvHome+"="+s.home)
	hideWindow(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	out := syncResult(strings.TrimSpace(stdout.String()), stderr.String())
	if err != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		msg := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(stderr.String()), "pro-memory error:"))
		if msg == "" {
			msg = err.Error()
		}
		return out, fmt.Errorf("%s", msg)
	}
	return out, nil
}
