package config

import (
	"os"
	"testing"
)

func TestSyncConfigDefaultsAndSetKey(t *testing.T) {
	cfg := Default()
	if cfg.Sync.IdleGraceSeconds != DefaultSyncIdleGraceS {
		t.Fatalf("expected default idle_grace_seconds=%d, got %d", DefaultSyncIdleGraceS, cfg.Sync.IdleGraceSeconds)
	}
	if cfg.Sync.MaxWaitSeconds != DefaultSyncMaxWaitS {
		t.Fatalf("expected default max_wait_seconds=%d, got %d", DefaultSyncMaxWaitS, cfg.Sync.MaxWaitSeconds)
	}
	if cfg.Sync.MinNewMessages != DefaultSyncMinMessages {
		t.Fatalf("expected default min_new_messages=%d, got %d", DefaultSyncMinMessages, cfg.Sync.MinNewMessages)
	}

	if err := cfg.SetKey("sync.idle_grace_seconds", "45"); err != nil {
		t.Fatalf("set idle_grace_seconds: %v", err)
	}
	if cfg.Sync.IdleGraceSeconds != 45 {
		t.Fatalf("expected idle_grace_seconds=45, got %d", cfg.Sync.IdleGraceSeconds)
	}
	if err := cfg.SetKey("sync.max_wait_seconds", "300"); err != nil {
		t.Fatalf("set max_wait_seconds: %v", err)
	}
	if cfg.Sync.MaxWaitSeconds != 300 {
		t.Fatalf("expected max_wait_seconds=300, got %d", cfg.Sync.MaxWaitSeconds)
	}
	if err := cfg.SetKey("sync.cooldown_seconds", "0"); err != nil {
		t.Fatalf("set cooldown_seconds=0: %v", err)
	}
	if cfg.Sync.CooldownSeconds != 0 {
		t.Fatalf("expected cooldown_seconds=0, got %d", cfg.Sync.CooldownSeconds)
	}
	if err := cfg.SetKey("sync.max_wait_seconds", "5"); err == nil {
		t.Fatalf("expected error for out-of-range sync.max_wait_seconds=5")
	}

	if !cfg.Collector.SkipSubagents || !cfg.Collector.FinalAssistantOnly || cfg.Collector.MaxMessageAgeDays != DefaultMaxMessageAgeDays {
		t.Fatalf("unexpected collector defaults: %+v", cfg.Collector)
	}
	if err := cfg.SetKey("collector.skip_subagents", "false"); err != nil || cfg.Collector.SkipSubagents {
		t.Fatalf("set collector.skip_subagents failed: %v", err)
	}
	if err := cfg.SetKey("collector.final_assistant_only", "false"); err != nil || cfg.Collector.FinalAssistantOnly {
		t.Fatalf("set collector.final_assistant_only failed: %v", err)
	}
	if err := cfg.SetKey("collector.max_message_age_days", "30"); err != nil || cfg.Collector.MaxMessageAgeDays != 30 {
		t.Fatalf("set collector.max_message_age_days failed: %v", err)
	}
	if cfg.Recall.TimeoutMS != DefaultDecisionTimeoutMS || DefaultDecisionTimeoutMS != 2000 {
		t.Fatalf("expected default recall.timeout_ms=2000, got cfg=%d const=%d", cfg.Recall.TimeoutMS, DefaultDecisionTimeoutMS)
	}
	if cfg.Recall.MinNoul != DefaultMinNoul || DefaultMinNoul != 0.55 {
		t.Fatalf("expected default recall.min_noul=0.55, got cfg=%.2f const=%.2f", cfg.Recall.MinNoul, DefaultMinNoul)
	}
}

func TestHubLightHeaderAndPlannedTTLDefaults(t *testing.T) {
	cfg := Default()
	if !cfg.Injection.HubLightHeader {
		t.Fatalf("expected injection.hub_light_header to default to true")
	}
	if DefaultPlannedTTLDays != 7 || cfg.Sync.PlannedTTLDays != 7 {
		t.Fatalf("expected planned TTL default 7 days, got const=%d cfg=%d", DefaultPlannedTTLDays, cfg.Sync.PlannedTTLDays)
	}
	if err := cfg.SetKey("injection.hub_light_header", "false"); err != nil || cfg.Injection.HubLightHeader {
		t.Fatalf("expected hub_light_header=false to apply, err=%v", err)
	}
	if err := cfg.SetKey("injection.hub_light_header", "maybe"); err == nil {
		t.Fatalf("expected invalid hub_light_header value to be rejected")
	}
	if err := cfg.SetKey("sync.planned_ttl_days", "30"); err != nil || cfg.Sync.PlannedTTLDays != 30 {
		t.Fatalf("expected explicit planned_ttl_days=30 to override the default, err=%v", err)
	}

	// Config files written before the key existed keep the new default (on) after Load.
	home := t.TempDir()
	if err := os.WriteFile(ConfigPath(home), []byte(`{"version":1,"injection":{"enabled":true,"prompt_recall":true}}`), 0o600); err != nil {
		t.Fatalf("write legacy config: %v", err)
	}
	loaded, err := Load(home)
	if err != nil || !loaded.Injection.HubLightHeader {
		t.Fatalf("expected legacy config without hub_light_header to load as true, err=%v", err)
	}
}
