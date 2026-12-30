package hook

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

type hubFixture struct {
	home, hubDir, childDir, radarDir string
	cfg                              config.Config
}

// newHubFixture registers a role=hub root with three same-realm children, one reference repo,
// and one project in another realm, each with its own notes.md.
func newHubFixture(t *testing.T) hubFixture {
	t.Helper()
	home := t.TempDir()
	hubDir := testutil.TempProject(t)
	fx := hubFixture{
		home:     home,
		hubDir:   hubDir,
		childDir: testutil.ProjectDir(t, filepath.Join(hubDir, "aigc-app")),
		radarDir: testutil.ProjectDir(t, filepath.Join(hubDir, "radar-app")),
		cfg:      config.Default(),
	}
	fx.cfg.Injection.TimeoutMS = 1500

	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	if _, err := store.WriteBoundedMarkdown(store.GlobalProfilePath(home), "# Global Profile\n- [preference] user prefers concise replies", 25); err != nil {
		t.Fatalf("write global profile: %v", err)
	}
	recs := []struct {
		rec   store.ProjectRecord
		notes string
	}{
		{store.ProjectRecord{Key: project.Resolve(hubDir).Key, Name: "WorkHub", Root: hubDir, Role: project.RoleHub, Summary: "Company workspace root", Realm: "work"},
			"# Project Notes: WorkHub\n- [decision] hub mixed noise about some unrelated child"},
		{store.ProjectRecord{Key: project.Resolve(fx.childDir).Key, Name: "aigcstudio", Root: fx.childDir, Role: project.RoleProject, Realm: "work"},
			"# Project Notes: aigcstudio\n- [decision] aigcstudio renders previews with WebGPU\n- [pitfall] aigcstudio render queue needs redis 7"},
		{store.ProjectRecord{Key: project.Resolve(fx.radarDir).Key, Name: "festivalradar", Root: fx.radarDir, Role: project.RoleProject, Realm: "work"},
			"# Project Notes: festivalradar\n- [decision] festivalradar polls the calendar every hour"},
		{store.ProjectRecord{Key: "ledger-1", Name: "inkledger", Root: filepath.Join(hubDir, "ledger"), Role: project.RoleProject, Realm: "work"},
			"# Project Notes: inkledger\n- [decision] inkledger stores invoices in sqlite"},
		{store.ProjectRecord{Key: "ref-1", Name: "refdocsrepo", Root: filepath.Join(hubDir, "refdocs"), Role: project.RoleReference, Realm: "work"},
			"# Project Notes: refdocsrepo\n- [fact] refdocsrepo mirrors vendor docs"},
		{store.ProjectRecord{Key: "priv-1", Name: "privatenotes", Root: filepath.Join(t.TempDir(), "priv"), Role: project.RoleProject, Realm: "home"},
			"# Project Notes: privatenotes\n- [decision] privatenotes keeps diary entries"},
	}
	for _, r := range recs {
		rec, err := st.UpsertProjectRecord(r.rec)
		if err != nil {
			t.Fatalf("upsert %s: %v", r.rec.Name, err)
		}
		if _, _, err := st.WriteProjectNotesWithBytes(rec.Identity(), r.notes, 40, 4096); err != nil {
			t.Fatalf("write notes %s: %v", r.rec.Name, err)
		}
	}
	return fx
}

func (fx hubFixture) prompt(t *testing.T, cfg config.Config, cwd, session, text string) string {
	t.Helper()
	in := `{"session_id":` + mustJSON(session) + `,"cwd":` + mustJSON(cwd) + `,"prompt":` + mustJSON(text) + `}`
	out, err := Execute(fx.home, cfg, HostClaude, EventPrompt, cwd, strings.NewReader(in))
	if err != nil {
		t.Fatalf("prompt %q: %v", text, err)
	}
	return string(out)
}

