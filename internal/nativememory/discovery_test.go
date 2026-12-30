package nativememory

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiscoverProfilesAndFormats(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	for _, tc := range []struct {
		agent, file, kind string
		project, folder   bool
	}{
		{"qwen_work", ".qwenworkcn/awareness/main/USER.md", "memory", false, false},
		{"qwen_legacy", "qoderwork/awareness/main/memory/day.md", "memory", false, true},
		{"codebuddy", "AppData/Local/CodeBuddyExtension/Data/Public/.memories/choice.mdc", "memory", false, true},
		{"codebuddy", ".codebuddy/memories/global/MEMORY.md", "memory", false, true},
		{"mimo", ".local/share/mimocode/memory/projects/acct-private/MEMORY-topic.md", "memory", true, true},
		{"craft", ".craft-agent/workspaces/work/projects/acct-private/MEMORY.md", "memory", true, false},
		{"antigravity", ".gemini/antigravity/knowledge/acct-private/artifacts/info.md", "memory", false, true},
		{"grok", ".grok/memory-v2/workspaces/acct-private/MEMORY.md", "summary", true, false},
		{"gemini", ".gemini/tmp/legacy/memory/GEMINI.md", "memory", true, true},
		{"codex", ".codex/memories_v2/rollout_summaries/info.md", "summary", false, true},
		{"alma", ".config/alma/bots/acct-private/MEMORY.md", "memory", false, false},
		{"devin", ".devin/rules/style.md", "instruction", false, true},
		{"kimi", ".kimi-code/SYSTEM.md", "instruction", false, false},
		{"kiro", ".kiro/identities/acct-private/memories/readme.md", "document", false, true},
		{"claude", ".claude/projects/acct-private/memory/topic.md", "memory", true, true},
		{"claude", ".claude/agent-memory/helper/MEMORY.md", "memory", false, true},
		{"claude", "repo/.claude/agent-memory-local/bot/MEMORY.md", "memory", true, true},
		{"claude", "repo/CLAUDE.local.md", "instruction", true, false},
		{"gemini", ".gemini/tmp/acct-private/memory/preferences.md", "memory", true, true},
		{"codex", ".codex/memories/MEMORY.md", "memory", false, true},
		{"codex", ".codex/memories/rollout_summaries/detail.md", "summary", false, true},
		{"codex", ".codex/memories/extensions/ad_hoc/notes/new.md", "memory", false, true},
		{"codex", ".codex/rules/default.rules", "instruction", false, true},
		{"hermes", ".hermes/profiles/acct-private/memories/USER.md", "memory", false, true},
		{"hermes", "AppData/Local/hermes/memories/MEMORY.md", "memory", false, true},
		{"openclaw", ".openclaw/workspace-acct-private/memory/day.md", "memory", false, true},
		{"openclaw", ".openclaw/workspace/USER.md", "memory", false, false},
		{"alma", ".config/alma/memory/day.md", "memory", false, true},
		{"grok", ".grok/memory/acct-private/MEMORY.md", "memory", true, false},
		{"qoder", ".qoder/projects/acct-private/memory/MEMORY.md", "memory", true, true},
		{"codebuddy", ".codebuddy/projects/acct-private/memory/topic.md", "memory", true, true},
		{"zcode", ".zcode/cli/memories/projects/acct-private/memory/topic.md", "memory", true, true},
		{"trae_cn", ".trae-cn/memory/projects/acct-private/project_memory.md", "memory", true, false},
		{"opencode", ".local/share/opencode/files/memory/projects/acct-private/topic.md", "memory", true, true},
		{"kilo", ".local/share/kilo/memory/acct-private/corrections.md", "memory", true, false},
		{"copilot", "repo/.github/instructions/tool.instructions.md", "instruction", true, true},
		{"omp", ".omp/agent/memories/acct-private/learned.md", "memory", true, true},
		{"omp", ".omp/agent/memories/sharpshooter/acct-private/product.md", "memory", true, true},
		{"omp", ".omp/agent/memories/acct-private/rollout_summaries/topic.md", "summary", true, true},
	} {
		t.Run(tc.agent+"/"+tc.file, func(t *testing.T) {
			want := writeFixture(t, home, tc.file, "private-body")
			if tc.folder {
				want = filepath.Dir(want)
			}
			page, err := Discover(t.Context(), DiscoveryInput{Home: home, Agent: tc.agent, ProjectRoot: filepath.Join(home, "repo")})
			if err != nil {
				t.Fatal(err)
			}
			wire, err := json.Marshal(page)
			if err != nil || strings.Contains(string(wire), "private-body") || strings.Contains(string(wire), "acct-private") {
				t.Fatal("leaked private fields")
			}
			for _, c := range page.Items {
				if c.Path != want {
					continue
				}
				if c.Agent != tc.agent || c.ProjectOnly != tc.project || c.Kind != tc.kind || c.Count != 1 || c.Label == "" {
					t.Fatal(c)
				}
				g := Grant{ID: "fixture", Path: c.Path, Agent: tc.agent}
				if tc.project {
					g.ProjectKey = "demo"
				}
				if _, err := Validate(g); err != nil {
					t.Fatal(err)
				}
				if hit := only(t, g, "private-body"); hit.Kind != tc.kind {
					t.Fatal(hit)
				}
				return
			}
			t.Fatalf("missing %s: %+v", want, page)
		})
	}
}

