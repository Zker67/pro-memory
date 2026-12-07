package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const (
	DefaultGlobalMaxLines    = 25
	DefaultProjectMaxLines   = 40
	DefaultInjectTimeoutMS   = 150
	DefaultRecallLimit       = 3
	DefaultRecallMinScore    = 2.2
	DefaultBatchSize         = 40
	DefaultLLMTimeoutS       = 60
	DefaultSyncCooldownS     = 300
	DefaultSyncMinMessages   = 6
	DefaultSyncIdleGraceS    = 120
	DefaultSyncMaxBatches    = 5
	EnvHome                  = "PRO_MEMORY_HOME"
)

// Config defines persistent local configuration stored in ~/.pro-memory/config.json.
// Secrets should be provided via environment variables referenced by APIKeyEnv.
type Config struct {
	Version   int             `json:"version"`
	Collector CollectorConfig `json:"collector"`
	LLM       LLMConfig       `json:"llm"`
	Limits    LimitsConfig    `json:"limits"`
	Injection InjectionConfig `json:"injection"`
	Sync      SyncConfig      `json:"sync"`
}

type CollectorConfig struct {
	Mode       string `json:"mode"` // auto | wake | hook
	WakeDBPath string `json:"wake_db_path,omitempty"`
}

type LLMConfig struct {
	Provider  string `json:"provider"` // openai | anthropic | gemini | ollama | none
	BaseURL   string `json:"base_url,omitempty"`
	Model     string `json:"model,omitempty"`
	APIKeyEnv string `json:"api_key_env,omitempty"`
	Thinking  string `json:"thinking,omitempty"` // default | enabled | disabled
	JSONMode  bool   `json:"json_mode,omitempty"`
	TimeoutS  int    `json:"timeout_s"`
}

type localCredentials struct {
	LLMAPIKey string `json:"llm_api_key,omitempty"`
}

type LimitsConfig struct {
	GlobalProfileMaxLines int `json:"global_profile_max_lines"`
	ProjectNotesMaxLines  int `json:"project_notes_max_lines"`
	SyncBatchMessages     int `json:"sync_batch_messages"`
}

type InjectionConfig struct {
	TimeoutMS    int     `json:"timeout_ms"`
	RecallLimit  int     `json:"recall_limit"`
	MinScore     float64 `json:"min_score"`
	PromptRecall bool    `json:"prompt_recall"`
	Enabled      bool    `json:"enabled"`
}

type SyncConfig struct {
	AutoTrigger      bool `json:"auto_trigger"`
	CooldownSeconds  int  `json:"cooldown_seconds"`
	MinNewMessages   int  `json:"min_new_messages"`
	IdleGraceSeconds int  `json:"idle_grace_seconds"`
	MaxBatchesPerRun int  `json:"max_batches_per_run"`
}

func Default() Config {
	return Config{
		Version: 1,
		Collector: CollectorConfig{
			Mode:       "auto",
			WakeDBPath: DetectDefaultWakeDB(),
		},
		LLM: LLMConfig{
			Provider:  "openai",
			BaseURL:   "https://api.openai.com/v1",
			Model:     "gpt-4o-mini",
			APIKeyEnv: "OPENAI_API_KEY",
			Thinking:  "default",
			JSONMode:  false,
			TimeoutS:  DefaultLLMTimeoutS,
		},
		Limits: LimitsConfig{
			GlobalProfileMaxLines: DefaultGlobalMaxLines,
			ProjectNotesMaxLines:  DefaultProjectMaxLines,
			SyncBatchMessages:     DefaultBatchSize,
		},
		Injection: InjectionConfig{
			TimeoutMS:    DefaultInjectTimeoutMS,
			RecallLimit:  DefaultRecallLimit,
			MinScore:     DefaultRecallMinScore,
			PromptRecall: true,
			Enabled:      true,
		},
		Sync: SyncConfig{
			AutoTrigger:      true,
			CooldownSeconds:  DefaultSyncCooldownS,
			MinNewMessages:   DefaultSyncMinMessages,
			IdleGraceSeconds: DefaultSyncIdleGraceS,
			MaxBatchesPerRun: DefaultSyncMaxBatches,
		},
	}
}

