package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHistoryRetentionPerAccount(t *testing.T) {
	svc, base := openTest(t)
	ctx := t.Context()
	main, extra := filepath.Join(base, "main"), filepath.Join(base, "second")
	now := time.Now()
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for root, days := range map[string]int{main: 90, extra: 5} {
		if err := os.MkdirAll(filepath.Join(root, "projects", "bucket"), 0700); err != nil {
			t.Fatal(err)
		}
		write(filepath.Join(root, "settings.json"), fmt.Sprintf(`{"cleanupPeriodDays":%d}`, days))
		body := fmt.Sprintf(`{"entrypoint":"cli","sessionId":"one","type":"user","uuid":"a","timestamp":%d,"cwd":%q,"message":{"role":"user","content":"question"}}`, now.Unix(), base)
		path := filepath.Join(root, "projects", "bucket", "one.jsonl")
		write(path, body+"\n")
	}
	if _, err := svc.SetConfigs([][2]string{{"collector.root.claude", main}, {"collector.extra_roots.claude", ExtraRootsValue([]string{extra})}}); err != nil {
		t.Fatal(err)
	}
	if report, err := svc.RefreshSources(ctx, "claude", nil); err != nil || report.Sources != 2 || report.Added != 2 {
		t.Fatal(report, err)
	}
	p, err := svc.History(ctx, HistoryFilter{Host: "claude"})
	if err != nil || len(p.Threads) != 2 {
		t.Fatal(p, err)
	}
	for _, thread := range p.Threads {
		a, err := svc.HistoryActions(ctx, thread)
		if err != nil {
			t.Fatal(err)
		}
		if thread.Host == "claude" {
			if a.RetentionWarning != "" {
				t.Fatal("wrong account policy", a.RetentionWarning)
			}
			continue
		}
		if thread.Host != SourceGrantID("claude", extra) || !strings.Contains(a.RetentionWarning, "此账号设置的 5 天") {
			t.Fatal("extra account policy missing", a.RetentionWarning)
		}
		// A settings-only change must take effect on the next source check.
		write(filepath.Join(extra, "settings.json"), `{"cleanupPeriodDays":180}`)
		a, err = svc.HistoryActions(ctx, thread)
		if err != nil || a.RetentionWarning != "" {
			t.Fatal("stale settings", err, a.RetentionWarning)
		}
	}
}
