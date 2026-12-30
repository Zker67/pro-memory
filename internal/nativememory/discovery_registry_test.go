package nativememory

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zeebo/blake3"
)

func TestClaudeOwnershipLookupIsLazyAndFailClosed(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	bucket := filepath.Join(home, ".claude", "projects", claudeProjectSlug(project))
	registryFixture(t, home, map[string]bool{project: true})
	calls := 0
	failed := errors.New("binding index unavailable")
	in := DiscoveryInput{Home: home, Agent: "claude", ProjectRoot: project, AutoOnly: true}
	in.LoadProjectBindings = func() (map[string]string, error) {
		calls++
		return nil, failed
	}
	assertProjectPaths(t, in)
	if calls != 0 {
		t.Fatal("opened history without any Claude memory candidate")
	}
	memory := filepath.Dir(writeFixture(t, bucket, "memory/topic.md", "sample"))
	if page, err := Discover(t.Context(), in); !errors.Is(err, failed) || len(page.Items) != 0 || calls != 1 {
		t.Fatalf("registry cannot bypass a failed ownership check: %v, %v, calls=%d", page, err, calls)
	}
	in.LoadProjectBindings = func() (map[string]string, error) {
		return map[string]string{bucket: ""}, nil
	}
	assertProjectPaths(t, in)
	in.LoadProjectBindings = func() (map[string]string, error) {
		return map[string]string{bucket: project}, nil
	}
	assertProjectPaths(t, in, memory)
}

func registryFixture(t *testing.T, home string, projects map[string]bool) string {
	t.Helper()
	keys := map[string]any{}
	for path, ok := range projects {
		keys[path] = map[string]any{"hasTrustDialogAccepted": ok, "mcpServers": map[string]any{"private": map[string]string{"env": "secret-not-a-path"}}}
	}
	b, err := json.Marshal(map[string]any{"projects": keys, "oauthAccount": map[string]string{"emailAddress": "secret-not-a-path"}})
	if err != nil {
		t.Fatal(err)
	}
	return writeFixture(t, home, ".claude.json", string(b))
}

func assertProjectPaths(t *testing.T, in DiscoveryInput, want ...string) {
	t.Helper()
	in.AutoOnly = true
	in.ProjectOnly = true
	got, err := Discover(t.Context(), in)
	if err != nil || len(got.Items) != len(want) {
		t.Fatalf("auto project items %d, want %d, err %v", len(got.Items), len(want), err)
	}
	seen := map[string]bool{}
	for _, item := range got.Items {
		if item.ManualOnly || !item.ProjectOnly || seen[item.Path] {
			t.Fatal("scope or duplicate")
		}
		seen[item.Path] = true
	}
	for _, path := range want {
		if !seen[path] {
			t.Fatal("mismatched project source")
		}
	}
	wire, err := json.Marshal(got)
	if err != nil || strings.Contains(string(wire), "secret-not-a-path") {
		t.Fatal("private registry value disclosed")
	}
}

func TestClaudeRegistryIndependentOfHistory(t *testing.T) {
	home := t.TempDir()
	project := filepath.Join(home, "work", "my-project")
	colliding := filepath.Join(home, "work", "my.project")
	if err := os.MkdirAll(project, 0700); err != nil {
		t.Fatal(err)
	}
	slug := claudeProjectSlug(project)
	if slug != claudeProjectSlug(colliding) {
		t.Fatal("expected ambiguous slug")
	}
	bucket := filepath.Join(home, ".claude", "projects", slug)
	memory := filepath.Dir(writeFixture(t, bucket, "memory/topic.md", "private"))
	in := DiscoveryInput{Home: home, Agent: "claude", ProjectRoot: project}
	assertProjectPaths(t, in)
	registryFixture(t, home, map[string]bool{project: true})
	assertProjectPaths(t, in, memory)
	in.ProjectBindings = map[string]string{bucket: ""}
	assertProjectPaths(t, in)
	in.ProjectBindings = map[string]string{bucket: colliding}
	assertProjectPaths(t, in)
	in.ProjectBindings = map[string]string{bucket: project}
	registryFixture(t, home, map[string]bool{project: true, colliding: true})
	assertProjectPaths(t, in)
	registryFixture(t, home, map[string]bool{project: false})
	assertProjectPaths(t, in)
	registryFixture(t, home, map[string]bool{colliding: true})
	assertProjectPaths(t, in)
	in.ProjectBindings = nil
	writeFixture(t, home, ".claude.json", "{")
	assertProjectPaths(t, in)
	writeFixture(t, home, ".claude.json", strings.Repeat("x", 2<<20+1))
	assertProjectPaths(t, in)
}

func TestClaudeRegistryProfileIsolation(t *testing.T) {
	home, other, project := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", other)
	bucket := filepath.Join(other, "projects", claudeProjectSlug(project))
	target := filepath.Dir(writeFixture(t, bucket, "memory/topic.md", "private"))
	registryFixture(t, home, map[string]bool{project: true})
	in := DiscoveryInput{Agent: "claude", ProjectRoot: project}
	assertProjectPaths(t, in)
	registryFixture(t, other, map[string]bool{project: true})
	assertProjectPaths(t, in, target)
	in.Home = home
	in.ExtraRoots = map[string][]string{"claude": {filepath.Join(other, "projects")}}
	assertProjectPaths(t, in)
	in.ProjectBindings = map[string]string{bucket: project}
	assertProjectPaths(t, in, target)
}

func TestClaudeRegistryRejectsLinkedState(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	writeFixture(t, home, filepath.Join(".claude", "projects", claudeProjectSlug(project), "memory/topic.md"), "private")
	path := registryFixture(t, t.TempDir(), map[string]bool{project: true})
	if err := os.Link(path, filepath.Join(home, ".claude.json")); err != nil {
		t.Skip(err)
	}
	assertProjectPaths(t, DiscoveryInput{Home: home, Agent: "claude", ProjectRoot: project})
}