func TestHubLightSessionStartHeaderAndFallback(t *testing.T) {
	fx := newHubFixture(t)
	hubProj := project.Resolve(fx.hubDir)

	light := buildSessionStartContext(fx.home, fx.cfg, hubProj)
	for _, want := range []string{"[Global Profile]", "[Workspace Hub: WorkHub]", "Company workspace root", "mounted on demand", "DO NOT manually re-read", "AGENTS.md/CLAUDE.md/GEMINI.md/.agents/rules", "[pro-memory sync digest: sha256="} {
		if !strings.Contains(light, want) {
			t.Fatalf("hub light header missing %q:\n%s", want, light)
		}
	}
	for _, banned := range []string{"hub mixed noise", "[Project Notes:", "[Hub Subprojects", "[More Project Facts"} {
		if strings.Contains(light, banned) {
			t.Fatalf("hub light header must not contain %q:\n%s", banned, light)
		}
	}
	if again := buildSessionStartContext(fx.home, fx.cfg, hubProj); again != light {
		t.Fatalf("hub light header must be byte-identical across sessions")
	}

	off := fx.cfg
	off.Injection.HubLightHeader = false
	legacy := buildSessionStartContext(fx.home, off, hubProj)
	if !strings.Contains(legacy, "[Project Notes: "+hubProj.Name+"]") || !strings.Contains(legacy, "hub mixed noise") || strings.Contains(legacy, "[Workspace Hub:") {
		t.Fatalf("hub_light_header=false must restore the legacy hub header:\n%s", legacy)
	}

	childProj := project.Resolve(fx.childDir)
	if a, b := buildSessionStartContext(fx.home, fx.cfg, childProj), buildSessionStartContext(fx.home, off, childProj); a != b || !strings.Contains(a, "renders previews with WebGPU") {
		t.Fatalf("role=project header must not depend on hub_light_header:\non:\n%s\noff:\n%s", a, b)
	}
}

func TestHubPromptMountsTargetOncePerSessionWithCap(t *testing.T) {
	fx := newHubFixture(t)

	first := fx.prompt(t, fx.cfg, fx.hubDir, "hub-s1", "How should aigcstudio render previews?")
	for _, want := range []string{"[Mounted Project Context: aigcstudio | path=", "renders previews with WebGPU", "redis 7", "do NOT re-read its notes.md"} {
		if !strings.Contains(first, want) {
			t.Fatalf("first hub turn must mount aigcstudio notes (missing %q): %s", want, first)
		}
	}
	if strings.Contains(first, "hub mixed noise") || strings.Contains(first, "ref-project:aigcstudio") {
		t.Fatalf("mount must not carry hub notes or a redundant ref-project hint: %s", first)
	}

	second := fx.prompt(t, fx.cfg, fx.hubDir, "hub-s1", "Any other aigcstudio rendering caveats?")
	if strings.Contains(second, "[Mounted Project Context: aigcstudio") {
		t.Fatalf("same session must not mount aigcstudio twice: %s", second)
	}

	radar := fx.prompt(t, fx.cfg, fx.hubDir, "hub-s1", "What does festivalradar poll?")
	if !strings.Contains(radar, "[Mounted Project Context: festivalradar") {
		t.Fatalf("a second distinct sub-project may still be mounted: %s", radar)
	}
	ledger := fx.prompt(t, fx.cfg, fx.hubDir, "hub-s1", "Where does inkledger keep invoices?")
	if strings.Contains(ledger, "[Mounted Project Context:") {
		t.Fatalf("session mount cap (%d) must block a third mount: %s", hubMountMaxPerSession, ledger)
	}

	fresh := fx.prompt(t, fx.cfg, fx.hubDir, "hub-s2", "How should aigcstudio render previews?")
	if !strings.Contains(fresh, "[Mounted Project Context: aigcstudio") {
		t.Fatalf("a new session mounts again: %s", fresh)
	}
}

func TestHubPromptMountBoundaries(t *testing.T) {
	fx := newHubFixture(t)

	if out := fx.prompt(t, fx.cfg, fx.hubDir, "b-ref", "Check refdocsrepo vendor docs"); strings.Contains(out, "[Mounted Project Context:") {
		t.Fatalf("reference repos must never be mounted: %s", out)
	}
	// Even with recall.enforce_realm off, hub mounts keep the realm hard boundary.
	loose := fx.cfg
	loose.Recall.EnforceRealm = false
	if out := fx.prompt(t, loose, fx.hubDir, "b-realm", "What is in privatenotes diary?"); strings.Contains(out, "[Mounted Project Context:") {
		t.Fatalf("cross-realm projects must never be mounted: %s", out)
	}
	off := fx.cfg
	off.Injection.HubLightHeader = false
	if out := fx.prompt(t, off, fx.hubDir, "b-off", "How should aigcstudio render previews?"); strings.Contains(out, "[Mounted Project Context:") {
		t.Fatalf("hub_light_header=false must disable mounting: %s", out)
	}
	if out := fx.prompt(t, fx.cfg, fx.childDir, "b-child", "What does festivalradar poll?"); strings.Contains(out, "[Mounted Project Context:") {
		t.Fatalf("role=project sessions must never mount other projects: %s", out)
	}
}

