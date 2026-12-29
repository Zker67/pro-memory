package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/recall"
)

func TestUsageAccountsOncePerRequest(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PRO_MEMORY_HOME", home)
	var log strings.Builder
	enc := json.NewEncoder(&log)
	write := func(age time.Duration, model, stage string, tokens *int64, status int, share float64) {
		t.Helper()
		err := enc.Encode(recall.JevUsage{
			At: time.Now().Add(-age), Model: model, Stage: stage,
			InputTokens: tokens, HTTPStatus: status, RouteShare: share,
			RequestBytes: 100, ElapsedMS: 12,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	zero, ten, shared := int64(0), int64(10), int64(101)
	write(time.Hour, "jev-1.16.0", "project_route", &ten, 200, 0)
	write(time.Hour, "jev-1.16.0", "memory_rank", &ten, 200, 0)
	write(time.Hour, "jev-1.16.0", "route_rank", &shared, 200, 0.5)
	write(time.Hour, "jev-1.16.0", "route_rank", &shared, 200, 0.5)
	write(time.Hour, "jev-1.16.0", "route_rank", nil, 422, 0.5)
	write(time.Hour, "jev-1.16.0", "memory_verify", &zero, 200, 0)
	write(time.Hour, "jev-1.15.0", "memory_verify", nil, 200, 0)
	write(time.Hour, "jev-1.15.0", "write_check", nil, 0, 0)
	write(8*24*time.Hour, "jev-1.15.0", "write_check", &ten, 200, 0)
	err := enc.Encode(recall.JevUsage{
		At: time.Now(), Model: "jev-1.15.0", Stage: "write_check", HTTPStatus: 200,
		RequestBytes: 100, ElapsedMS: 12, Failed: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	log.WriteString("invalid line\n")
	if err := os.WriteFile(filepath.Join(home, "jev-usage.jsonl"), []byte(log.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	read := func(args ...string) usageReport {
		t.Helper()
		out, err := captureStdout(t, func() error { return run(append([]string{"usage", "--json"}, args...)) })
		if err != nil {
			t.Fatal(err)
		}
		var got usageReport
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("JSON: %v (%s)", err, out)
		}
		return got
	}
	got := read()
	if got.Days != 7 || got.Skipped != 1 || got.Total != (usageCounts{Requests: 9, ReportedInputTokens: 222, UnreportedRequests: 4, Errors: 3, RequestBytes: 900, ElapsedMS: 108}) {
		t.Fatalf("totals: %+v", got)
	}
	if got.ByModel["jev-1.16.0"].Requests != 6 || got.ByModel["jev-1.15.0"].UnreportedRequests != 3 ||
		got.ByStage["route_rank"].ReportedInputTokens != 202 || got.ByStage["memory_verify"].UnreportedRequests != 1 ||
		got.Estimated["project_route"] != 111 || got.Estimated["memory_rank"] != 111 {
		t.Fatalf("breakdown: %+v", got)
	}
	if all := read("--days", "0"); all.Total.ReportedInputTokens != 232 || all.Total.Requests != 10 || all.ByStage["write_check"].Requests != 3 {
		t.Fatalf("all days: %+v", all)
	}
	out, err := captureStdout(t, func() error { return cmdUsage(home, nil) })
	if err != nil || !strings.Contains(out, "project_route=111 memory_rank=111") || !strings.Contains(out, "jev-1.15.0") {
		t.Fatalf("text: %q %v", out, err)
	}
}

func TestUsageEmptyAndInvalidArguments(t *testing.T) {
	home := t.TempDir()
	out, err := captureStdout(t, func() error { return cmdUsage(home, nil) })
	if err != nil || !strings.Contains(out, "No Jev requests") {
		t.Fatalf("empty: %q %v", out, err)
	}
	for _, args := range [][]string{{"--days", "-1"}, {"--days", "106752"}, {"extra"}} {
		if cmdUsage(home, args) == nil {
			t.Fatalf("expected invalid arguments: %v", args)
		}
	}
}
