package app

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/doctor"
	"github.com/Zker67/pro-memory/internal/hook"
	"github.com/Zker67/pro-memory/internal/llm"
	"github.com/Zker67/pro-memory/internal/recall"
	"github.com/Zker67/pro-memory/internal/syncer"
)

// KeyStatus tells where an API key comes from, never the key itself.
type KeyStatus struct {
	Required bool   `json:"required"`
	Source   string `json:"source"`   // env | credentials | "" (missing)
	EnvName  string `json:"env_name"` // the environment variable consulted first
}

func keyStatus(source, env string, required bool) KeyStatus {
	ks := KeyStatus{Required: required, EnvName: env}
	switch {
	case strings.HasPrefix(source, "env:"):
		ks.Source = "env"
	case source != "":
		ks.Source = "credentials"
	}
	return ks
}

// LLMKeyStatus is where the consolidation model's key comes from.
func (s *Service) LLMKeyStatus() KeyStatus {
	cfg := s.Config()
	_, src := cfg.ResolveAPIKey(s.home)
	return keyStatus(src, cfg.LLM.APIKeyEnv, cfg.LLM.Provider != "ollama" && cfg.LLM.Provider != "none")
}

// RecallKeyStatus is where the decision model's key comes from.
func (s *Service) RecallKeyStatus() KeyStatus {
	cfg := s.Config()
	_, src := cfg.ResolveRecallAPIKey(s.home)
	return keyStatus(src, cfg.Recall.APIKeyEnv, cfg.Recall.Mode == "decision")
}

// SetConfig validates and saves one dotted config key (as `pro-memory config set`), over the latest
// config.json on disk so concurrent CLI changes survive.
func (s *Service) SetConfig(key, value string) (Config, error) {
	return s.SetConfigs([][2]string{{key, value}})
}

// ConfigKeyError names the key whose value SetConfigs rejected.
type ConfigKeyError struct {
	Key string
	Err error
}

func (e *ConfigKeyError) Error() string { return e.Key + ": " + e.Err.Error() }
func (e *ConfigKeyError) Unwrap() error { return e.Err }

var ErrGrantDraftChanged = errors.New("其他窗口已修改来源目录或提炼设置，请点击还原并重新编辑")

type FolderRule = config.FolderRule

func (s *Service) FolderRules() []FolderRule { return s.Config().FolderRules }

func folderRulesValue(rules []FolderRule) string {
	if len(rules) == 0 {
		return "[]"
	}
	raw, _ := json.Marshal(rules)
	return string(raw)
}

func (s *Service) SetFolderRulesFrom(rules, base []FolderRule) error {
	_, err := s.SetConfigsFrom([][2]string{{"folder_rules", folderRulesValue(rules)}},
		map[string]string{"folder_rules": folderRulesValue(base)})
	return err
}

func (s *Service) SetFolderRules(rules []FolderRule) error {
	return s.SetFolderRulesFrom(rules, s.FolderRules())
}

// SetConfigs sets several keys as `pro-memory config set` does, all or none: each value is validated on
// the latest config.json and the file is saved once, only when every one passed. A rejected value
// returns a *ConfigKeyError and writes nothing.
func (s *Service) SetConfigs(changes [][2]string) (Config, error) {
	return s.SetConfigsFrom(changes, nil)
}

// SetConfigsFrom protects the editor against silently restoring directories
// revoked by a concurrent CLI edit while a grant list was open.
func (s *Service) SetConfigsFrom(changes [][2]string, base map[string]string) (Config, error) {
	s.cfgWrite.Lock()
	defer s.cfgWrite.Unlock()
	cfg, err := config.Load(s.home)
	if err != nil {
		return s.Config(), err
	}
	// Validate the whole draft against the saved configuration before
	// applying any edits. A new path and an extraction choice may be
	// changed together, but not applied to a concurrently replaced root.
	if base != nil {
		for _, ch := range changes {
			var saved string
			switch {
			case ch[0] == "folder_rules":
				if folderRulesValue(cfg.FolderRules) != base[ch[0]] {
					return s.Config(), errors.New("其他窗口已修改排除目录，请重新加载后再编辑")
				}
				continue
			case strings.HasPrefix(ch[0], "collector.extract."):
				id := strings.TrimPrefix(ch[0], "collector.extract.")
				if cfg.Collector.Roots[id] != base["collector.root."+id] ||
					config.ExtraRootsValue(cfg.Collector.ExtraRoots[id]) != base["collector.extra_roots."+id] {
					return s.Config(), &ConfigKeyError{Key: ch[0], Err: ErrGrantDraftChanged}
				}
				saved = strconv.FormatBool(cfg.Collector.ExtractEnabled(id))
			case strings.HasPrefix(ch[0], "collector.extra_roots."):
				saved = config.ExtraRootsValue(cfg.Collector.ExtraRoots[strings.TrimPrefix(ch[0], "collector.extra_roots.")])
			case strings.HasPrefix(ch[0], "collector.root."):
				saved = cfg.Collector.Roots[strings.TrimPrefix(ch[0], "collector.root.")]
			default:
				saved = base[ch[0]]
			}
			if saved != base[ch[0]] {
				return s.Config(), &ConfigKeyError{Key: ch[0], Err: ErrGrantDraftChanged}
			}
		}
	}
	for _, ch := range changes {
		if err := cfg.SetKey(ch[0], ch[1]); err != nil {
			return s.Config(), &ConfigKeyError{Key: ch[0], Err: err}
		}
	}
	if err := config.Save(s.home, cfg); err != nil {
		return s.Config(), err
	}
	return s.reloadConfigLocked()
}

