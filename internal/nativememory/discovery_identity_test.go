package nativememory

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"github.com/zeebo/blake3"
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoverAutoOnlyScopes(t *testing.T) {
	home := t.TempDir()
	workspace := filepath.Join(home, "work", "same")
	other := filepath.Join(home, "other", "same")
	personal := filepath.Dir(writeFixture(t, home, ".codex/memories/MEMORY.md", "global"))
	globalDB := writeFixture(t, home, ".codex/memories_v2_1.sqlite", "metadata")
	local := writeFixture(t, workspace, "CLAUDE.local.md", "local")
	project := filepath.Dir(writeFixture(t, home, ".gemini/tmp/main/memory/MEMORY.md", "local"))
	writeFixture(t, home, ".gemini/tmp/main/.project_root", workspace+"\n")
	writeFixture(t, home, ".gemini/tmp/else/.project_root", other)
	writeFixture(t, home, ".gemini/tmp/else/memory/MEMORY.md", "unrelated")
	writeFixture(t, home, ".claude/projects/same/memory/MEMORY.md", "ambiguous")
	writeFixture(t, home, ".local/share/opencode/files/memory/projects/same/topics.md", "ambiguous")
	writeFixture(t, home, ".grok/memory-v2/workspaces/same-00000000/MEMORY.md", "unrelated")
	writeFixture(t, home, ".local/share/kilo/memory/same-000000000000/project.md", "unrelated")
	writeFixture(t, home, ".omp/agent/memories/same/learned.md", "ambiguous")
	hash := sha1.Sum([]byte(workspace))
	kilo := writeFixture(t, home, ".local/share/kilo/memory/same-"+hex.EncodeToString(hash[:6])+"/project.md", "kilo")
	grokHash := blake3.Sum256([]byte(workspace))
	grok := writeFixture(t, home, ".grok/memory-v2/workspaces/same-"+hex.EncodeToString(grokHash[:4])+"/MEMORY.md", "index")
	current := map[string]bool{local: true, project: true, kilo: true, grok: true}
	global := map[string]bool{personal: true, globalDB: true}
	for _, tc := range []struct{ auto, project bool }{{false, false}, {true, false}, {true, true}} {
		in := DiscoveryInput{Home: home, ProjectRoot: workspace, AutoOnly: tc.auto, ProjectOnly: tc.project}
		page, err := Discover(t.Context(), in)
		if err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{}
		for _, c := range page.Items {
			seen[c.Path] = true
			wantManual := !current[c.Path] && !global[c.Path]
			if c.ManualOnly != wantManual || tc.auto && c.ManualOnly || tc.project && !c.ProjectOnly {
				t.Fatalf("%+v: %+v", tc, c)
			}
		}
		for path := range current {
			if !seen[path] {
				t.Fatalf("missing %s", path)
			}
		}
		for path := range global {
			if seen[path] == tc.project {
				t.Fatalf("wrong global scope %s", path)
			}
		}
		if !tc.auto && len(seen) != 12 {
			t.Fatalf("manual selection lost sources %+v", page)
		}
	}
}

func TestDiscoverGeminiRegistryRequiresConsistentIdentity(t *testing.T) {
	home := t.TempDir()
	project, elsewhere := t.TempDir(), t.TempDir()
	writeFixture(t, home, ".gemini/tmp/same/memory/choice.md", "private")
	in := DiscoveryInput{Home: home, ProjectRoot: project, Agent: "gemini", AutoOnly: true}
	for _, tc := range []struct {
		name    string
		mapping map[string]string
		marker  string
		visible bool
	}{
		{"registry", map[string]string{project: "same"}, "", true},
		{"ambiguous", map[string]string{project: "same", elsewhere: "same"}, "", false},
		{"traversal", map[string]string{project: "../tmp/same"}, "", false},
		{"marker conflict", map[string]string{project: "same"}, elsewhere, false},
		{"both", map[string]string{project: "same"}, project, true},
		{"reassigned", map[string]string{elsewhere: "same"}, project, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, err := json.Marshal(map[string]any{"projects": tc.mapping})
			if err != nil {
				t.Fatal(err)
			}
			writeFixture(t, home, ".gemini/projects.json", string(b))
			if tc.marker != "" {
				writeFixture(t, home, ".gemini/tmp/same/.project_root", tc.marker)
			}
			page, err := Discover(t.Context(), in)
			if err != nil || (len(page.Items) == 1) != tc.visible {
				t.Fatalf("%+v %v", page, err)
			}
		})
	}
}

func TestDiscoverRejectsLinkedProjectMarker(t *testing.T) {
	home := t.TempDir()
	project := t.TempDir()
	writeFixture(t, home, ".gemini/tmp/main/memory/choice.md", "private")
	source := writeFixture(t, home, "owner.txt", project)
	if err := os.Link(source, filepath.Join(home, ".gemini/tmp/main/.project_root")); err != nil {
		t.Skip(err)
	}
	page, err := Discover(t.Context(), DiscoveryInput{Home: home, Agent: "gemini", ProjectRoot: project, AutoOnly: true})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("%+v %v", page, err)
	}
}