func HomeDir() (string, error) {
	if custom := strings.TrimSpace(os.Getenv(EnvHome)); custom != "" {
		return filepath.Clean(custom), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home dir: %w", err)
	}
	return filepath.Join(home, ".pro-memory"), nil
}

func ConfigPath(homeDir string) string {
	return filepath.Join(homeDir, "config.json")
}

func CredentialsPath(homeDir string) string {
	return filepath.Join(homeDir, "credentials.json")
}

func StateDBPath(homeDir string) string {
	return filepath.Join(homeDir, "state.db")
}

func MemoryRoot(homeDir string) string {
	return filepath.Join(homeDir, "memory")
}

func DetectDefaultWakeDB() string {
	switch runtime.GOOS {
	case "windows":
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			return filepath.Join(local, "wake", "wake.db")
		}
	case "darwin":
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, "Library", "Application Support", "wake", "wake.db")
		}
	default:
		if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
			return filepath.Join(xdg, "wake", "wake.db")
		}
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, ".local", "share", "wake", "wake.db")
		}
	}
	return ""
}

func Load(homeDir string) (Config, error) {
	cfg := Default()
	path := ConfigPath(homeDir)
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return cfg, fmt.Errorf("read config %s: %w", path, err)
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, fmt.Errorf("parse config %s: %w", path, err)
	}
	cfg.Normalize()
	return cfg, nil
}

func Save(homeDir string, cfg Config) error {
	cfg.Normalize()
	if err := os.MkdirAll(homeDir, 0o700); err != nil {
		return fmt.Errorf("create home dir %s: %w", homeDir, err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	data = append(data, '\n')
	path := ConfigPath(homeDir)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("commit config %s: %w", path, err)
	}
	return nil
}

func (c *Config) Normalize() {
	if c.Version <= 0 {
		c.Version = 1
	}
	if c.Collector.Mode == "" {
		c.Collector.Mode = "auto"
	}
	if c.Collector.WakeDBPath == "" {
		c.Collector.WakeDBPath = DetectDefaultWakeDB()
	}
	if c.LLM.Provider == "" {
		c.LLM.Provider = "openai"
	}
	if c.LLM.Thinking == "" {
		c.LLM.Thinking = "default"
	}
	if c.LLM.TimeoutS <= 0 {
		c.LLM.TimeoutS = DefaultLLMTimeoutS
	}
	if c.Limits.GlobalProfileMaxLines <= 0 {
		c.Limits.GlobalProfileMaxLines = DefaultGlobalMaxLines
	}
	if c.Limits.ProjectNotesMaxLines <= 0 {
		c.Limits.ProjectNotesMaxLines = DefaultProjectMaxLines
	}
	if c.Limits.SyncBatchMessages <= 0 {
		c.Limits.SyncBatchMessages = DefaultBatchSize
	}
	if c.Injection.TimeoutMS <= 0 {
		c.Injection.TimeoutMS = DefaultInjectTimeoutMS
	}
	if c.Injection.RecallLimit <= 0 {
		c.Injection.RecallLimit = DefaultRecallLimit
	}
	if c.Injection.MinScore <= 0 {
		c.Injection.MinScore = DefaultRecallMinScore
	}
	if c.Sync.CooldownSeconds <= 0 {
		c.Sync.CooldownSeconds = DefaultSyncCooldownS
	}
	if c.Sync.MinNewMessages <= 0 {
		c.Sync.MinNewMessages = DefaultSyncMinMessages
	}
	if c.Sync.IdleGraceSeconds < 0 {
		c.Sync.IdleGraceSeconds = DefaultSyncIdleGraceS
	}
	if c.Sync.MaxBatchesPerRun <= 0 {
		c.Sync.MaxBatchesPerRun = DefaultSyncMaxBatches
	}
}

// SaveAPIKey stores the API key in an isolated 0600 credentials.json file (never inside config.json).
func SaveAPIKey(homeDir, apiKey string) error {
	apiKey = strings.TrimSpace(apiKey)
	if err := os.MkdirAll(homeDir, 0o700); err != nil {
		return fmt.Errorf("create home dir %s: %w", homeDir, err)
	}
	path := CredentialsPath(homeDir)
	if apiKey == "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	data, err := json.MarshalIndent(localCredentials{LLMAPIKey: apiKey}, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write temp credentials: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("commit credentials: %w", err)
	}
	return nil
}

