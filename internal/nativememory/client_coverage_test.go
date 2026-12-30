package nativememory

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
)

// A registered transcript adapter is not evidence of a native memory store.
// Exercise the real discovery -> list -> search -> read -> edit boundary
// independently for every entry, including rules-only and unsupported clients.
func TestClientNativeCoverage(t *testing.T) {
	type sample struct {
		file, kind                string
		project, manual, writable bool
	}
	cases := map[string]sample{
		"codex":            {".codex/memories/extensions/ad_hoc/notes/note.md", "memory", false, false, true},
		"claude":           {".claude/projects/unknown/memory/topic.md", "memory", true, true, true},
		"gemini":           {".gemini/tmp/test/memory/topic.md", "memory", true, false, true},
		"cursor":           {"repo/.cursor/rules/style.mdc", "instruction", true, false, false},
		"cursor_ide":       {"repo/.cursorrules", "instruction", true, false, false},
		"factory":          {"repo/.factory/AGENTS.md", "instruction", true, false, false},
		"antigravity":      {".gemini/antigravity/knowledge/test/artifacts/topic.md", "memory", false, false, false},
		"hermes":           {".hermes/profiles/p1/memories/USER.md", "memory", false, false, true},
		"opencode":         {".local/share/opencode/files/memory/topic.md", "memory", false, false, true},
		"kilo":             {".local/share/kilo/memory/unknown/corrections.md", "memory", true, true, false},
		"kilocode":         {".local/share/kilo/memory/unknown/environment.md", "memory", true, true, false},
		"copilot":          {"repo/.github/instructions/tool.instructions.md", "instruction", true, false, false},
		"openclaw":         {".openclaw/workspace-lab/memory/day.md", "memory", false, false, true},
		"pi":               {".pi/agent/SYSTEM.md", "instruction", false, false, false},
		"omp":              {".omp/agent/memories/unknown/learned.md", "memory", true, true, false},
		"kimi":             {".kimi-code/SYSTEM.md", "instruction", false, false, false},
		"deepseek_harness": {".dsh/AGENTS.md", "instruction", false, false, false},
		"workbuddy":        {"repo/.codebuddy/rules/style.mdc", "instruction", true, false, false},
		"codebuddy":        {".codebuddy/memories/global/topic.md", "memory", false, false, true},
		"kiro":             {"repo/.kiro/steering/style.md", "instruction", true, false, false},
		"alma":             {".config/alma/bots/demo/MEMORY.md", "memory", false, false, true},
		"finch":            {"finch-home/MEMORY.md", "memory", false, false, false},
		"qoder":            {".qoder/memory/topic.md", "memory", false, false, true},
		"qwen_work":        {".qwenworkcn/awareness/main/USER.md", "memory", false, false, false},
		"qwen_legacy":      {"qoderwork/awareness/main/memory/day.md", "memory", false, false, false},
		"grok":             {".grok/memory/MEMORY.md", "memory", false, false, true},
		"grok_bot":         {".grokbot/MEMORY.md", "", false, false, false},
		"zcode":            {".zcode/cli/memories/projects/unknown/memory/topic.md", "memory", true, true, false},
		"mimo":             {".local/share/mimocode/memory/global/MEMORY-topic.md", "memory", false, false, false},
		"devin":            {".devin/rules/style.md", "instruction", false, false, false},
		"trae_cn":          {".trae-cn/memory/user_profile.md", "memory", false, false, true},
		"craft":            {".craft-agent/workspaces/demo/projects/unknown/MEMORY.md", "memory", true, true, false},
		"doubao":           {".doubao/MEMORY.md", "", false, false, false},
	}
	ids := config.SourceIDs()
	for id := range cases {
		if !slices.Contains(ids, id) {
			t.Fatalf("fixture for unknown agent %s", id)
		}
	}
	for _, id := range ids {
		t.Run(id, func(t *testing.T) {
			tc, ok := cases[id]
			if !ok {
				t.Fatalf("add a native capability sample for %s", id)
			}
			home := t.TempDir()
			const original = "原始内容，本地核验用例。"
			path := writeFixture(t, home, tc.file, original)
			project := filepath.Dir(writeFixture(t, home, "repo/other.txt", "unrelated"))
			in := DiscoveryInput{Home: home, ProjectRoot: project, Agent: id, CurrentOnly: true}
			if id == "finch" {
				in.Roots = map[string]string{id: filepath.Dir(path)}
			}
			if id == "gemini" {
				writeFixture(t, home, ".gemini/tmp/test/.project_root", project)
			}
			var g Grant
			for _, auto := range []bool{false, true} {
				in.AutoOnly = auto
				page, err := Discover(t.Context(), in)
				if err != nil {
					t.Fatal(err)
				}
				if tc.kind == "" || auto && tc.manual {
					if len(page.Items) != 0 {
						t.Fatalf("unexpected native discovery: %+v", page.Items)
					}
					continue
				}
				if len(page.Items) != 1 {
					t.Fatalf("auto=%v, expected one location, got %+v", auto, page)
				}
				c := page.Items[0]
				if c.Agent != id || c.Kind != tc.kind || c.ProjectOnly != tc.project || c.ManualOnly != tc.manual ||
					c.Count != 1 || c.Path != path && c.Path != filepath.Dir(path) {
					t.Fatalf("wrong native candidate: %+v", c)
				}
				g = Grant{Agent: id, Path: c.Path, ID: "selected"}
				if c.ProjectOnly {
					g.ProjectKey = "sample-project"
				}
			}
			if tc.kind == "" {
				return
			}
			if _, err := Validate(g); err != nil {
				t.Fatal(err)
			}
			entry, hit := only(t, g, ""), only(t, g, "本地核验")
			if entry.Kind != tc.kind || entry.Snippet != "" || hit.Ref != entry.Ref || !strings.Contains(hit.Snippet, "本地核验") {
				t.Fatalf("inventory and search diverged: %+v, %+v", entry, hit)
			}
			d, err := Read(t.Context(), g, hit.Ref, 0, 100)
			if err != nil || d.Kind != tc.kind || d.Body != original || d.Version == "" {
				t.Fatalf("read: %+v %v", d, err)
			}
			testClientEditBoundary(t, g, d, path, original, tc.writable)
		})
	}
}

func testClientEditBoundary(t *testing.T, g Grant, d Detail, path, original string, writable bool) {
	t.Helper()
	vault := t.TempDir()
	in := EditInput{Action: "replace", Grant: g.ID, Ref: d.Ref, Version: d.Version, Old: "原始内容", Text: "核实后的内容"}
	if _, err := Edit(t.Context(), vault, g, in, allowWrite); err == nil {
		t.Fatal("read-only grant allowed preview")
	}
	g.Writable = true
	if !writable {
		if _, err := Edit(t.Context(), vault, g, in, allowWrite); err == nil {
			t.Fatal("protected format allowed preview")
		}
		assertFile(t, path, original)
		return
	}
	in = previewEdit(t, vault, g, in)
	assertFile(t, path, original)
	result, err := Edit(t.Context(), vault, g, in, allowWrite)
	if err != nil || !result.Applied || result.Backup == "" {
		t.Fatalf("apply: %+v %v", result, err)
	}
	assertFile(t, path, strings.Replace(original, in.Old, in.Text, 1))
	restore := previewEdit(t, vault, g, EditInput{Action: "restore", Grant: g.ID, Ref: d.Ref, Version: result.Version, Backup: result.Backup})
	if r, err := Edit(t.Context(), vault, g, restore, allowWrite); err != nil || !r.Applied {
		t.Fatalf("restore: %+v %v", r, err)
	}
	assertFile(t, path, original)
}
