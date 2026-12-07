package doctor

import (
	"fmt"
	"os"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/hook"
	"github.com/Zker67/pro-memory/internal/llm"
	"github.com/Zker67/pro-memory/internal/store"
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
	rep := Report{
		HomeDir: homeDir,
		Hooks:   hook.StatusAll(),
	}

	// 1. Config file check
	cfgPath := config.ConfigPath(homeDir)
	if _, err := os.Stat(cfgPath); err == nil {
		rep.Checks = append(rep.Checks, Check{Name: "config", Status: "ok", Detail: cfgPath})
	} else {
		rep.Checks = append(rep.Checks, Check{Name: "config", Status: "warn", Detail: "not initialized yet (run `pro-memory setup`)"})
	}

	// 2. SQLite + FTS5 check
	st, err := store.Open(homeDir, config.StateDBPath(homeDir))
	if err != nil {
		rep.Checks = append(rep.Checks, Check{Name: "sqlite_store", Status: "fail", Detail: err.Error()})
	} else {
		stats, _ := st.Stats("")
		_ = st.Close()
		rep.Checks = append(rep.Checks, Check{
			Name:   "sqlite_store",
			Status: "ok",
			Detail: fmt.Sprintf("WAL+FTS5 ok (global=%d, project=%d, projects=%d, queued=%d)", stats.GlobalActive, stats.ProjectActive, stats.ProjectCount, stats.PendingQueue),
		})
	}

	// 3. Collector source check
	wake := collector.WakeAdapter{DBPath: cfg.Collector.WakeDBPath}
	if wake.Available() {
		if latest, err := wake.LatestCursor(); err == nil {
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

	return rep
}