func LoadSavedAPIKey(homeDir string) string {
	if strings.TrimSpace(homeDir) == "" {
		return ""
	}
	raw, err := os.ReadFile(CredentialsPath(homeDir))
	if err != nil {
		return ""
	}
	var creds localCredentials
	if err := json.Unmarshal(raw, &creds); err != nil {
		return ""
	}
	return strings.TrimSpace(creds.LLMAPIKey)
}

// ResolveAPIKey returns the effective API key (environment variable takes precedence over local credentials.json).
func (c Config) ResolveAPIKey(homeDir string) (key string, source string) {
	if c.LLM.APIKeyEnv != "" {
		if v := strings.TrimSpace(os.Getenv(c.LLM.APIKeyEnv)); v != "" {
			return v, "env:" + c.LLM.APIKeyEnv
		}
	}
	if saved := LoadSavedAPIKey(homeDir); saved != "" {
		return saved, "credentials.json"
	}
	return "", ""
}

// SetKey updates a dotted configuration field cleanly and validates its value.
func (c *Config) SetKey(key, value string) error {
	key = strings.TrimSpace(strings.ToLower(key))
	value = strings.TrimSpace(value)
	switch key {
	case "collector.mode":
		if value != "auto" && value != "wake" && value != "hook" {
			return fmt.Errorf("invalid collector.mode %q (expected auto|wake|hook)", value)
		}
		c.Collector.Mode = value
	case "collector.wake_db_path":
		c.Collector.WakeDBPath = value
	case "llm.provider":
		if value != "openai" && value != "anthropic" && value != "gemini" && value != "ollama" && value != "none" {
			return fmt.Errorf("invalid llm.provider %q (expected openai|anthropic|gemini|ollama|none)", value)
		}
		c.LLM.Provider = value
		switch value {
		case "openai":
			if c.LLM.BaseURL == "" {
				c.LLM.BaseURL = "https://api.openai.com/v1"
			}
			if c.LLM.APIKeyEnv == "" {
				c.LLM.APIKeyEnv = "OPENAI_API_KEY"
			}
		case "anthropic":
			if c.LLM.BaseURL == "" || strings.Contains(c.LLM.BaseURL, "openai.com") {
				c.LLM.BaseURL = "https://api.anthropic.com"
			}
			c.LLM.APIKeyEnv = "ANTHROPIC_API_KEY"
		case "gemini":
			if c.LLM.BaseURL == "" || strings.Contains(c.LLM.BaseURL, "openai.com") {
				c.LLM.BaseURL = "https://generativelanguage.googleapis.com"
			}
			c.LLM.APIKeyEnv = "GEMINI_API_KEY"
		case "ollama":
			c.LLM.BaseURL = "http://127.0.0.1:11434"
			c.LLM.APIKeyEnv = ""
		}
	case "llm.base_url":
		c.LLM.BaseURL = strings.TrimRight(value, "/")
	case "llm.model":
		c.LLM.Model = value
	case "llm.api_key_env":
		c.LLM.APIKeyEnv = value
	case "llm.thinking":
		v := strings.ToLower(value)
		if v != "default" && v != "enabled" && v != "disabled" {
			return fmt.Errorf("invalid llm.thinking %q (expected default|enabled|disabled)", value)
		}
		c.LLM.Thinking = v
	case "llm.json_mode":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid llm.json_mode %q (expected true|false)", value)
		}
		c.LLM.JSONMode = b
	case "llm.timeout_s":
		n, err := strconv.Atoi(value)
		if err != nil || n < 5 || n > 600 {
			return fmt.Errorf("invalid llm.timeout_s %q (expected integer 5..600)", value)
		}
		c.LLM.TimeoutS = n
	case "limits.global_profile_max_lines":
		n, err := strconv.Atoi(value)
		if err != nil || n < 5 || n > 200 {
			return fmt.Errorf("invalid limits.global_profile_max_lines %q (expected integer 5..200)", value)
		}
		c.Limits.GlobalProfileMaxLines = n
	case "limits.project_notes_max_lines":
		n, err := strconv.Atoi(value)
		if err != nil || n < 5 || n > 300 {
			return fmt.Errorf("invalid limits.project_notes_max_lines %q (expected integer 5..300)", value)
		}
		c.Limits.ProjectNotesMaxLines = n
	case "limits.sync_batch_messages":
		n, err := strconv.Atoi(value)
		if err != nil || n < 5 || n > 500 {
			return fmt.Errorf("invalid limits.sync_batch_messages %q (expected integer 5..500)", value)
		}
		c.Limits.SyncBatchMessages = n
	case "injection.timeout_ms":
		n, err := strconv.Atoi(value)
		if err != nil || n < 20 || n > 5000 {
			return fmt.Errorf("invalid injection.timeout_ms %q (expected integer 20..5000)", value)
		}
		c.Injection.TimeoutMS = n
	case "injection.recall_limit":
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || n > 10 {
			return fmt.Errorf("invalid injection.recall_limit %q (expected integer 0..10)", value)
		}
		c.Injection.RecallLimit = n
	case "injection.min_score":
		f, err := strconv.ParseFloat(value, 64)
		if err != nil || f < 0 || f > 20 {
			return fmt.Errorf("invalid injection.min_score %q (expected float 0..20)", value)
		}
		c.Injection.MinScore = f
	case "injection.prompt_recall":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid injection.prompt_recall %q (expected true|false)", value)
		}
		c.Injection.PromptRecall = b
	case "injection.enabled":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid injection.enabled %q (expected true|false)", value)
		}
		c.Injection.Enabled = b
	case "sync.auto_trigger":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid sync.auto_trigger %q (expected true|false)", value)
		}
		c.Sync.AutoTrigger = b
	case "sync.cooldown_seconds":
		n, err := strconv.Atoi(value)
		if err != nil || n < 30 || n > 86400 {
			return fmt.Errorf("invalid sync.cooldown_seconds %q (expected integer 30..86400)", value)
		}
		c.Sync.CooldownSeconds = n
	case "sync.min_new_messages":
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 200 {
			return fmt.Errorf("invalid sync.min_new_messages %q (expected integer 1..200)", value)
		}
		c.Sync.MinNewMessages = n
	case "sync.idle_grace_seconds":
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || n > 3600 {
			return fmt.Errorf("invalid sync.idle_grace_seconds %q (expected integer 0..3600)", value)
		}
		c.Sync.IdleGraceSeconds = n
	case "sync.max_batches_per_run":
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 50 {
			return fmt.Errorf("invalid sync.max_batches_per_run %q (expected integer 1..50)", value)
		}
		c.Sync.MaxBatchesPerRun = n
	default:
		return fmt.Errorf("unknown config key %q", key)
	}
	return nil
}