func TestDiscoveryMetadataIsolation(t *testing.T) {
	home, other := t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", other)
	writeFixture(t, other, "memories/MEMORY.md", "outside")
	writeFixture(t, home, ".codex/memories_1.sqlite", "invalid schema")
	writeFixture(t, home, ".codex/memories/MEMORY.md", "private")
	writeFixture(t, home, ".codex/memories/skills/skill.md", "no")
	writeFixture(t, home, ".codex/memories/credentials.md", "no")
	writeFixture(t, home, ".codex/memories/sessions.jsonl", "no")
	writeFixture(t, home, ".codex/sessions/MEMORY.md", "no")
	writeFixture(t, home, ".claude/projects/secrets/memory/topic.md", "no")
	writeFixture(t, home, ".gemini/tmp/user/chats/part.md", "no")
	writeFixture(t, home, ".hermes/memories/USER.md", "private")
	writeFixture(t, home, ".hermes/memories/MEMORY.md", "private")
	writeFixture(t, home, ".pro-memory/memories/MEMORY.md", "no")
	in := DiscoveryInput{Home: home, Roots: map[string]string{"codex": filepath.Join(home, ".codex/sessions")}, ExtraRoots: map[string][]string{"codex": {filepath.Join(home, ".pro-memory")}}}
	page, err := Discover(t.Context(), in)
	if err != nil || len(page.Items) != 3 {
		t.Fatalf("%+v, %v", page, err)
	}
	for _, c := range page.Items {
		if !strings.HasPrefix(c.Path, home) || c.Agent == "hermes" && c.Count != 2 || c.Agent == "codex" && c.Count != 1 {
			t.Fatal(c)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Discover(ctx, in); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	in.Agent = "missing"
	if _, err := Discover(t.Context(), in); err == nil {
		t.Fatal("accepted unknown client")
	}
}

func TestDiscoverAccountHints(t *testing.T) {
	home, root, extra, env := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", env)
	for _, dir := range []string{root, extra, env} {
		writeFixture(t, dir, "projects/client/memory/MEMORY.md", "fixture")
	}
	in := DiscoveryInput{Agent: "claude", Roots: map[string]string{"claude": filepath.Join(root, "projects")}, ExtraRoots: map[string][]string{"claude": {filepath.Join(root, "projects"), filepath.Join(extra, "projects")}}}
	page, err := Discover(t.Context(), in)
	if err != nil || len(page.Items) != 3 {
		t.Fatalf("%+v %v", page, err)
	}
	in.Home = home
	page, err = Discover(t.Context(), in)
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("%+v %v", page, err)
	}
}

func TestDiscoverBlocksLinks(t *testing.T) {
	home := t.TempDir()
	target := writeFixture(t, home, "outside.md", "private")
	dir := filepath.Join(home, ".codex/memories")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(target, filepath.Join(dir, "MEMORY.md")); err != nil {
		t.Skip(err)
	}
	_ = os.Symlink(target, filepath.Join(dir, "raw_memories.md"))
	_ = os.Symlink(target, filepath.Join(home, ".codex/AGENTS.md"))
	page, err := Discover(t.Context(), DiscoveryInput{Home: home, Agent: "codex"})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("%+v %v", page, err)
	}
}

