package app

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/native/testdata/clients"
)

func TestAccountRefreshAndStatus(t *testing.T) {
	for _, host := range []string{"claude", "antigravity"} {
		t.Run(host, func(t *testing.T) {
			svc, base := openTest(t)
			ctx := t.Context()
			main, second, missing := filepath.Join(base, "main"), filepath.Join(base, "second"), filepath.Join(base, "missing")
			at := time.Now().Unix() - 120
			for path, msg := range map[string]string{main: "first account", second: "second account"} {
				if err := clients.Write(path, host, base, msg, "reply", at); err != nil {
					t.Fatal(err)
				}
			}
			extraKey := "collector.extra_roots." + host
			if _, err := svc.SetConfigs([][2]string{{"collector.root." + host, main}, {extraKey, ExtraRootsValue([]string{second, missing})}, {"collector.history", "true"}}); err != nil {
				t.Fatal(err)
			}
			var progress []SourceProgress
			result, err := svc.RefreshSources(ctx, host, func(p SourceProgress) { progress = append(progress, p) })
			if err != nil || result.Sources != 3 || result.Added != 4 || !slices.Equal(result.Failed, []string{host}) || !slices.Equal(progress, []SourceProgress{{host, 1, 3}, {host, 2, 3}, {host, 3, 3}}) {
				t.Fatal(result, progress, err)
			}
			status, err := svc.SyncStatus()
			if err != nil {
				t.Fatal(err)
			}
			secondID := SourceGrantID(host, second)
			missingID := SourceGrantID(host, missing)
			if status.SourceDirectories[secondID].State != "ok" || status.SourceDirectories[missingID].State != "unavailable" {
				t.Fatal(status.SourceDirectories)
			}
			n := slices.IndexFunc(status.Sources, func(src SourceStatus) bool { return src.Host == host })
			if n < 0 || status.Sources[n].State != "partial" || status.Sources[n].Files != 2 || status.PendingCaptures != 4 {
				t.Fatal(status)
			}
			if again, err := svc.RefreshSources(ctx, host, nil); err != nil || again.Added != 0 {
				t.Fatal("duplicate captures", again, err)
			}
			page, err := svc.History(ctx, HistoryFilter{Host: host})
			if err != nil || page.Total != 2 || len(page.HostCounts) != 1 || page.HostCounts[host] != 2 {
				t.Fatal(page, err)
			}
			if _, err := svc.SetConfigs([][2]string{{"collector.root." + host, ""}, {extraKey, ExtraRootsValue([]string{second})}}); err != nil {
				t.Fatal(err)
			}
			if err := svc.RescanSource(ctx, host); err != nil {
				t.Fatal("extra-only host", err)
			}
			only, err := svc.History(ctx, HistoryFilter{Host: host})
			if err != nil || only.Total != 1 || only.Threads[0].Host != secondID {
				t.Fatal(only, err)
			}
			result, err = svc.RefreshSources(ctx, host, func(p SourceProgress) {
				if _, err := svc.SetConfig(extraKey, ""); err != nil {
					t.Fatal(err)
				}
			})
			if !errors.Is(err, errScanGrant) || result.Sources != 0 {
				t.Fatal("reported revoked results", result, err)
			}
			if _, err := svc.Transcript(ctx, only.Threads[0], "", 0, 0, 5); !errors.Is(err, ErrHistoryUnavailable) {
				t.Fatal("revoked transcript", err)
			}
		})
	}
}

func TestAccountDraftCannotRestoreRevokedSibling(t *testing.T) {
	svc, base := openTest(t)
	key := "collector.extra_roots.claude"
	old := filepath.Join(base, "old")
	saved := ExtraRootsValue([]string{old})
	if _, err := svc.SetConfig(key, saved); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetConfig(key, ""); err != nil {
		t.Fatal(err)
	}
	draft := ExtraRootsValue([]string{old, filepath.Join(base, "another")})
	if _, err := svc.SetConfigsFrom([][2]string{{"collector.history", "true"}, {key, draft}}, map[string]string{key: saved}); !errors.Is(err, ErrGrantDraftChanged) {
		t.Fatal("stale account draft was not rejected", err)
	}
	cfg, err := svc.ReloadConfig()
	if err != nil || cfg.Collector.History || len(cfg.Collector.ActiveRoots()) > 0 {
		t.Fatal("partial stale save", err)
	}
}

func TestExtractionDraftRejectsReplacedSource(t *testing.T) {
	svc, base := openTest(t)
	const key, root = "collector.extract.claude", "collector.root.claude"
	prev, next := filepath.Join(base, "prev"), filepath.Join(base, "next")
	if _, err := svc.SetConfigs([][2]string{{key, "false"}, {root, prev}}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetConfig(root, next); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetConfigsFrom([][2]string{{"collector.history", "true"}, {key, "true"}}, map[string]string{key: "false", root: prev}); !errors.Is(err, ErrGrantDraftChanged) {
		t.Fatal("stale extraction draft accepted", err)
	}
	if cfg := svc.Config(); cfg.Collector.ExtractEnabled("claude") || cfg.Collector.History || cfg.Collector.ActiveRoots()["claude"] != next {
		t.Fatal("stale extraction draft partially saved")
	}
}
