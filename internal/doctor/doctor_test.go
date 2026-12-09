package doctor

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/hook"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestBuildSyncPipelineCheck(t *testing.T) {
	now := time.Now().Unix()

	// 1) Healthy pipeline
	okChk := buildSyncPipelineCheck(store.Stats{
		PendingQueue: 0,
		Watermarks: map[string]string{
			collector.WakeSourceName:  "1000",
			hook.LastSyncWatermarkKey: strconv.FormatInt(now-60, 10),
			hook.LastSpawnWatermarkKey: strconv.FormatInt(now-30, 10),
		},
	}, "", 0, 1000, true)
	if okChk.Status != "ok" {
		t.Fatalf("expected healthy check=ok, got %+v", okChk)
	}

	// 2) Recorded sync error -> warn
	errChk := buildSyncPipelineCheck(store.Stats{
		PendingQueue: 12,
		Watermarks: map[string]string{
			collector.WakeSourceName:  "1000",
			hook.LastSyncWatermarkKey: strconv.FormatInt(now-3600, 10),
		},
	}, "project=demo (parse_error): no JSON object", now-120, 1500, true)
	if errChk.Status != "warn" || !strings.Contains(errChk.Detail, "parse_error") {
		t.Fatalf("expected warn with error detail, got %+v", errChk)
	}

	// 3) Stalled background spawn (>30m gap with backlog) -> warn
	stallChk := buildSyncPipelineCheck(store.Stats{
		PendingQueue: 5,
		Watermarks: map[string]string{
			collector.WakeSourceName:  "1000",
			hook.LastSyncWatermarkKey: strconv.FormatInt(now-7200, 10),
			hook.LastSpawnWatermarkKey: strconv.FormatInt(now-60, 10),
		},
	}, "", 0, 1200, true)
	if stallChk.Status != "warn" || !strings.Contains(stallChk.Detail, "stalled") {
		t.Fatalf("expected stalled warn, got %+v", stallChk)
	}
}