func TestDiscoverSharedProjectInstructionsAndAccountIsolation(t *testing.T) {
	home := t.TempDir()
	path := writeFixture(t, home, "workspace/AGENTS.md", "test")
	in := DiscoveryInput{Home: home, ProjectRoot: filepath.Dir(path)}
	for _, agent := range []string{"", "codex", "grok", "opencode", "pi", "factory", "qoder"} {
		in.Agent = agent
		got, err := Discover(t.Context(), in)
		if err != nil || len(got.Items) != 1 || got.Items[0].Path != path || !got.Items[0].ProjectOnly || agent != "" && got.Items[0].Agent != agent {
			t.Fatalf("agent %s: %+v err %v", agent, got, err)
		}
	}
}

func TestDiscoverKnownDatabasesAreGlobalOnly(t *testing.T) {
	home := t.TempDir()
	for _, p := range []string{".codex/memories_1.sqlite", ".codex/memories_v2_1.sqlite", "AppData/Roaming/Alma/chat_threads.db"} {
		writeFixture(t, home, p, "not a database")
	}
	page, err := Discover(t.Context(), DiscoveryInput{Home: home})
	if err != nil || len(page.Items) != 3 {
		t.Fatalf("%+v err %v", page, err)
	}
	for _, c := range page.Items {
		if !IsGlobalDatabase(c.Agent, c.Path) || c.ProjectOnly || c.Kind != "memory" || c.Count != 1 {
			t.Fatal(c)
		}
		if _, err := Validate(Grant{Agent: c.Agent, ID: "project", ProjectKey: "scope", Path: c.Path}); err == nil {
			t.Fatal("global database granted to project")
		}
		if _, err := Validate(Grant{Agent: c.Agent, ID: "globalDB", Path: c.Path}); err == nil {
			t.Fatal("invalid schema accepted")
		}
	}
}

func TestDiscoverDoesNotProbeUnverifiedContent(t *testing.T) {
	home := t.TempDir()
	for _, rel := range []string{".grok/memory-v2/global/topics/revoked.md", ".grok/memory-v2/global/observations/_inbox/pending.md", ".gemini/antigravity/brain/abc/artifacts/result.md", ".gemini/antigravity/knowledge/abc/metadata.json", ".codex/memories/skills/skill.md", ".codex/memories/extensions/unverified/notes/task.md", ".claude/projects/private/conversation.jsonl", ".omp/agent/agent.db", ".omp/agent/memories/sample/log.md", "unrelated/.memories/note.mdc", "repo/.cursor/rules/fake.md"} {
		writeFixture(t, home, rel, "ignored")
	}
	page, err := Discover(t.Context(), DiscoveryInput{Home: home, ProjectRoot: filepath.Join(home, "repo")})
	if err != nil || len(page.Items) > 0 {
		t.Fatalf("%+v err %v", page, err)
	}
}

func TestDiscoverGeminiCurrentIndexOverridesLegacy(t *testing.T) {
	home := t.TempDir()
	legacy := writeFixture(t, home, ".gemini/tmp/a/memory/GEMINI.md", "legacy")
	writeFixture(t, home, ".gemini/tmp/a/memory/MEMORY.md", "current")
	page, err := Discover(t.Context(), DiscoveryInput{Home: home, Agent: "gemini"})
	if err != nil || len(page.Items) != 1 || page.Items[0].Count != 1 {
		t.Fatalf("%+v, %v", page, err)
	}
	g := Grant{ID: "gemini", Agent: "gemini", ProjectKey: "workspace", Path: page.Items[0].Path}
	if hit := only(t, g, ""); hit.Title != "MEMORY.md" {
		t.Fatal(hit.Title)
	}
	g.Path = legacy
	if hit := only(t, g, ""); hit.Title != "GEMINI.md" {
		t.Fatal(hit.Title)
	}
}

func TestDiscoverCodeBuddyHiddenScope(t *testing.T) {
	home := t.TempDir()
	for _, path := range []string{"unrelated/.memories/test.mdc", "AppData/Local/CodeBuddyExtension/Data/Public/.memories/test.mdc"} {
		file := writeFixture(t, home, path, "fixture")
		for _, agent := range []string{"codebuddy", "workbuddy", "codex"} {
			_, err := Validate(Grant{Agent: agent, ID: "scope", Path: filepath.Dir(file)})
			if (err == nil) != (agent == "codebuddy" && strings.HasPrefix(path, "AppData/")) {
				t.Fatalf("%s: %s %v", agent, path, err)
			}
		}
	}
}