func TestHubMountSkipsLinesAlreadyRecalledAsCards(t *testing.T) {
	fx := newHubFixture(t)
	st, err := store.Open(fx.home, config.StateDBPath(fx.home))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if _, err := st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: project.Resolve(fx.childDir).Key, Category: "decision", Content: "aigcstudio renders previews with WebGPU", Tags: "render,webgpu"}); err != nil {
		t.Fatalf("add fact: %v", err)
	}
	_ = st.Close()

	out := fx.prompt(t, fx.cfg, fx.hubDir, "dup-s1", "Does aigcstudio render previews with WebGPU?")
	if !strings.Contains(out, "(ref:aigcstudio/decision) aigcstudio renders previews with WebGPU") || !strings.Contains(out, "[Mounted Project Context: aigcstudio") {
		t.Fatalf("expected both the recalled card and the mount block: %s", out)
	}
	if n := strings.Count(out, "renders previews with WebGPU"); n != 1 {
		t.Fatalf("mount must skip notes lines already recalled as cards (got %d copies): %s", n, out)
	}
}

func TestRepeatsRecalledCardMatchesTruncatedNotesBullets(t *testing.T) {
	cards := []store.Fact{{Content: "aigcstudio defaults to model V9 since 530c97d and migrates old browser preferences once"}}
	if !repeatsRecalledCard("- [decision] aigcstudio defaults to model V9 since 530c97d and migr…", cards) {
		t.Fatalf("a truncated notes bullet of a recalled card must count as a repeat")
	}
	if repeatsRecalledCard("- [pitfall] aigcstudio render queue needs redis 7", cards) {
		t.Fatalf("unrelated bullets must not count as repeats")
	}
	if repeatsRecalledCard("- [x] V9", cards) {
		t.Fatalf("very short cores must not match by containment")
	}
}

func TestHubMountCursorDeferredDelivery(t *testing.T) {
	fx := newHubFixture(t)
	roots := `["` + filepath.ToSlash(fx.hubDir) + `"]`
	promptIn := `{"conversation_id":"cur-hub","generation_id":"gen-1","workspace_roots":` + roots + `,"prompt":"How should aigcstudio render previews?"}`
	out, err := Execute(fx.home, fx.cfg, HostCursor, EventPrompt, fx.hubDir, strings.NewReader(promptIn))
	if err != nil || strings.TrimSpace(string(out)) != `{"continue":true}` {
		t.Fatalf("cursor prompt must never block submission: %s (%v)", out, err)
	}
	toolIn := `{"conversation_id":"cur-hub","generation_id":"gen-1","workspace_roots":` + roots + `,"tool_name":"Shell"}`
	delivered, err := Execute(fx.home, fx.cfg, HostCursor, EventToolResult, fx.hubDir, strings.NewReader(toolIn))
	if err != nil {
		t.Fatalf("cursor tool result: %v", err)
	}
	if got := string(delivered); !strings.Contains(got, "[Workspace Hub: WorkHub]") || !strings.Contains(got, "[Mounted Project Context: aigcstudio") {
		t.Fatalf("first eligible tool must deliver the hub light header and staged mount: %s", got)
	}

	promptIn2 := `{"conversation_id":"cur-hub","generation_id":"gen-2","workspace_roots":` + roots + `,"prompt":"Any other aigcstudio rendering caveats?"}`
	_, _ = Execute(fx.home, fx.cfg, HostCursor, EventPrompt, fx.hubDir, strings.NewReader(promptIn2))
	toolIn2 := `{"conversation_id":"cur-hub","generation_id":"gen-2","workspace_roots":` + roots + `,"tool_name":"Shell"}`
	again, _ := Execute(fx.home, fx.cfg, HostCursor, EventToolResult, fx.hubDir, strings.NewReader(toolIn2))
	if strings.Contains(string(again), "[Mounted Project Context: aigcstudio") {
		t.Fatalf("claimed cursor mount must count toward session dedup: %s", again)
	}
}
