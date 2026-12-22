package doctor

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/hook"
	"github.com/Zker67/pro-memory/internal/llm"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/syncer"
	"github.com/Zker67/pro-memory/internal/tidy"
)

type Check struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok | warn | fail
	Detail string `json:"detail"`
}

type Report struct {
	HomeDir string            `json:"home_dir"`
	Checks  []Check           `json:"checks"`
	Hooks   []hook.HostStatus `json:"hooks"`
}

func Run(homeDir string, cfg config.Config) Report {
	return RunWithHooks(homeDir, cfg, hook.ApplyDisabledHosts(hook.StatusAll(), cfg.Hosts.Disabled))
}

// RunWithHooks uses the same host inventory as the caller's hook management view.
func RunWithHooks(homeDir string, cfg config.Config, hosts []hook.HostStatus) Report {
	hosts = hook.ApplyDisabledHosts(hosts, cfg.Hosts.Disabled)
	rep := Report{
		HomeDir: homeDir,
		Hooks:   hosts,
	}

	// 1. Config file check
	cfgPath := config.ConfigPath(homeDir)
	if _, err := os.Stat(cfgPath); err == nil {
		detail := cfgPath
		if !cfg.Service.Enabled {
			detail += " (service disabled)"
		}
		rep.Checks = append(rep.Checks, Check{Name: "config", Status: "ok", Detail: detail})
	} else {
		rep.Checks = append(rep.Checks, Check{Name: "config", Status: "warn", Detail: "not initialized yet (run `pro-memory setup`)"})
	}

	// 2. SQLite + FTS5 check
	var (
		stats       store.Stats
		hasStore    bool
		lastErrMsg  string
		lastErrAt   int64
		wakeLatest  int64
		hasWakeInfo bool
	)
	st, err := store.OpenReadOnly(homeDir, config.StateDBPath(homeDir))
	if err != nil {
		check := Check{Name: "sqlite_store", Status: "fail", Detail: err.Error()}
		if os.IsNotExist(err) {
			check.Status = "warn"
			check.Detail = "state.db not initialized yet (run `pro-memory setup`)"
		}
		rep.Checks = append(rep.Checks, check)
	} else {
		defer st.Close()
		hasStore = true
		stats, _ = st.Stats("")
		lastErrMsg, lastErrAt, _ = st.GetWatermarkWithTime(syncer.LastSyncErrorKey)
		hygiene, hygieneErr := tidy.Inspect(st, tidy.Options{IncludeGlobal: true})
		rep.Checks = append(rep.Checks, Check{
			Name:   "sqlite_store",
			Status: "ok",
			Detail: fmt.Sprintf("WAL+FTS5 ok (global=%d, project=%d, projects=%d, queued=%d, pending_jobs=%d, paused_jobs=%d)", stats.GlobalActive, stats.ProjectActive, stats.ProjectCount, stats.PendingQueue, stats.PendingSyncJobs, stats.PausedSyncJobs),
		})
		if hygieneErr == nil {
			check := Check{
				Name:   "memory_hygiene",
				Status: "ok",
				Detail: fmt.Sprintf("near_duplicate_clusters=%d expired_planned=%d low_adoption=%d too_long=%d", len(hygiene.NearDuplicates), len(hygiene.ExpiredPlanned), len(hygiene.LowAdoption), len(hygiene.FormatIssues)),
			}
			if hygiene.IssueCount() > 0 {
				check.Status = "warn"
				check.Detail += " (run `pro-memory tidy --hygiene --all-projects` for details)"
			}
			rep.Checks = append(rep.Checks, check)
		}
	}

	// 3. Collector source check
	wake := collector.NewWakeAdapter(cfg.Collector)
	if wake.Available() {
		if latest, err := wake.LatestCursor(); err == nil {
			wakeLatest = latest
			hasWakeInfo = true
			rep.Checks = append(rep.Checks, Check{
				Name:   "collector_wake",
				Status: "ok",
				Detail: fmt.Sprintf("readable (%s, latest message id=%d)", cfg.Collector.WakeDBPath, latest),
			})
		} else {
			rep.Checks = append(rep.Checks, Check{Name: "collector_wake", Status: "warn", Detail: err.Error()})
		}
	} else {
		status := "warn"
		if cfg.Collector.Mode == "hook" {
			status = "ok"
		}
		rep.Checks = append(rep.Checks, Check{
			Name:   "collector_wake",
			Status: status,
			Detail: "Wake DB not found; using hook-capture fallback when hooks are installed",
		})
	}

	// 4. Sync pipeline health & lag observability
	if hasStore {
		rep.Checks = append(rep.Checks, buildSyncPipelineCheck(stats, lastErrMsg, lastErrAt, wakeLatest, hasWakeInfo))
	}

	// 4. LLM consolidator readiness (secret-safe)
	client := llm.NewClient(homeDir, cfg)
	if err := client.Ready(); err != nil {
		rep.Checks = append(rep.Checks, Check{
			Name:   "llm_consolidator",
			Status: "warn",
			Detail: fmt.Sprintf("%s (provider=%s, model=%s)", err.Error(), cfg.LLM.Provider, cfg.LLM.Model),
		})
	} else {
		rep.Checks = append(rep.Checks, Check{
			Name:   "llm_consolidator",
			Status: "ok",
			Detail: fmt.Sprintf("ready (provider=%s, model=%s, thinking=%s, key=%s)", cfg.LLM.Provider, cfg.LLM.Model, cfg.LLM.Thinking, client.KeySource()),
		})
	}

	// 5. Recall engine readiness (local programmatic vs decision model e.g. Jev)
	if cfg.Recall.Mode == "decision" {
		if _, src := cfg.ResolveRecallAPIKey(homeDir); src != "" {
			rep.Checks = append(rep.Checks, Check{
				Name:   "recall_engine",
				Status: "ok",
				Detail: fmt.Sprintf("decision mode ready (provider=%s, model=%s, timeout=%dms, fallback_local=%v, key=%s)", cfg.Recall.Provider, cfg.Recall.Model, cfg.Recall.TimeoutMS, cfg.Recall.FallbackLocal, src),
			})
		} else {
			rep.Checks = append(rep.Checks, Check{
				Name:   "recall_engine",
				Status: "warn",
				Detail: fmt.Sprintf("decision mode missing API key (env %s or `pro-memory config set recall.api_key <key>`); fallback_local=%v", cfg.Recall.APIKeyEnv, cfg.Recall.FallbackLocal),
			})
		}
	} else {
		rep.Checks = append(rep.Checks, Check{
			Name:   "recall_engine",
			Status: "ok",
			Detail: fmt.Sprintf("local programmatic mode (prompt_recall=%v, min_score=%.1f)", cfg.Injection.PromptRecall, cfg.Injection.MinScore),
		})
	}

	rep.Checks = append(rep.Checks, buildHostCoverageCheck(wake, st, rep.Hooks))
	return rep
}