func TestDiscoveryClaudeAutoRequiresIndexedAccountAndUnambiguousSlug(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "a-b")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	slug := claudeProjectSlug(root)
	other := filepath.Join(home, "a.b")
	if claudeProjectSlug(other) != slug {
		t.Fatal("fixture should have a slug collision")
	}
	base := filepath.Join(home, ".claude", "projects", slug)
	alt := filepath.Join(home, "account", "projects", slug)
	wrong := filepath.Join(home, ".claude", "projects", "arbitrary")
	for _, dir := range []string{base, alt, wrong} {
		writeFixture(t, dir, "memory/topic.md", "fixture")
	}
	in := DiscoveryInput{Home: home, Agent: "claude", ProjectRoot: root, ProjectOnly: true, Roots: map[string]string{"claude": filepath.Dir(alt)}}
	for _, tc := range []struct {
		bindings map[string]string
		want     string
	}{
		{nil, ""},
		{map[string]string{base: other}, ""},
		{map[string]string{wrong: root}, ""},
		{map[string]string{base: root}, base},
		{map[string]string{alt: root}, alt},
	} {
		in.ProjectBindings = tc.bindings
		page, err := Discover(t.Context(), in)
		if err != nil || tc.want == "" && len(page.Items) != 0 || tc.want != "" && (len(page.Items) != 1 || page.Items[0].Path != filepath.Join(tc.want, "memory") || page.Items[0].ManualOnly) {
			t.Fatalf("%+v err=%v", page, err)
		}
	}
}

func TestAutoDiscoveryRetainsCursorAliases(t *testing.T) {
	home := t.TempDir()
	workspace := filepath.Join(home, "work")
	writeFixture(t, workspace, ".cursor/rules/style.mdc", "fixture")
	writeFixture(t, workspace, "AGENTS.md", "fixture")
	in := DiscoveryInput{Home: home, ProjectRoot: workspace, AutoOnly: true}
	page, err := Discover(t.Context(), in)
	if err != nil || len(page.Items) != 3 {
		t.Fatalf("%+v %v", page, err)
	}
	var key string
	for _, agent := range []string{"cursor", "cursor_ide"} {
		in.Agent = agent
		one, err := Discover(t.Context(), in)
		if err != nil || len(one.Items) != 1 || one.Items[0].Agent != agent {
			t.Fatalf("%+v %v", one, err)
		}
		hit := only(t, Grant{ID: "fixture", Path: one.Items[0].Path, ProjectKey: "mine", Agent: agent}, "")
		if key != "" && key != hit.DedupeKey() {
			t.Fatal("duplicate physical file")
		}
		key = hit.DedupeKey()
	}
}

func TestCanWriteSourceByFormat(t *testing.T) {
	home := t.TempDir()
	for _, tc := range []struct {
		agent, rel, key string
		want            bool
	}{
		{"codex", ".codex/memories", "", false},
		{"codex", ".codex/memories_1.sqlite", "", false},
		{"codex", ".codex/memories/extensions/ad_hoc/notes", "", true},
		{"claude", ".claude/projects/project/memory", "mine", true},
		{"claude", ".claude/projects/project/memory", "", false},
		{"claude", ".claude/CLAUDE.md", "", false},
		{"hermes", ".hermes/memories", "", true},
		{"grok", ".grok/memory/MEMORY.md", "", true},
		{"grok", ".grok/memory-v2/global/MEMORY.md", "", false},
		{"gemini", ".gemini/tmp/name/memory", "mine", true},
		{"gemini", ".gemini/tmp/name/memory/GEMINI.md", "mine", false},
		{"cursor", ".cursor/rules", "mine", false},
		{"alma", ".config/alma/MEMORY.md", "", true},
		{"alma", ".config/alma/USER.md", "", false},
	} {
		g := Grant{Agent: tc.agent, Path: filepath.Join(home, tc.rel), ProjectKey: tc.key}
		if CanWriteSource(g) != tc.want {
			t.Errorf("unexpected capability %s %s", tc.agent, tc.rel)
		}
	}
}

func TestDiscoverySingleClaudeBucketIsNotAccountRoot(t *testing.T) {
	home, project, account := t.TempDir(), t.TempDir(), t.TempDir()
	slug := claudeProjectSlug(project)
	bucket := filepath.Join(account, "projects", slug)
	writeFixture(t, bucket, "memory/topic.md", "allowed")
	writeFixture(t, bucket, "CLAUDE.md", "not a personal instruction")
	writeFixture(t, account, "CLAUDE.md", "unrelated")
	writeFixture(t, account, "projects/other/memory/topic.md", "unrelated")
	in := DiscoveryInput{Agent: "claude", Home: home, ProjectRoot: project, Roots: map[string]string{"claude": bucket}, ProjectBindings: map[string]string{bucket: project}}
	for _, auto := range []bool{false, true} {
		in.AutoOnly = auto
		page, err := Discover(t.Context(), in)
		if err != nil || len(page.Items) != 1 || page.Items[0].Path != filepath.Join(bucket, "memory") || page.Items[0].ManualOnly {
			t.Fatalf("%+v %v", page, err)
		}
	}
}
