package doctor

import (
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/hook"
)

func TestCoverageUsesOnlyActiveVisibleAccounts(t *testing.T) {
	for _, host := range []string{"claude", "antigravity"} {
		t.Run(host, func(t *testing.T) {
			_, st, cfg, db := coverageFixture(t)
			now := time.Now().Unix()
			first, second, old := t.TempDir(), t.TempDir(), t.TempDir()
			key := config.SourceGrantID(host, second)
			cfg.Collector.Roots = nil
			cfg.Collector.ExtraRoots[host] = []string{second}
			hooks := []hook.HostStatus{{Host: host, Installed: true}}
			check := func(want string) {
				t.Helper()
				got := buildHostCoverageCheck(cfg, st, hooks)
				if got.Status != "ok" || !strings.Contains(got.Detail, want) || strings.Contains(got.Detail, "@") || strings.Contains(got.Detail, "private") {
					t.Fatalf("want %q, got %+v", want, got)
				}
			}
			// Same ID in a revoked primary and another root under the same key must
			// neither increase the denominator nor make a live session ambiguous.
			recordSession(t, db, old, host, "private-shared", now, false)
			recordSession(t, db, old, key, "private-stale", now, false)
			recordSession(t, db, second, key, "private-shared", now, false)
			recordSession(t, db, second, key, "private-shared", now, false)
			recordSession(t, db, second, key, "private-withdrawn", now, false)
			recordSession(t, db, second, key, "private-hidden", now, false)
			if _, err := db.Exec("UPDATE native_messages SET status='withdrawn' WHERE session='private-withdrawn'"); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("INSERT INTO native_origins(file_key,message_row,hidden) SELECT 'retracted',id,1 FROM native_messages WHERE session='private-hidden'"); err != nil {
				t.Fatal(err)
			}
			if _, err := st.CheckAndMarkPrompt("private-shared", "hash"); err != nil {
				t.Fatal(err)
			}
			check(host + "=1/1")
			// A genuine collision across two grants cannot be disambiguated by
			// inject_state. A distinct session under the primary still counts.
			cfg.Collector.Roots = map[string]string{host: first}
			recordSession(t, db, first, host, "private-shared", now, false)
			recordSession(t, db, first, host, "private-unique", now, false)
			check(host + "=0/1 (ambiguous IDs excluded=2)")
			delete(cfg.Collector.ExtraRoots, host)
			check(host + "=1/2")
			cfg.Collector.Roots[host] = t.TempDir()
			check("no active main sessions")
		})
	}
}