func TestProjectAndHiddenMemoryCannotBeGrantedAsGlobalDocuments(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	for _, tc := range []struct{ agent, path, scope string }{
		{"grok", ".grok/memory/example/MEMORY.md", ""},
		{"kilo", ".grok/memory-v2/global/topics/environment.md", "project"},
		{"claude", ".grok/memory-v2/global/topics/hidden.md", "project"},
		{"grok", ".grok/memory-v2/workspaces/a/MEMORY.md", ""},
		{"grok", ".grok/memory-v2/global/topics/hidden.md", ""},
		{"grok", ".grok/memory-v2/workspaces/a/observations/_inbox/hidden.md", "project"},
		{"claude", "project/.claude/agent-memory/bot/MEMORY.md", ""},
		{"claude", "project/.claude/agent-memory-local/bot/topic.md", ""},
	} {
		path := writeFixture(t, home, tc.path, "not granted")
		for _, p := range []string{path, filepath.Dir(path)} {
			g := Grant{Agent: tc.agent, Path: p, ID: "denied", ProjectKey: tc.scope}
			if _, err := Validate(g); err == nil {
				t.Fatalf("allowed %s", p)
			}
			if _, err := List(t.Context(), g, Query{}); err == nil {
				t.Fatalf("listed %s", p)
			}
		}
	}
}

func TestFinchSpaceRequiresOneFileAndOneProject(t *testing.T) {
	home := t.TempDir()
	path := writeFixture(t, home, "memory/spaces/private.md", "fixture")
	for _, scope := range []string{"", "demo"} {
		g := Grant{Agent: "finch", ID: "fixture", Path: filepath.Dir(path), ProjectKey: scope}
		if _, err := Validate(g); err == nil {
			t.Fatal("granted all spaces")
		}
		g.Path = path
		if _, err := Validate(g); (err == nil) != (scope != "") {
			t.Fatalf("scope %s: %v", scope, err)
		}
		if scope != "" && only(t, g, "").Kind != "memory" {
			t.Fatal("wrong type")
		}
	}
}

func TestAlmaPeopleAreIndividuallySelected(t *testing.T) {
	home := t.TempDir()
	path := writeFixture(t, home, ".config/alma/bots/private/people/user.md", "fixture")
	page, err := Discover(t.Context(), DiscoveryInput{Home: home, Agent: "alma"})
	if err != nil || len(page.Items) != 0 {
		t.Fatal("private contacts discovered")
	}
	g := Grant{ID: "contact", Agent: "alma", Path: filepath.Dir(path)}
	if _, err := Validate(g); err == nil {
		t.Fatal("granted entire contact list")
	}
	g.Path = path
	if hit := only(t, g, ""); hit.Kind != "memory" {
		t.Fatal(hit.Kind)
	}
}

func TestBuddyExtensionDoesNotPromoteInstructions(t *testing.T) {
	home := t.TempDir()
	path := writeFixture(t, home, "AppData/Local/CodeBuddyExtension/Data/Public/.memories/AGENTS.md", "fixture")
	g := Grant{ID: "sample", Agent: "codebuddy", Path: filepath.Dir(path)}
	if hit := only(t, g, ""); hit.Kind != "instruction" {
		t.Fatal(hit.Kind)
	}
}

func TestDiscoverFinchOnlyFromExplicitHomeHints(t *testing.T) {
	home, chosen, second := t.TempDir(), t.TempDir(), t.TempDir()
	writeFixture(t, home, "MEMORY.md", "unrelated")
	writeFixture(t, home, ".finch/MEMORY.md", "unrelated")
	writeFixture(t, home, ".finch/pi/sessions/a.jsonl", "session")
	writeFixture(t, chosen, "MEMORY.md", "personal")
	writeFixture(t, chosen, "memory/spaces/hidden.md", "unauthorized")
	writeFixture(t, second, ".finch/pi/sessions/a.jsonl", "session")
	writeFixture(t, second, "memory/lessons.md", "personal")
	in := DiscoveryInput{Home: home, Agent: "finch", Roots: map[string]string{"finch": filepath.Join(home, ".finch/pi/sessions")}}
	if page, err := Discover(t.Context(), in); err != nil || len(page.Items) != 0 {
		t.Fatalf("guessed Finch home: %+v %v", page, err)
	}
	in.ExtraRoots = map[string][]string{"finch": {chosen, filepath.Join(second, ".finch/pi/sessions")}}
	page, err := Discover(t.Context(), in)
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("%+v %v", page, err)
	}
	for _, c := range page.Items {
		if c.Count != 1 || c.Kind != "memory" {
			t.Fatal(c)
		}
	}
}
