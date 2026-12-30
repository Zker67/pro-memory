package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const (
	DefaultGlobalMaxLines    = 25
	DefaultProjectMaxLines   = 40
	DefaultGlobalMaxBytes    = 2400
	DefaultProjectMaxBytes   = 4096
	DefaultInjectTimeoutMS   = 150
	DefaultRecallLimit       = 3
	DefaultRecallMinScore    = 2.2
	DefaultBatchSize         = 40
	DefaultLLMTimeoutS       = 60
	DefaultSyncCooldownS     = 300
	DefaultSyncMinMessages   = 1
	DefaultSyncIdleGraceS    = 120
	DefaultSyncMaxWaitS      = 600
	DefaultSyncMaxBatches    = 5
	DefaultMaxMessageAgeDays = 14
	DefaultDecisionTimeoutMS = 2000
	DefaultMaxCandidates     = 80
	DefaultMinNoul           = 0.55
	DefaultCrossProjectLimit = 2
	DefaultPlannedTTLDays    = 7
	DefaultTombstoneDays     = 180
	DefaultProjectIndexLines = 6
	DefaultProjectIndexBytes = 600
	EnvHome                  = "PRO_MEMORY_HOME"
)

// Config defines persistent local configuration stored in ~/.pro-memory/config.json.
// Secrets should be provided via environment variables referenced by APIKeyEnv.
type Config struct {
	Version     int             `json:"version"`
	Service     ServiceConfig   `json:"service"`
	Hosts       HostsConfig     `json:"hosts"`
	FolderRules []FolderRule    `json:"folder_rules,omitempty"`
	Collector   CollectorConfig `json:"collector"`
	LLM         LLMConfig       `json:"llm"`
	Recall      RecallConfig    `json:"recall"`
	Limits      LimitsConfig    `json:"limits"`
	Injection   InjectionConfig `json:"injection"`
	Sync        SyncConfig      `json:"sync"`
}

// Clone detaches mutable settings, including permissions to read native files.
func (c Config) Clone() Config {
	c.Hosts.Disabled = slices.Clone(c.Hosts.Disabled)
	c.FolderRules = slices.Clone(c.FolderRules)
	c.Collector.Roots = maps.Clone(c.Collector.Roots)
	c.Collector.ExtraRoots = cloneExtraRoots(c.Collector.ExtraRoots)
	c.Collector.ExtractDisabled = slices.Clone(c.Collector.ExtractDisabled)
	c.Collector.Since = maps.Clone(c.Collector.Since)
	return c
}

// ServiceConfig controls whether pro-memory runs hooks and background sync at all.
type ServiceConfig struct {
	Enabled bool `json:"enabled"`
}

// HostsConfig controls per-host Hook injection and recall only.
type HostsConfig struct {
	Disabled []string `json:"disabled,omitempty"`
}

var validHosts = []string{"claude", "codex", "antigravity", "gemini", "cursor", "factory"}

// ValidHosts returns the supported agent host identifiers in canonical order.
func ValidHosts() []string {
	out := make([]string, len(validHosts))
	copy(out, validHosts)
	return out
}

// NormalizeHost canonicalizes a host name and reports whether it is supported.
func NormalizeHost(host string) (string, bool) {
	h := strings.ToLower(strings.TrimSpace(host))
	for _, v := range validHosts {
		if h == v {
			return h, true
		}
	}
	return "", false
}

