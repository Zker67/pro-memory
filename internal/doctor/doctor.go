package doctor

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/hook"
	"github.com/Zker67/pro-memory/internal/llm"
	"github.com/Zker67/pro-memory/internal/native"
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
		stats      store.Stats
		hasStore   bool
		lastErrMsg string
		lastErrAt  int64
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
		stats, _ = st.StatsForConfig("", cfg)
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

	rep.Checks = append(rep.Checks, nativeCheck(cfg, st))
	if hasStore {
		rep.Checks = append(rep.Checks, buildSyncPipelineCheck(stats, lastErrMsg, lastErrAt))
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

	rep.Checks = append(rep.Checks, buildHostCoverageCheck(cfg, st, rep.Hooks))
	return rep
}

// Probe only authorized directory entries, never opening session files.
func readableDirectory(root string) bool {
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() {
		return false
	}
	dir, err := os.Open(root)
	if err != nil {
		return false
	}
	defer dir.Close()
	_, err = dir.Readdirnames(1)
	return err == nil || err == io.EOF
}

func nativeCheck(cfg config.Config, st *store.Store) Check {
	check := Check{Name: "collector_native", Status: "ok"}
	roots := cfg.Collector.ActiveRoots()
	switch {
	case !cfg.Service.Enabled:
		check.Detail = "service disabled"
	case cfg.Collector.Mode == "off":
		check.Detail = "native collection disabled"
	case len(roots) == 0:
		check.Status, check.Detail = "warn", "no active session directories; configure collector.root.<host>"
	default:
		var sources []string
		for _, host := range config.GrantKeys(roots, "") {
			if root := roots[host]; root != "" {
				status := "readable"
				if !readableDirectory(root) {
					check.Status, status = "warn", "unavailable"
				}
				sources = append(sources, host+"="+status)
			}
		}
		check.Detail = strings.Join(sources, ", ")
	}
	if hint := cfg.Collector.MigrationHint(); hint != "" {
		check.Detail += "; " + hint
	}
	if st == nil {
		check.Status, check.Detail = "warn", check.Detail+"; local state unavailable"
		return check
	}
	h, err := st.NativeHealth()
	if err != nil {
		check.Status, check.Detail = "warn", check.Detail+"; native history unavailable"
		return check
	}
	if h.Legacy > 0 {
		check.Status = "warn"
		check.Detail += fmt.Sprintf("; legacy captures awaiting review=%d", h.Legacy)
	}
	if !cfg.Service.Enabled || len(roots) == 0 {
		return check
	}
	// Prefer the same grant-scoped checkpoints used by the workbench.
	// Older previews have only one global health snapshot.
	var current store.NativeHealth
	var checked int
	for id, root := range roots {
		state, err := native.ReadSourceHealth(st, id, root)
		if err != nil {
			check.Status = "warn"
			continue
		}
		if state.CheckedAt == 0 {
			continue
		}
		checked++
		current.LastScan = max(current.LastScan, state.CheckedAt)
		current.Files += int64(state.Files)
		current.Errors += int64(state.Errors)
		if state.Unavailable || state.Files == 0 {
			check.Status = "warn"
		}
	}
	if checked > 0 {
		counts, err := st.SourceCounts(roots)
		if err != nil || checked != len(roots) {
			check.Status = "warn"
		}
		for _, c := range counts {
			current.Unassigned += c.Unassigned
		}
		h = current
	}
	last := "never"
	if h.LastScan > 0 {
		last = time.Unix(h.LastScan, 0).Format(time.RFC3339)
	}
	if h.LastScan == 0 || h.Errors > 0 || h.Unassigned > 0 || h.Files == 0 {
		check.Status = "warn"
	}
	check.Detail += fmt.Sprintf("; last_scan=%s, files=%d, errors=%d, unassigned=%d", last, h.Files, h.Errors, h.Unassigned)
	return check
}

func buildSyncPipelineCheck(stats store.Stats, lastErrMsg string, lastErrAt int64) Check {
	lastSyncTS, _ := strconv.ParseInt(stats.Watermarks[hook.LastSyncWatermarkKey], 10, 64)
	lastSpawnTS, _ := strconv.ParseInt(stats.Watermarks[hook.LastSpawnWatermarkKey], 10, 64)
	lastSyncStr := "never"
	if lastSyncTS > 0 {
		lastSyncStr = time.Unix(lastSyncTS, 0).Format(time.RFC3339)
	}

	if stats.ReviewSyncJobs > 0 {
		return Check{Name: "sync_pipeline", Status: "warn", Detail: fmt.Sprintf("%d project batches claimed or awaiting review; inspect pro-memory sync --list-paused after sync stops. Bulk retries exclude uncertain outcomes.", stats.ReviewSyncJobs)}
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
			Detail: fmt.Sprintf("last sync error at %s: %s (last_ok=%s, queued=%d)", errAtStr, lastErrMsg, lastSyncStr, stats.PendingQueue),
		}
	}
	if lastSpawnTS > 0 && lastSyncTS > 0 && lastSpawnTS-lastSyncTS > 1800 && (stats.PendingQueue > 0 || stats.PendingSyncJobs > 0) {
		return Check{
			Name:   "sync_pipeline",
			Status: "warn",
			Detail: fmt.Sprintf("background sync stalled (last_sync=%s, last_spawn=%s, queued=%d; inspect sync.log or run `pro-memory sync`)", lastSyncStr, time.Unix(lastSpawnTS, 0).Format(time.RFC3339), stats.PendingQueue),
		}
	}
	return Check{
		Name:   "sync_pipeline",
		Status: "ok",
		Detail: fmt.Sprintf("healthy (last_sync=%s, queued=%d)", lastSyncStr, stats.PendingQueue),
	}
}