// SetLLMKey saves the consolidation model's key in the 0600 credentials.json ("" clears it).
func (s *Service) SetLLMKey(key string) error { return config.SaveAPIKey(s.home, key) }

// SetRecallKey saves the decision model's key in the 0600 credentials.json ("" clears it).
func (s *Service) SetRecallKey(key string) error { return config.SaveRecallAPIKey(s.home, key) }

// TestLLM sends the consolidation model a minimal request and returns how long it took.
func (s *Service) TestLLM(ctx context.Context) (time.Duration, error) {
	cfg := s.Config()
	client := llm.NewClient(s.home, cfg)
	if err := client.Ready(); err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(cfg.LLM.TimeoutS)*time.Second)
	defer cancel()
	start := time.Now()
	_, err := client.Complete(ctx, `Reply with the JSON object {"ok":true} and nothing else.`, "ping")
	return time.Since(start), err
}

// TestRecall asks the decision model to rank a probe query and returns how long it took.
func (s *Service) TestRecall(ctx context.Context) (time.Duration, error) {
	cfg := s.Config()
	if key, _ := cfg.ResolveRecallAPIKey(s.home); key == "" {
		return 0, errors.New("decision model API key is not set")
	}
	cfg.Recall.FallbackLocal = false
	if cfg.Recall.TimeoutMS < 3000 {
		cfg.Recall.TimeoutMS = 3000
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	start := time.Now()
	res, err := recall.NewEngine(s.home, cfg, s.st).Recall(ctx, "", "pro-memory connectivity probe", 1, nil, "", "decision")
	elapsed := time.Since(start)
	if err != nil {
		return elapsed, err
	}
	if res.FallbackErr != "" {
		return elapsed, errors.New(res.FallbackErr)
	}
	return elapsed, nil
}

// Doctor runs the secret-safe health checks of `pro-memory doctor`.
func (s *Service) Doctor() DoctorReport {
	return doctor.RunWithHooks(s.home, s.Config(), s.HookStatus())
}

// ServiceStatus describes whether the pro-memory service is enabled and whether a background sync
// worker currently holds sync.lock.
type ServiceStatus struct {
	Enabled           bool   `json:"enabled"`
	BackgroundRunning bool   `json:"background_running"`
	BackgroundState   string `json:"background_state,omitempty"` // "" | "waiting" | "running"
	BackgroundPID     int    `json:"background_pid,omitempty"`
}

// ServiceStatus reads the persistent service toggle and live background worker lock.
func (s *Service) ServiceStatus() ServiceStatus {
	out := ServiceStatus{Enabled: s.Config().Service.Enabled}
	if info, ok := syncer.ActiveLockInfo(s.home); ok {
		out.BackgroundRunning = true
		out.BackgroundState = info.State
		out.BackgroundPID = info.PID
	}
	return out
}

// SetServiceEnabled persists service.enabled and, when turning off, stops any running background
// sync worker holding sync.lock.
func (s *Service) SetServiceEnabled(enabled bool) (ServiceStatus, error) {
	if _, err := s.SetConfig("service.enabled", strconv.FormatBool(enabled)); err != nil {
		return s.ServiceStatus(), err
	}
	if !enabled {
		if _, err := syncer.StopBackground(s.home, 1500*time.Millisecond); err != nil {
			return s.ServiceStatus(), err
		}
	}
	return s.ServiceStatus(), nil
}

// SetHostDisabled toggles a single host in hosts.disabled without modifying host hook files.
func (s *Service) SetHostDisabled(host string, disabled bool) (Config, error) {
	s.cfgWrite.Lock()
	defer s.cfgWrite.Unlock()
	cfg, err := config.Load(s.home)
	if err != nil {
		return s.Config(), err
	}
	if err := cfg.SetHostDisabled(host, disabled); err != nil {
		return s.Config(), err
	}
	if err := config.Save(s.home, cfg); err != nil {
		return s.Config(), err
	}
	return s.reloadConfigLocked()
}

// Hosts lists the agent hosts pro-memory can hook into.
func Hosts() []string { return hook.AllHosts() }

// HookStatus reads each host's config, whether pro-memory's hooks are in it, and whether it is disabled.
func (s *Service) HookStatus() []HostStatus {
	return hook.ApplyDisabledHosts(hook.StatusAllAtHome(s.hooksHome), s.Config().Hosts.Disabled)
}

// PreviewHook shows a host's config before and after installing (or removing) pro-memory's hooks,
// exactly as ApplyHook would write it.
func (s *Service) PreviewHook(host string, install bool) (HookPreview, error) {
	if !install {
		return hook.PreviewUninstallAtHome(s.hooksHome, host)
	}
	bin, err := s.CLIPath()
	if err != nil {
		return HookPreview{Host: host}, err
	}
	return hook.PreviewInstallAtHome(s.hooksHome, host, bin)
}

// ApplyHook installs (or removes) pro-memory's hooks in a host's config, keeping a .bak of the
// previous file.
func (s *Service) ApplyHook(host string, install bool) error {
	if !install {
		_, err := hook.UninstallAtHome(s.hooksHome, host, false)
		return err
	}
	bin, err := s.CLIPath()
	if err != nil {
		return err
	}
	_, err = hook.InstallAtHome(s.hooksHome, host, bin, false)
	return err
}