type CollectorConfig struct {
	Mode               string              `json:"mode"` // native | off
	Roots              map[string]string   `json:"roots,omitempty"`
	ExtraRoots         map[string][]string `json:"extra_roots,omitempty"`
	ExtractDisabled    []string            `json:"extract_disabled,omitempty"`
	History            bool                `json:"history"`
	Since              map[string]int64    `json:"since,omitempty"`
	LegacyMode         string              `json:"-"`
	CodegDBPath        string              `json:"codeg_db_path,omitempty"`
	SkipSubagents      bool                `json:"skip_subagents"`
	FinalAssistantOnly bool                `json:"final_assistant_only"`
	MaxMessageAgeDays  int                 `json:"max_message_age_days"`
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

type RecallConfig struct {
	Mode              string  `json:"mode"`                  // local | decision
	Provider          string  `json:"provider,omitempty"`    // jev
	BaseURL           string  `json:"base_url,omitempty"`    // https://api.typesafe.ai
	Model             string  `json:"model,omitempty"`       // jev-latest
	APIKeyEnv         string  `json:"api_key_env,omitempty"` // TYPESAFE_API_KEY
	TimeoutMS         int     `json:"timeout_ms"`            // 2000
	MaxCandidates     int     `json:"max_candidates"`        // 80 (<=255)
	MinNoul           float64 `json:"min_noul"`              // 0.55
	FallbackLocal     bool    `json:"fallback_local"`        // true
	CrossProject      bool    `json:"cross_project"`         // true
	CrossProjectLimit int     `json:"cross_project_limit"`   // 2 (1..5)
	HubRouteAll       bool    `json:"hub_route_all"`         // true
	ProjectJevRoute   bool    `json:"project_jev_route"`     // false
	EnforceRealm      bool    `json:"enforce_realm"`         // true
}

type localCredentials struct {
	LLMAPIKey    string `json:"llm_api_key,omitempty"`
	RecallAPIKey string `json:"recall_api_key,omitempty"`
}

type LimitsConfig struct {
	GlobalProfileMaxLines int `json:"global_profile_max_lines"`
	ProjectNotesMaxLines  int `json:"project_notes_max_lines"`
	GlobalProfileMaxBytes int `json:"global_profile_max_bytes"`
	ProjectNotesMaxBytes  int `json:"project_notes_max_bytes"`
	SyncBatchMessages     int `json:"sync_batch_messages"`
	ProjectIndexMaxLines  int `json:"project_index_max_lines"`
	ProjectIndexMaxBytes  int `json:"project_index_max_bytes"`
}

type InjectionConfig struct {
	TimeoutMS    int     `json:"timeout_ms"`
	RecallLimit  int     `json:"recall_limit"`
	MinScore     float64 `json:"min_score"`
	PromptRecall bool    `json:"prompt_recall"`
	Enabled      bool    `json:"enabled"`
	// HubLightHeader keeps SessionStart in role=hub roots to the global profile plus a minimal hub block,
	// and mounts a targeted sub-project's notes on demand at prompt time instead of the hub's mixed notes.
	HubLightHeader bool `json:"hub_light_header"`
}

type SyncConfig struct {
	AutoTrigger            bool `json:"auto_trigger"`
	CooldownSeconds        int  `json:"cooldown_seconds"`
	MinNewMessages         int  `json:"min_new_messages"`
	IdleGraceSeconds       int  `json:"idle_grace_seconds"`
	MaxWaitSeconds         int  `json:"max_wait_seconds"`
	MaxBatchesPerRun       int  `json:"max_batches_per_run"`
	RouteFromHub           bool `json:"route_from_hub"`
	AllowCrossProjectWrite bool `json:"allow_cross_project_write"`
	PlannedTTLDays         int  `json:"planned_ttl_days"`
	TombstoneDays          int  `json:"tombstone_days"`
}

// Default provides the compatibility baseline for decoding existing files,
// including versions that predate per-host Hook controls. Use Load at startup.
func Default() Config {
	return Config{
		Version: 1,
		Service: ServiceConfig{
			Enabled: true,
		},
		Collector: CollectorConfig{
			Mode:               "native",
			Roots:              map[string]string{},
			ExtraRoots:         map[string][]string{},
			Since:              map[string]int64{},
			SkipSubagents:      true,
			FinalAssistantOnly: true,
			MaxMessageAgeDays:  DefaultMaxMessageAgeDays,
		},
		LLM: LLMConfig{
			Provider:  "openai",
			BaseURL:   "https://api.deepseek.com/v1",
			Model:     "deepseek-v4.1-flash",
			APIKeyEnv: "DEEPSEEK_API_KEY",
			Thinking:  "disabled",
			JSONMode:  true,
			TimeoutS:  DefaultLLMTimeoutS,
		},
		Recall: RecallConfig{
			Mode:              "local",
			Provider:          "jev",
			BaseURL:           "https://api.typesafe.ai",
			Model:             "jev-latest",
			APIKeyEnv:         "TYPESAFE_API_KEY",
			TimeoutMS:         DefaultDecisionTimeoutMS,
			MaxCandidates:     DefaultMaxCandidates,
			MinNoul:           DefaultMinNoul,
			FallbackLocal:     true,
			CrossProject:      true,
			CrossProjectLimit: DefaultCrossProjectLimit,
			HubRouteAll:       true,
			ProjectJevRoute:   false,
			EnforceRealm:      true,
		},
		Limits: LimitsConfig{
			GlobalProfileMaxLines: DefaultGlobalMaxLines,
			ProjectNotesMaxLines:  DefaultProjectMaxLines,
			GlobalProfileMaxBytes: DefaultGlobalMaxBytes,
			ProjectNotesMaxBytes:  DefaultProjectMaxBytes,
			SyncBatchMessages:     DefaultBatchSize,
			ProjectIndexMaxLines:  DefaultProjectIndexLines,
			ProjectIndexMaxBytes:  DefaultProjectIndexBytes,
		},
		Injection: InjectionConfig{
			TimeoutMS:      DefaultInjectTimeoutMS,
			RecallLimit:    DefaultRecallLimit,
			MinScore:       DefaultRecallMinScore,
			PromptRecall:   true,
			Enabled:        true,
			HubLightHeader: true,
		},
		Sync: SyncConfig{
			AutoTrigger:            true,
			CooldownSeconds:        DefaultSyncCooldownS,
			MinNewMessages:         DefaultSyncMinMessages,
			IdleGraceSeconds:       DefaultSyncIdleGraceS,
			MaxWaitSeconds:         DefaultSyncMaxWaitS,
			MaxBatchesPerRun:       DefaultSyncMaxBatches,
			RouteFromHub:           true,
			AllowCrossProjectWrite: false,
			PlannedTTLDays:         DefaultPlannedTTLDays,
			TombstoneDays:          DefaultTombstoneDays,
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

func Load(homeDir string) (Config, error) {
	cfg := Default()
	path := ConfigPath(homeDir)
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			// Only a fresh install starts with every Hook off. Keeping the
			// master switch on lets the user enable one host independently.
			cfg.Hosts.Disabled = ValidHosts()
			return cfg, nil
		}
		return cfg, fmt.Errorf("read config %s: %w", path, err)
	}
	if err := cfg.decode(raw); err != nil {
		return cfg, fmt.Errorf("parse config %s: %w", path, err)
	}
	if err := cfg.Collector.validateRoots(homeDir); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func Save(homeDir string, cfg Config) error {
	if err := cfg.validateFolderRules(); err != nil {
		return err
	}
	cfg.Normalize()
	if err := os.MkdirAll(homeDir, 0o700); err != nil {
		return fmt.Errorf("create home dir %s: %w", homeDir, err)
	}
	if err := cfg.prepareCollectorSave(homeDir); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	data = append(data, '\n')
	path := ConfigPath(homeDir)
	// A reader may briefly block replacement on Windows. Keep each
	// writer's staged bytes private throughout the retry window.
	tmp, err := os.CreateTemp(homeDir, ".config-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp config: %w", err)
	}
	_, writeErr := tmp.Write(data)
	if err := errors.Join(writeErr, tmp.Close()); err != nil {
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := replaceConfig(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("commit config %s: %w", path, err)
	}
	return nil
}

func (c *Config) Normalize() {
	if c.Version <= 0 {
		c.Version = 1
	}
	c.Hosts.Disabled = normalizeHostList(c.Hosts.Disabled)
	c.Collector.normalizeSources()
	if c.Collector.MaxMessageAgeDays < 0 {
		c.Collector.MaxMessageAgeDays = DefaultMaxMessageAgeDays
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
	if c.Recall.Mode == "" {
		c.Recall.Mode = "local"
	}
	if c.Recall.Provider == "" {
		c.Recall.Provider = "jev"
	}
	if c.Recall.BaseURL == "" {
		c.Recall.BaseURL = "https://api.typesafe.ai"
	}
	if c.Recall.Model == "" {
		c.Recall.Model = "jev-latest"
	}
	if c.Recall.APIKeyEnv == "" {
		c.Recall.APIKeyEnv = "TYPESAFE_API_KEY"
	}
	if c.Recall.TimeoutMS <= 0 {
		c.Recall.TimeoutMS = DefaultDecisionTimeoutMS
	}
	if c.Recall.MaxCandidates <= 0 {
		c.Recall.MaxCandidates = DefaultMaxCandidates
	}
	if c.Recall.MaxCandidates > 255 {
		c.Recall.MaxCandidates = 255
	}
	if c.Recall.MinNoul <= 0 || c.Recall.MinNoul >= 1 {
		c.Recall.MinNoul = DefaultMinNoul
	}
	if c.Recall.CrossProjectLimit <= 0 {
		c.Recall.CrossProjectLimit = DefaultCrossProjectLimit
	}
	if c.Recall.CrossProjectLimit > 5 {
		c.Recall.CrossProjectLimit = 5
	}
	if c.Limits.GlobalProfileMaxLines <= 0 {
		c.Limits.GlobalProfileMaxLines = DefaultGlobalMaxLines
	}
	if c.Limits.ProjectNotesMaxLines <= 0 {
		c.Limits.ProjectNotesMaxLines = DefaultProjectMaxLines
	}
	if c.Limits.GlobalProfileMaxBytes <= 0 {
		c.Limits.GlobalProfileMaxBytes = DefaultGlobalMaxBytes
	}
	if c.Limits.ProjectNotesMaxBytes <= 0 {
		c.Limits.ProjectNotesMaxBytes = DefaultProjectMaxBytes
	}
	if c.Limits.SyncBatchMessages <= 0 {
		c.Limits.SyncBatchMessages = DefaultBatchSize
	}
	// 0 explicitly disables the boot index slot; only negative values fall back to defaults.
	if c.Limits.ProjectIndexMaxLines < 0 {
		c.Limits.ProjectIndexMaxLines = DefaultProjectIndexLines
	}
	if c.Limits.ProjectIndexMaxBytes <= 0 {
		c.Limits.ProjectIndexMaxBytes = DefaultProjectIndexBytes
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
	if c.Sync.CooldownSeconds < 0 {
		c.Sync.CooldownSeconds = DefaultSyncCooldownS
	}
	if c.Sync.MinNewMessages <= 0 {
		c.Sync.MinNewMessages = DefaultSyncMinMessages
	}
	if c.Sync.IdleGraceSeconds < 0 {
		c.Sync.IdleGraceSeconds = DefaultSyncIdleGraceS
	}
	if c.Sync.MaxWaitSeconds <= 0 {
		c.Sync.MaxWaitSeconds = DefaultSyncMaxWaitS
	}
	if c.Sync.MaxBatchesPerRun <= 0 {
		c.Sync.MaxBatchesPerRun = DefaultSyncMaxBatches
	}
	// 0 explicitly disables planned TTL / tombstones; only negative values fall back to defaults.
	if c.Sync.PlannedTTLDays < 0 {
		c.Sync.PlannedTTLDays = DefaultPlannedTTLDays
	}
	if c.Sync.TombstoneDays < 0 {
		c.Sync.TombstoneDays = DefaultTombstoneDays
	}
}

func loadCredentials(homeDir string) localCredentials {
	if strings.TrimSpace(homeDir) == "" {
		return localCredentials{}
	}
	raw, err := os.ReadFile(CredentialsPath(homeDir))
	if err != nil {
		return localCredentials{}
	}
	var creds localCredentials
	_ = json.Unmarshal(raw, &creds)
	return creds
}

func writeCredentials(homeDir string, creds localCredentials) error {
	if err := os.MkdirAll(homeDir, 0o700); err != nil {
		return fmt.Errorf("create home dir %s: %w", homeDir, err)
	}
	path := CredentialsPath(homeDir)
	if strings.TrimSpace(creds.LLMAPIKey) == "" && strings.TrimSpace(creds.RecallAPIKey) == "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	data, err := json.MarshalIndent(creds, "", "  ")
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

// SaveAPIKey stores the consolidation LLM API key in an isolated 0600 credentials.json file (never inside config.json).
func SaveAPIKey(homeDir, apiKey string) error {
	creds := loadCredentials(homeDir)
	creds.LLMAPIKey = strings.TrimSpace(apiKey)
	return writeCredentials(homeDir, creds)
}

// SaveRecallAPIKey stores the decision-model (e.g. Jev) API key in isolated credentials.json.
func SaveRecallAPIKey(homeDir, apiKey string) error {
	creds := loadCredentials(homeDir)
	creds.RecallAPIKey = strings.TrimSpace(apiKey)
	return writeCredentials(homeDir, creds)
}

func LoadSavedAPIKey(homeDir string) string {
	return strings.TrimSpace(loadCredentials(homeDir).LLMAPIKey)
}

func LoadSavedRecallAPIKey(homeDir string) string {
	return strings.TrimSpace(loadCredentials(homeDir).RecallAPIKey)
}

// ResolveAPIKey returns the effective LLM API key (env var takes precedence over local credentials.json).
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

// ResolveRecallAPIKey returns the effective decision-model API key (env var takes precedence over credentials.json).
func (c Config) ResolveRecallAPIKey(homeDir string) (key string, source string) {
	if c.Recall.APIKeyEnv != "" {
		if v := strings.TrimSpace(os.Getenv(c.Recall.APIKeyEnv)); v != "" {
			return v, "env:" + c.Recall.APIKeyEnv
		}
	}
	if saved := LoadSavedRecallAPIKey(homeDir); saved != "" {
		return saved, "credentials.json"
	}
	return "", ""
}

// SetKey updates a dotted configuration field cleanly and validates its value.
func (c *Config) SetKey(key, value string) error {
	key = strings.TrimSpace(strings.ToLower(key))
	value = strings.TrimSpace(value)
	if host, ok := strings.CutPrefix(key, "collector.root."); ok {
		return c.Collector.setRoot(host, value)
	}
	if host, ok := strings.CutPrefix(key, "collector.extra_roots."); ok {
		return c.Collector.setExtraRoots(host, value)
	}
	if host, ok := strings.CutPrefix(key, "collector.extract."); ok {
		return c.Collector.setExtractEnabled(host, value)
	}
	switch key {
	case "folder_rules":
		var rules []FolderRule
		if err := json.Unmarshal([]byte(value), &rules); err != nil || rules == nil {
			return errors.New("folder_rules requires a JSON array of path, mode and optional recursive")
		}
		next := Config{FolderRules: rules}
		if err := next.validateFolderRules(); err != nil {
			return err
		}
		c.FolderRules = next.FolderRules
	case "collector.mode":
		if value != "native" && value != "off" {
			return fmt.Errorf("collector.mode requires native or off; authorize a directory with collector.root.<host>")
		}
		c.Collector.Mode = value
	case "collector.wake_db_path":
		return errors.New("collector.wake_db_path was removed; authorize a session directory with collector.root.<host>")
	case "collector.history":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return errors.New("collector.history requires true or false")
		}
		c.Collector.History = b
	case "collector.codeg_db_path":
		if value != "" && !filepath.IsAbs(value) {
			return fmt.Errorf("collector.codeg_db_path requires an absolute path")
		}
		c.Collector.CodegDBPath = value
	case "collector.skip_subagents":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid collector.skip_subagents %q (expected true|false)", value)
		}
		c.Collector.SkipSubagents = b
	case "collector.final_assistant_only":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid collector.final_assistant_only %q (expected true|false)", value)
		}
		c.Collector.FinalAssistantOnly = b
	case "collector.max_message_age_days":
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || n > 365 {
			return fmt.Errorf("invalid collector.max_message_age_days %q (expected integer 0..365)", value)
		}
		c.Collector.MaxMessageAgeDays = n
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
			if c.LLM.BaseURL == "" || strings.Contains(c.LLM.BaseURL, "openai.com") || strings.Contains(c.LLM.BaseURL, "deepseek.com") {
				c.LLM.BaseURL = "https://api.anthropic.com"
			}
			c.LLM.APIKeyEnv = "ANTHROPIC_API_KEY"
		case "gemini":
			if c.LLM.BaseURL == "" || strings.Contains(c.LLM.BaseURL, "openai.com") || strings.Contains(c.LLM.BaseURL, "deepseek.com") {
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
	case "recall.mode":
		v := strings.ToLower(value)
		if v != "local" && v != "decision" {
			return fmt.Errorf("invalid recall.mode %q (expected local|decision)", value)
		}
		c.Recall.Mode = v
	case "recall.provider":
		v := strings.ToLower(value)
		if v != "jev" {
			return fmt.Errorf("invalid recall.provider %q (expected jev)", value)
		}
		c.Recall.Provider = v
	case "recall.base_url":
		c.Recall.BaseURL = strings.TrimRight(value, "/")
	case "recall.model":
		c.Recall.Model = value
	case "recall.api_key_env":
		c.Recall.APIKeyEnv = value
	case "recall.timeout_ms":
		n, err := strconv.Atoi(value)
		if err != nil || n < 50 || n > 10000 {
			return fmt.Errorf("invalid recall.timeout_ms %q (expected integer 50..10000)", value)
		}
		c.Recall.TimeoutMS = n
	case "recall.max_candidates":
		n, err := strconv.Atoi(value)
		if err != nil || n < 2 || n > 255 {
			return fmt.Errorf("invalid recall.max_candidates %q (expected integer 2..255)", value)
		}
		c.Recall.MaxCandidates = n
	case "recall.min_noul":
		f, err := strconv.ParseFloat(value, 64)
		if err != nil || f <= 0 || f >= 1 {
			return fmt.Errorf("invalid recall.min_noul %q (expected float 0..1 exclusive)", value)
		}
		c.Recall.MinNoul = f
	case "recall.fallback_local":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid recall.fallback_local %q (expected true|false)", value)
		}
		c.Recall.FallbackLocal = b
	case "recall.cross_project":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid recall.cross_project %q (expected true|false)", value)
		}
		c.Recall.CrossProject = b
	case "recall.cross_project_limit":
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 5 {
			return fmt.Errorf("invalid recall.cross_project_limit %q (expected integer 1..5)", value)
		}
		c.Recall.CrossProjectLimit = n
	case "recall.hub_route_all":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid recall.hub_route_all %q (expected true|false)", value)
		}
		c.Recall.HubRouteAll = b
	case "recall.project_jev_route":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid recall.project_jev_route %q (expected true|false)", value)
		}
		c.Recall.ProjectJevRoute = b
	case "recall.enforce_realm":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid recall.enforce_realm %q (expected true|false)", value)
		}
		c.Recall.EnforceRealm = b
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
	case "limits.global_profile_max_bytes":
		n, err := strconv.Atoi(value)
		if err != nil || n < 512 || n > 16384 {
			return fmt.Errorf("invalid limits.global_profile_max_bytes %q (expected integer 512..16384)", value)
		}
		c.Limits.GlobalProfileMaxBytes = n
	case "limits.project_notes_max_bytes":
		n, err := strconv.Atoi(value)
		if err != nil || n < 512 || n > 32768 {
			return fmt.Errorf("invalid limits.project_notes_max_bytes %q (expected integer 512..32768)", value)
		}
		c.Limits.ProjectNotesMaxBytes = n
	case "limits.sync_batch_messages":
		n, err := strconv.Atoi(value)
		if err != nil || n < 5 || n > 500 {
			return fmt.Errorf("invalid limits.sync_batch_messages %q (expected integer 5..500)", value)
		}
		c.Limits.SyncBatchMessages = n
	case "limits.project_index_max_lines":
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || n > 20 {
			return fmt.Errorf("invalid limits.project_index_max_lines %q (expected integer 0..20, 0 disables)", value)
		}
		c.Limits.ProjectIndexMaxLines = n
	case "limits.project_index_max_bytes":
		n, err := strconv.Atoi(value)
		if err != nil || n < 120 || n > 4096 {
			return fmt.Errorf("invalid limits.project_index_max_bytes %q (expected integer 120..4096)", value)
		}
		c.Limits.ProjectIndexMaxBytes = n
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
	case "injection.hub_light_header":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid injection.hub_light_header %q (expected true|false)", value)
		}
		c.Injection.HubLightHeader = b
	case "sync.auto_trigger":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid sync.auto_trigger %q (expected true|false)", value)
		}
		c.Sync.AutoTrigger = b
	case "sync.cooldown_seconds":
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || n > 86400 {
			return fmt.Errorf("invalid sync.cooldown_seconds %q (expected integer 0..86400)", value)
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
	case "sync.max_wait_seconds":
		n, err := strconv.Atoi(value)
		if err != nil || n < 10 || n > 7200 {
			return fmt.Errorf("invalid sync.max_wait_seconds %q (expected integer 10..7200)", value)
		}
		c.Sync.MaxWaitSeconds = n
	case "sync.max_batches_per_run":
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 50 {
			return fmt.Errorf("invalid sync.max_batches_per_run %q (expected integer 1..50)", value)
		}
		c.Sync.MaxBatchesPerRun = n
	case "sync.route_from_hub":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid sync.route_from_hub %q (expected true|false)", value)
		}
		c.Sync.RouteFromHub = b
	case "sync.allow_cross_project_write":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid sync.allow_cross_project_write %q (expected true|false)", value)
		}
		c.Sync.AllowCrossProjectWrite = b
	case "sync.planned_ttl_days":
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || n > 3650 {
			return fmt.Errorf("invalid sync.planned_ttl_days %q (expected integer 0..3650, 0 disables)", value)
		}
		c.Sync.PlannedTTLDays = n
	case "sync.tombstone_days":
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || n > 3650 {
			return fmt.Errorf("invalid sync.tombstone_days %q (expected integer 0..3650, 0 disables)", value)
		}
		c.Sync.TombstoneDays = n
	case "service.enabled":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid service.enabled %q (expected true|false)", value)
		}
		c.Service.Enabled = b
	case "hosts.disabled":
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			c.Hosts.Disabled = nil
			return nil
		}
		parts := strings.Split(trimmed, ",")
		parsed := make([]string, 0, len(parts))
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			norm, ok := NormalizeHost(p)
			if !ok {
				return fmt.Errorf("invalid hosts.disabled entry %q (expected %s)", p, strings.Join(validHosts, "|"))
			}
			parsed = append(parsed, norm)
		}
		c.Hosts.Disabled = normalizeHostList(parsed)
	default:
		return fmt.Errorf("unknown config key %q", key)
	}
	return nil
}

