package historysource

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeRetentionFixture(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestHistoryRetentionPolicy(t *testing.T) {
	const (
		cli     = `{"entrypoint":"cli"}`
		desktop = `{"entrypoint":"claude-desktop-3p"}`
		cowork  = `{"entrypoint":"local-agent"}`
		week    = `{"cleanupPeriodDays":7}`
		ten     = `{"cleanupPeriodDays":10}`
	)
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.Local)
	for _, tc := range []struct {
		name, settings, remote, body string
		age                          int
		want                         string
	}{
		{"short configured period", "\ufeff" + ten, "", cli, 3, "2027-01-05"},
		{"before window", ten, "", cli, 2, ""},
		{"long configured period", `{"cleanupPeriodDays":365}`, "", cli, 50, ""},
		{"empty settings", "\ufeff \n", "", cli, 23, "默认 30 天估算"},
		{"numeric integral value", `{"cleanupPeriodDays":10.0}`, "", cli, 10, "下次清理"},
		{"zero invalid", `{"cleanupPeriodDays":0}`, "", cli, 40, ""},
		{"decimal invalid", `{"cleanupPeriodDays":1.5}`, "", cli, 40, ""},
		{"string invalid", `{"cleanupPeriodDays":"10"}`, "", cli, 40, ""},
		{"null invalid", `{"cleanupPeriodDays":null}`, "", cli, 40, ""},
		{"object required", "[]", "", cli, 40, ""},
		{"overflow avoided", `{"cleanupPeriodDays":999999999999999999999}`, "", cli, 40, ""},
		{"desktop opened", week, "", desktop + "\n" + cli, 33, ""},
		{"cowork last", week, "", cli + "\n" + cowork, 33, ""},
		{"desktop in middle", week, "", cli + "\n" + desktop + "\n" + cli, 7, "此账号设置的 7 天"},
		{"desktop unlimited", `{"desktopSessionCleanupPeriodDays":0}`, "", desktop, 40, ""},
		{"desktop extended", `{"cleanupPeriodDays":10,"desktopSessionCleanupPeriodDays":45}`, "", desktop, 26, ""},
		{"desktop longer due", `{"cleanupPeriodDays":10,"desktopSessionCleanupPeriodDays":45}`, "", desktop, 41, "此账号设置的 45 天"},
		{"both periods required", `{"cleanupPeriodDays":45,"desktopSessionCleanupPeriodDays":10}`, "", desktop, 26, ""},
		{"managed period overrides exemption", ten, week, desktop, 1, "托管设置的 7 天"},
		{"managed desktop affects desktop only", ten, `{"desktopSessionCleanupPeriodDays":60}`, cli, 10, "此账号设置的 10 天"},
		{"managed desktop due", ten, `{"desktopSessionCleanupPeriodDays":60}`, cowork, 58, "托管设置的 60 天"},
		{"managed desktop exemption", `{"cleanupPeriodDays":7,"desktopSessionCleanupPeriodDays":10}`, `{"desktopSessionCleanupPeriodDays":0}`, cowork, 40, ""},
		{"samples tail", week, "", cli + "\n" + strings.Repeat(" ", 512<<10) + "\n" + desktop, 10, ""},
		{"long CLI", week, "", cli + "\n" + strings.Repeat(" ", 512<<10) + "\n" + cli, 10, "下次清理"},
		{"unknown tail", week, "", cli + "\n" + strings.Repeat(" ", 512<<10), 10, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			home := filepath.Join(base, "account")
			writeRetentionFixture(t, filepath.Join(home, "settings.json"), tc.settings)
			if tc.remote != "" {
				writeRetentionFixture(t, filepath.Join(home, "remote-settings.json"), tc.remote)
			}
			rel := filepath.Join("account", "projects", "workspace", "session.jsonl")
			file := filepath.Join(base, rel)
			writeRetentionFixture(t, file, tc.body)
			stamp := now.Add(-time.Duration(tc.age) * claudeDay)
			if err := os.Chtimes(file, stamp, stamp); err != nil {
				t.Fatal(err)
			}
			root, err := openHistoryRoot(base)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			info, err := sourceStat(root, rel)
			if err != nil {
				t.Fatal(err)
			}
			got := claudeRetention(root, rel, info, now)
			if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestHistoryRetentionManagedFragments(t *testing.T) {
	base := t.TempDir()
	writeRetentionFixture(t, filepath.Join(base, "remote-settings.json"), `{"cleanupPeriodDays":10}`)
	writeRetentionFixture(t, filepath.Join(base, "remote-settings.d", "20.json"), `{"cleanupPeriodDays":20}`)
	writeRetentionFixture(t, filepath.Join(base, "remote-settings.d", "11.json"), `{"cleanupPeriodDays":11}`)
	root, err := openHistoryRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if policy, valid := claudePolicyAt(root, "."); !valid || !policy.managed || policy.days != 20 || policy.desktopDays != 20 {
		t.Fatal(policy, valid)
	}
}

type measuredClaudeLog struct {
	*strings.Reader
	read int
}

func (log *measuredClaudeLog) ReadAt(buf []byte, off int64) (int, error) {
	n, err := log.Reader.ReadAt(buf, off)
	log.read += n
	return n, err
}

func TestHistoryRetentionReadBudget(t *testing.T) {
	const cli = `{"entrypoint":"cli"}`
	const desktop = `{"entrypoint":"claude-desktop"}`
	for _, first := range []string{desktop, cli} {
		body := first + "\n" + strings.Repeat(" ", 2<<20) + "\n" + cli
		log := &measuredClaudeLog{Reader: strings.NewReader(body)}
		got, known := claudeDesktop(log, int64(len(body)))
		if !known || got != (first == desktop) {
			t.Fatal("wrong desktop classification", got, known)
		}
		if log.read > 384<<10 || got && log.read > 128<<10 {
			t.Fatal("unbounded transcript read", log.read)
		}
	}
}

func TestHistoryRetentionSettingsIsolation(t *testing.T) {
	parent := t.TempDir()
	outside := filepath.Join(parent, "settings.json")
	writeRetentionFixture(t, outside, `{"cleanupPeriodDays":2}`)
	base := filepath.Join(parent, "account")
	writeRetentionFixture(t, filepath.Join(base, "settings.json"), strings.Repeat(" ", 1<<20)+`{"cleanupPeriodDays":7}`)
	root, err := openHistoryRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	check := func(home string) {
		t.Helper()
		if p, valid := claudePolicyAt(root, home); !valid || p.configured || p.days != 30 {
			t.Fatal("unavailable settings should only allow a default estimate", p, valid)
		}
	}
	check(".")
	check("..")
	t.Run("linked settings", func(t *testing.T) {
		if err := os.Mkdir(filepath.Join(base, "other"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(base, "other", "settings.json")); err != nil {
			t.Skip("symlink unavailable")
		}
		check("other")
	})
}

func TestHistoryRetentionUsesFileTimeOnly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	root := filepath.Join(home, ".claude", "projects")
	if err := os.MkdirAll(filepath.Join(root, "bucket"), 0700); err != nil {
		t.Fatal(err)
	}
	dir, err := openHistoryRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	rel := filepath.Join("bucket", "chat.jsonl")
	path := filepath.Join(root, rel)
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.Local)
	check := func(body string, days int) string {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		when := now.Add(-time.Duration(days) * 24 * time.Hour)
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
		info, err := sourceStat(dir, rel)
		if err != nil {
			t.Fatal(err)
		}
		return claudeRetention(dir, rel, info, now)
	}
	const cli = `{"entrypoint":"cli","timestamp":"1998-01-01","body":"not shown"}`
	if s := check(cli, 22); s != "" {
		t.Fatal(s)
	}
	if s := check(cli, 23); !strings.Contains(s, "2027-01-05") || !strings.Contains(s, "默认") || strings.Contains(s, "not shown") {
		t.Fatal(s)
	}
	if s := check(cli+"\n"+`{"entrypoint":"claude-desktop"}`, 33); s != "" {
		t.Fatal(s)
	}
	if s := check(`{"entrypoint":"local_agent"}`+"\n"+cli, 33); s != "" {
		t.Fatal(s)
	}
	t.Setenv("USERPROFILE", filepath.Dir(home))
	t.Setenv("HOME", filepath.Dir(home))
	if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(`{"cleanupPeriodDays":365}`), 0600); err != nil {
		t.Fatal(err)
	}
	// A different account does not authorize reading above its projects grant.
	if s := check(cli, 33); !strings.Contains(s, "默认 30 天估算") || !strings.Contains(s, "2026-12-26") {
		t.Fatal(s)
	}
}