func TestGrokRepositoryIdentity(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	in := DiscoveryInput{Home: home, Agent: "grok", ProjectRoot: project}
	hash := blake3.Sum256([]byte("Example/Some.Repo"))
	bucket := "some-repo-" + hex.EncodeToString(hash[:4])
	old := writeFixture(t, home, filepath.Join(".grok", "memory", bucket, "MEMORY.md"), "private")
	index := writeFixture(t, home, filepath.Join(".grok", "memory-v2/workspaces", bucket, "MEMORY.md"), "private")
	byPath := writeFixture(t, home, filepath.Join(".grok", "memory", grokBucket(project), "MEMORY.md"), "prior")
	assertProjectPaths(t, in, byPath)
	writeFixture(t, project, ".git/config", "unknown remote metadata")
	assertProjectPaths(t, in)
	writeFixture(t, project, ".git/config", "[core]\n bare = false\n")
	assertProjectPaths(t, in, byPath)
	prefix := "[remote \"origin\"]\n url = "
	for _, url := range []string{"https://github.com/Example/Some.Repo.git", "git@github.com:Example/Some.Repo.git", "ssh://git@github.com/Example/Some.Repo"} {
		writeFixture(t, project, ".git/config", prefix+url+"\n fetch = +refs/heads/*:refs/remotes/origin/*\n")
		assertProjectPaths(t, in, old, index)
	}
	for _, bad := range []string{
		"https://other.example/Example/Some.Repo.git", "https://secret-not-a-path@github.com/Example/Some.Repo.git",
		"https://github.com/Example/Some.Repo.git?token=secret-not-a-path", "https://github.com/Example/Some.Repo.git\nurl = ssh://git@github.com/Example/Some.Repo",
		"https://github.com/Example/Some.Repo.git\n[include]\npath = .other",
		"https://github.com/Example/Some.Repo.git\n[url \"git://other.example/\"]\ninsteadOf = https://github.com/",
		"https://github.com/Other/Some.Repo.git", "https://github.com/Example/Some.Repo.git\n[remote \"origin\"]\nurl = github.com",
	} {
		writeFixture(t, project, ".git/config", prefix+bad)
		assertProjectPaths(t, in)
	}
}

func TestGrokRepositoryDoesNotFollowPointerOrLinkedConfig(t *testing.T) {
	home, other, project := t.TempDir(), t.TempDir(), t.TempDir()
	in := DiscoveryInput{Home: home, Agent: "grok", ProjectRoot: project}
	writeFixture(t, home, filepath.Join(".grok", "memory", grokBucket(project), "MEMORY.md"), "private")
	writeFixture(t, home, filepath.Join(".grok", "memory", grokBucket("Example/Repo"), "MEMORY.md"), "private")
	target := writeFixture(t, other, "config", "[remote \"origin\"]\nurl = https://github.com/Example/Repo.git")
	writeFixture(t, project, ".git", "gitdir: "+other)
	assertProjectPaths(t, in)
	project = t.TempDir()
	in.ProjectRoot = project
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(target, filepath.Join(project, ".git", "config")); err != nil {
		t.Skip(err)
	}
	assertProjectPaths(t, in)
}

func TestGrokPlaceholderRequiresExactAccountCWD(t *testing.T) {
	home, project := t.TempDir(), filepath.Join(t.TempDir(), "one project")
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	in := DiscoveryInput{Home: home, ProjectRoot: project, Agent: "grok"}
	memory := writeFixture(t, home, filepath.Join(".grok", "memory-v2/workspaces", grokBucket(project), "MEMORY.md"), "fixture")
	assertProjectPaths(t, in)
	encoded := strings.NewReplacer("%", "%25", "/", "%2F", "\\", "%5C", ":", "%3A", " ", "%20").Replace(project)
	other := t.TempDir()
	for _, p := range []string{filepath.Join(other, "sessions", encoded), filepath.Join(home, ".grok", "sessions", encoded+"-old")} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	in.ExtraRoots = map[string][]string{"grok": {other}}
	assertProjectPaths(t, in)
	folder := filepath.Join(home, ".grok", "sessions", encoded)
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	assertProjectPaths(t, in, memory)
	writeFixture(t, folder, ".cwd", other)
	assertProjectPaths(t, in)
	writeFixture(t, folder, ".cwd", project+"\n")
	assertProjectPaths(t, in, memory)
	writeFixture(t, project, ".git/HEAD", "ref: refs/heads/main\n")
	assertProjectPaths(t, in)
	writeFixture(t, project, ".git/config", "[remote \"origin\"]\nurl = https://unknown.invalid/Org/Repo.git")
	assertProjectPaths(t, in)
	writeFixture(t, project, ".git/config", "[remote \"origin\"]\nurl = https://github.com/Org/Repo.git")
	assertProjectPaths(t, in)
}

func TestGrokPlaceholderRejectsLinkedSessionDirectory(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	in := DiscoveryInput{Home: home, ProjectRoot: project, Agent: "grok"}
	writeFixture(t, home, filepath.Join(".grok", "memory", grokBucket(project), "MEMORY.md"), "fixture")
	encoded := strings.NewReplacer("%", "%25", "/", "%2F", "\\", "%5C", ":", "%3A", " ", "%20").Replace(project)
	target := t.TempDir()
	if err := os.MkdirAll(filepath.Join(target, encoded), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(home, ".grok", "sessions")); err != nil {
		t.Skip(err)
	}
	assertProjectPaths(t, in)
}