// SanitizedMap returns a secret-safe view of configuration for printing.
func (c Config) SanitizedMap(homeDir string) map[string]any {
	keyStatus := "not-required"
	if c.LLM.Provider != "ollama" && c.LLM.Provider != "none" {
		if _, src := c.ResolveAPIKey(homeDir); src != "" {
			keyStatus = "set (" + src + ")"
		} else if c.LLM.APIKeyEnv != "" {
			keyStatus = "missing (set env " + c.LLM.APIKeyEnv + " or run `pro-memory setup --api-key <key>`)"
		} else {
			keyStatus = "missing (run `pro-memory setup --api-key <key>`)"
		}
	}
	return map[string]any{
		"version": c.Version,
		"collector": map[string]any{
			"mode":         c.Collector.Mode,
			"wake_db_path": c.Collector.WakeDBPath,
		},
		"llm": map[string]any{
			"provider":       c.LLM.Provider,
			"base_url":       c.LLM.BaseURL,
			"model":          c.LLM.Model,
			"api_key_env":    c.LLM.APIKeyEnv,
			"api_key_status": keyStatus,
			"thinking":       c.LLM.Thinking,
			"json_mode":      c.LLM.JSONMode,
			"timeout_s":      c.LLM.TimeoutS,
		},
		"limits":    c.Limits,
		"injection": c.Injection,
		"sync":      c.Sync,
	}
}
