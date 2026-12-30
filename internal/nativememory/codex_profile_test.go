package nativememory

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodexCurrentSelection(t *testing.T) {
	for _, tc := range []struct{ name, config, dirs, selected, status string }{
		{"legacy", "", "1", "memories", "current"},
		{"modern", "", "2", "memories_v2", "current"},
		{"conflict", "", "12", "", "uncertain"},
		{"invalid", "[memories]\nversion='v3'", "12", "", "uncertain"},
		{"syntax", "[memories", "12", "", "uncertain"},
		{"empty current", "[memories]\nversion='v2'", "1", "", "unavailable"},
		{"missing selected", "[memories]\nversion='v2'", "", "", "unavailable"},
		{"legacy active", "[memories]\nversion='v1'\ndual_write=true", "12", "memories", "current"},
		{"modern active", "[memories]\nversion='v2'", "12", "memories_v2", "current"},
		{"dual disabled", "[memories]\ndual_write=false", "12", "memories", "current"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			base := filepath.Join(home, ".codex")
			for _, n := range []string{"2", "1"} {
				if !strings.Contains(tc.dirs, n) {
					continue
				}
				root := "memories_v2"
				if n == "1" {
					root = "memories"
				}
				writeFixture(t, base, root+"/extensions/ad_hoc/notes/note.md", "private")
				writeFixture(t, base, root+"/memory_summary.md", "private")
				writeFixture(t, base, root+"/rollout_summaries/report.md", "private")
				writeFixture(t, base, root+"_1.sqlite", "metadata")
			}
			if tc.config != "" {
				writeFixture(t, base, "config.toml", tc.config)
			}
			writeFixture(t, base, "rules/standard.rules", "private")
			for _, auto := range []bool{false, true} {
				in := DiscoveryInput{Home: home, Agent: "codex", CurrentOnly: true, AutoOnly: auto}
				page, err := Discover(t.Context(), in)
				if err != nil || page.CodexStatus != tc.status {
					t.Fatalf("wrong status %s / %v", page.CodexStatus, err)
				}
				count := 1
				if tc.selected != "" {
					count += 4
				}
				if len(page.Items) != count {
					t.Fatalf("entry count %d for %s: %+v", len(page.Items), tc.selected, page.Items)
				}
				for _, item := range page.Items {
					rel, _ := filepath.Rel(base, item.Path)
					if rel == "rules" {
						continue
					}
					if !strings.HasPrefix(rel, tc.selected+string(filepath.Separator)) && rel != tc.selected && rel != tc.selected+"_1.sqlite" {
						t.Fatal("mixed generations", rel)
					}
				}
			}
		})
	}
}
func TestCodexProfileOverride(t *testing.T) {
	home, other := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", other)
	old := writeFixture(t, home, ".codex/memories/MEMORY.md", "legacy")
	newFile := writeFixture(t, other, "memories_v2/extensions/ad_hoc/notes/note.md", "new")
	in := DiscoveryInput{Agent: "codex", CurrentOnly: true, Roots: map[string]string{"codex": filepath.Join(home, ".codex")}}
	p, err := Discover(t.Context(), in)
	if err != nil || len(p.Items) != 1 || p.Items[0].Path != filepath.Dir(newFile) {
		t.Fatal("overrode active CODEX_HOME", p, err)
	}
	if CurrentCodexGrant(t.Context(), Grant{Agent: "codex", Path: old}, in) {
		t.Fatal("old grant retained after switch")
	}
}

func TestCodexDesktopEvidenceRequiresAuthorizedBoundLaunch(t *testing.T) {
	home := t.TempDir()
	base := filepath.Join(home, ".codex")
	for _, dir := range []string{"memories", "memories_v2"} {
		writeFixture(t, base, dir+"/extensions/ad_hoc/notes/note.md", "private")
	}
	const id = "aaaaaaaa-0000-0000-0000-000000000001"
	const version = "0.180.0-alpha.5"
	launch := func(dir, role string) string {
		root := filepath.ToSlash(filepath.Join(base, dir))
		text := "## Memory\r\nRead a matching rollout under `" + root + "/rollout_summaries/`\nappend a small Markdown note under `" + root + "/extensions/ad_hoc/notes/`\n========= MEMORY_SUMMARY BEGINS ========="
		encoded, _ := json.Marshal(text)
		return fmt.Sprintf(`{"type":"session_meta","payload":{"id":"%s","originator":"Codex Desktop","source":"vscode","cli_version":"%s"}}
{"type":"event_msg","payload":{"type":"task_started"}}
{"type":"response_item","payload":{"type":"message","role":"%s","content":[{"type":"input_text","text":%s}]}}
`, id, version, role, encoded)
	}
	path := writeFixture(t, base, "sessions/2026/12/30/rollout-2026-12-30T12-00-00-"+id+".jsonl", launch("memories_v2", "developer"))
	db, err := sql.Open("sqlite", filepath.Join(base, "state_5.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("CREATE TABLE threads(id, rollout_path,cli_version,originator,source,archived,created_at)"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO threads VALUES(?,?,?,'Codex Desktop','vscode',0,42)", id, path, version); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	in := DiscoveryInput{Home: home, CurrentOnly: true, Agent: "codex"}
	for _, scope := range []string{"", filepath.Join(base, "sessions"), filepath.Join(home, "other")} {
		in.CodexHistoryRoots = []string{scope}
		if p := codexStore(t.Context(), base, in); p.status != "uncertain" {
			t.Fatal("unapproved index read", p)
		}
	}
	in.CodexHistoryRoots = []string{base}
	for _, row := range []struct{ data, want string }{
		{launch("memories_v2", "developer"), "memories_v2"},
		{launch("memories", "developer"), "memories"},
		{launch("memories_v2", "user"), ""},
		{launch("memories_v2", "assistant"), ""},
		{launch("other", "developer"), ""},
		{strings.Replace(launch("memories_v2", "developer"), version, "0.1", 1), ""},
		{strings.Replace(launch("memories_v2", "developer"), id, "111", 1), ""},
		{strings.Replace(launch("memories_v2", "developer"), "task_started", "user_message", 1), ""},
	} {
		if err := os.WriteFile(path, []byte(row.data), 0600); err != nil {
			t.Fatal(err)
		}
		if got := codexStore(t.Context(), base, in); got.dir != row.want {
			t.Fatalf("got %+v, expected %q", got, row.want)
		}
	}
	if err := os.WriteFile(path, []byte(launch("memories_v2", "developer")), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(base, "memories_v2"), filepath.Join(base, "offline")); err != nil {
		t.Fatal(err)
	}
	if p := codexStore(t.Context(), base, in); p.status != "unavailable" {
		t.Fatal("fell back to inactive store", p)
	}
}