// IsHostDisabled reports whether this host's Hook is disabled.
func (c Config) IsHostDisabled(host string) bool {
	norm, ok := NormalizeHost(host)
	if !ok {
		return false
	}
	for _, h := range c.Hosts.Disabled {
		if strings.EqualFold(h, norm) {
			return true
		}
	}
	return false
}

// SetHostDisabled toggles a single host in c.Hosts.Disabled.
func (c *Config) SetHostDisabled(host string, disabled bool) error {
	norm, ok := NormalizeHost(host)
	if !ok {
		return fmt.Errorf("unsupported host %q (expected %s)", host, strings.Join(validHosts, "|"))
	}
	filtered := make([]string, 0, len(c.Hosts.Disabled)+1)
	for _, h := range c.Hosts.Disabled {
		if hn, ok := NormalizeHost(h); ok && hn != norm {
			filtered = append(filtered, hn)
		}
	}
	if disabled {
		filtered = append(filtered, norm)
	}
	c.Hosts.Disabled = normalizeHostList(filtered)
	return nil
}

func normalizeHostList(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	for _, raw := range in {
		if h, ok := NormalizeHost(raw); ok {
			seen[h] = true
		}
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]string, 0, len(seen))
	for _, h := range validHosts {
		if seen[h] {
			out = append(out, h)
		}
	}
	return out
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
	recallKeyStatus := "not-required (local mode)"
	if c.Recall.Mode == "decision" {
		if _, src := c.ResolveRecallAPIKey(homeDir); src != "" {
			recallKeyStatus = "set (" + src + ")"
		} else {
			recallKeyStatus = "missing (set env " + c.Recall.APIKeyEnv + " or run `pro-memory config set recall.api_key <key>`)"
		}
	}
	return map[string]any{
		"version":      c.Version,
		"service":      c.Service,
		"hosts":        c.Hosts,
		"folder_rules": slices.Clone(c.FolderRules),
		"collector": map[string]any{
			"mode":                 c.Collector.Mode,
			"roots":                maps.Clone(c.Collector.Roots),
			"extra_roots":          cloneExtraRoots(c.Collector.ExtraRoots),
			"extract_disabled":     slices.Clone(c.Collector.ExtractDisabled),
			"history":              c.Collector.History,
			"since":                maps.Clone(c.Collector.Since),
			"migration":            c.Collector.MigrationHint(),
			"codeg_db_path":        c.Collector.CodegDBPath,
			"skip_subagents":       c.Collector.SkipSubagents,
			"final_assistant_only": c.Collector.FinalAssistantOnly,
			"max_message_age_days": c.Collector.MaxMessageAgeDays,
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
		"recall": map[string]any{
			"mode":                c.Recall.Mode,
			"provider":            c.Recall.Provider,
			"base_url":            c.Recall.BaseURL,
			"model":               c.Recall.Model,
			"api_key_env":         c.Recall.APIKeyEnv,
			"api_key_status":      recallKeyStatus,
			"timeout_ms":          c.Recall.TimeoutMS,
			"max_candidates":      c.Recall.MaxCandidates,
			"min_noul":            c.Recall.MinNoul,
			"fallback_local":      c.Recall.FallbackLocal,
			"cross_project":       c.Recall.CrossProject,
			"cross_project_limit": c.Recall.CrossProjectLimit,
			"hub_route_all":       c.Recall.HubRouteAll,
			"project_jev_route":   c.Recall.ProjectJevRoute,
			"enforce_realm":       c.Recall.EnforceRealm,
		},
		"limits":    c.Limits,
		"injection": c.Injection,
		"sync":      c.Sync,
	}
}