func buildSyncPipelineCheck(stats store.Stats, lastErrMsg string, lastErrAt int64, wakeLatest int64, hasWake bool) Check {
	var wakeLag int64
	if hasWake && wakeLatest > 0 {
		if curStr := stats.Watermarks[collector.WakeSourceName]; curStr != "" {
			if cur, err := strconv.ParseInt(curStr, 10, 64); err == nil && wakeLatest > cur {
				wakeLag = wakeLatest - cur
			}
		}
	}
	lastSyncTS, _ := strconv.ParseInt(stats.Watermarks[hook.LastSyncWatermarkKey], 10, 64)
	lastSpawnTS, _ := strconv.ParseInt(stats.Watermarks[hook.LastSpawnWatermarkKey], 10, 64)
	lastSyncStr := "never"
	if lastSyncTS > 0 {
		lastSyncStr = time.Unix(lastSyncTS, 0).Format(time.RFC3339)
	}

	if stats.PausedSyncJobs > 0 {
		return Check{Name: "sync_pipeline", Status: "warn", Detail: fmt.Sprintf("%d paused project batches; inspect them with pro-memory sync --list-paused, then run pro-memory sync --retry-failed or drop one with --drop-paused <id>", stats.PausedSyncJobs)}
	}
	if strings.TrimSpace(lastErrMsg) != "" {
		errAtStr := "unknown"
		if lastErrAt > 0 {
			errAtStr = time.Unix(lastErrAt, 0).Format(time.RFC3339)
		}
		return Check{
			Name:   "sync_pipeline",
			Status: "warn",
			Detail: fmt.Sprintf("last sync error at %s: %s (last_ok=%s, wake_lag=%d, queued=%d)", errAtStr, lastErrMsg, lastSyncStr, wakeLag, stats.PendingQueue),
		}
	}
	if lastSpawnTS > 0 && lastSyncTS > 0 && lastSpawnTS-lastSyncTS > 1800 && (wakeLag > 0 || stats.PendingQueue > 0 || stats.PendingSyncJobs > 0) {
		return Check{
			Name:   "sync_pipeline",
			Status: "warn",
			Detail: fmt.Sprintf("background sync stalled (last_sync=%s, last_spawn=%s, wake_lag=%d, queued=%d; inspect sync.log or run `pro-memory sync`)", lastSyncStr, time.Unix(lastSpawnTS, 0).Format(time.RFC3339), wakeLag, stats.PendingQueue),
		}
	}
	return Check{
		Name:   "sync_pipeline",
		Status: "ok",
		Detail: fmt.Sprintf("healthy (last_sync=%s, wake_lag=%d, queued=%d)", lastSyncStr, wakeLag, stats.PendingQueue),
	}
}
