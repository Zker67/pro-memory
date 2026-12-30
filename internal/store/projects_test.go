package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/testutil"
)

func TestMigrateV2ToV3AndProjectRegistry(t *testing.T) {
	home := t.TempDir()
	dbPath := filepath.Join(home, "state.db")

	// Seed a legacy v2 database first.
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	_, err = rawDB.Exec(`
		CREATE TABLE projects (
			project_key TEXT PRIMARY KEY,
			name        TEXT NOT NULL,
			root        TEXT NOT NULL,
			updated_at  INTEGER NOT NULL
		);
		INSERT INTO projects(project_key, name, root, updated_at) VALUES ('legacy-11111111', 'legacy', '/tmp/legacy', 100);
		PRAGMA user_version = 2;
	`)
	if err != nil {
		t.Fatalf("seed v2 schema: %v", err)
	}
	_ = rawDB.Close()

	st, err := Open(home, dbPath)
	if err != nil {
		t.Fatalf("Open migrated store: %v", err)
	}
	defer st.Close()

	rec, err := st.GetProjectByKey("legacy-11111111")
	if err != nil {
		t.Fatalf("GetProjectByKey legacy: %v", err)
	}
	if rec.Role != project.RoleProject || rec.Status != project.StatusActive {
		t.Fatalf("unexpected migrated defaults: %+v", rec)
	}
}

func TestUpsertProjectColdStartAndHubChildren(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	ws := testutil.TempProject(t)
	hubID := project.Resolve(ws)
	if _, err := st.UpsertProjectRecord(ProjectRecord{
		Key:     hubID.Key,
		Name:    hubID.Name,
		Root:    hubID.Root,
		Role:    project.RoleHub,
		Summary: "Multi-repo workspace hub",
	}); err != nil {
		t.Fatalf("register hub: %v", err)
	}

	appDir := filepath.Join(ws, "alpha-app")
	_ = os.MkdirAll(filepath.Join(appDir, ".git"), 0o755)
	_ = os.WriteFile(filepath.Join(appDir, "README.md"), []byte("# AlphaApp\n\nDesktop launcher for indie games.\n"), 0o644)
	appID := project.Resolve(appDir)
	if err := st.UpsertProject(appID); err != nil {
		t.Fatalf("UpsertProject alpha: %v", err)
	}

	got, err := st.GetProjectByKey(appID.Key)
	if err != nil {
		t.Fatalf("GetProjectByKey alpha: %v", err)
	}
	if got.ParentKey != hubID.Key {
		t.Fatalf("expected auto parent_key=%s, got %s", hubID.Key, got.ParentKey)
	}
	if !strings.Contains(got.Summary, "Desktop launcher") {
		t.Fatalf("expected cold-start summary from README, got %q", got.Summary)
	}

	// Register a read-only reference repo under the same hub.
	refDir := filepath.Join(ws, "upstream-ref")
	_ = os.MkdirAll(filepath.Join(refDir, ".git"), 0o755)
	refID := project.Resolve(refDir)
	if _, err := st.UpsertProjectRecord(ProjectRecord{
		Key:       refID.Key,
		Name:      refID.Name,
		Root:      refID.Root,
		Role:      project.RoleReference,
		ParentKey: hubID.Key,
		Summary:   "Third-party reference repo",
	}); err != nil {
		t.Fatalf("register ref: %v", err)
	}

	writable, err := st.ListChildProjects(hubID.Key, true)
	if err != nil {
		t.Fatalf("ListChildProjects writable: %v", err)
	}
	if len(writable) != 1 || writable[0].Key != appID.Key {
		t.Fatalf("expected only writable project alpha-app, got %+v", writable)
	}

	allChildren, err := st.ListChildProjects(hubID.Key, false)
	if err != nil {
		t.Fatalf("ListChildProjects all: %v", err)
	}
	if len(allChildren) != 2 {
		t.Fatalf("expected 2 total children (project + reference), got %d", len(allChildren))
	}
}

func TestMatchProjectsInTextAndSearchMultiProject(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	_, _ = st.UpsertProjectRecord(ProjectRecord{
		Key: "proj-a-11111111", Name: "alpha", Root: "/tmp/alpha", Role: project.RoleProject,
		Aliases: "主站", Summary: "Main website", Status: project.StatusActive,
	})
	_, _ = st.UpsertProjectRecord(ProjectRecord{
		Key: "proj-b-22222222", Name: "cuepad", Root: "/tmp/cuepad", Role: project.RoleProject,
		Aliases: "快捷面板,软件工作台", Summary: "Desktop app launcher", Status: project.StatusActive,
	})
	_, _ = st.UpsertProjectRecord(ProjectRecord{
		Key: "proj-arch-33333333", Name: "archived-tool", Root: "/tmp/old", Role: project.RoleProject,
		Aliases: "旧工具", Summary: "Retired", Status: project.StatusArchived,
	})

	// Match by Chinese alias from project A.
	matched, err := st.MatchProjectsInText("参考一下快捷面板里的托盘实现", "proj-a-11111111", 2)
	if err != nil {
		t.Fatalf("MatchProjectsInText: %v", err)
	}
	if len(matched) != 1 || matched[0].Key != "proj-b-22222222" {
		t.Fatalf("expected proj-b match, got %+v", matched)
	}

	// Archived project must not match.
	archivedMatch, _ := st.MatchProjectsInText("看看旧工具怎么做的", "proj-a-11111111", 2)
	if len(archivedMatch) != 0 {
		t.Fatalf("archived project should not match, got %+v", archivedMatch)
	}

	// Multi-project search fetches target project B's fact alongside A.
	_, _ = st.AddFact(Fact{Scope: ScopeProject, ProjectKey: "proj-b-22222222", Category: "decision", Content: "CuePad tray icon uses MyGo native bridge on Windows", Tags: "tray,mygo"})
	hits, err := st.SearchMultiProject(context.Background(), "proj-a-11111111", []string{"proj-b-22222222"}, true, "tray icon MyGo", 3)
	if err != nil {
		t.Fatalf("SearchMultiProject: %v", err)
	}
	if len(hits) == 0 || hits[0].ProjectKey != "proj-b-22222222" {
		t.Fatalf("expected hit from proj-b, got %+v", hits)
	}
}

func TestMatchProjectsInTextScoredNumericAndShortAliases(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	_, _ = st.UpsertProjectRecord(ProjectRecord{
		Key: "20045-dash-11111111", Name: "20045-information-dashboard", Root: "/tmp/20045",
		Role: project.RoleProject, Aliases: "information-dashboard,20045", Status: project.StatusActive,
	})
	_, _ = st.UpsertProjectRecord(ProjectRecord{
		Key: "20041-qa-22222222", Name: "20041-qa-agent", Root: "/tmp/20041",
		Role: project.RoleProject, Aliases: "qa-agent,20041", Status: project.StatusActive,
	})

	// 1) Pure 5-digit service number "20045" matches as a weak hint (HighConfidence=false) so Jev confirms it.
	mNum, err := st.MatchProjectsInTextScored("20045 怎么部署的", "other-key", 2)
	if err != nil || len(mNum) != 1 || mNum[0].Record.Key != "20045-dash-11111111" {
		t.Fatalf("expected 20045 match, got %+v (err=%v)", mNum, err)
	}
	if mNum[0].HighConfidence {
		t.Fatalf("expected pure numeric alias 20045 to be weak hint (HighConfidence=false), got true")
	}

	// 2) Distinctive hyphenated short name "qa-agent" matches with HighConfidence=true (0ms fast path).
	mShort, err := st.MatchProjectsInTextScored("参考一下 qa-agent 的写法", "other-key", 2)
	if err != nil || len(mShort) != 1 || mShort[0].Record.Key != "20041-qa-22222222" {
		t.Fatalf("expected qa-agent match, got %+v (err=%v)", mShort, err)
	}
	if !mShort[0].HighConfidence {
		t.Fatalf("expected distinctive short alias qa-agent to be HighConfidence=true")
	}
}

func TestLongestPrefixPathMatchingForFilesAndText(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	_, _ = st.UpsertProjectRecord(ProjectRecord{
		Key: "hub-11111111", Name: "Zker67", Root: `C:\Vibe_Coding\Zker67`, Role: project.RoleHub, Status: project.StatusActive,
	})
	_, _ = st.UpsertProjectRecord(ProjectRecord{
		Key: "promem-22222222", Name: "pro-memory", Root: `C:\Vibe_Coding\Zker67\pro-memory`, Role: project.RoleProject, ParentKey: "hub-11111111", Status: project.StatusActive,
	})
	_, _ = st.UpsertProjectRecord(ProjectRecord{
		Key: "pro-33333333", Name: "pro", Root: `C:\Vibe_Coding\Zker67\pro`, Role: project.RoleProject, ParentKey: "hub-11111111", Status: project.StatusActive,
	})

	// 1) Deepest child project wins over enclosing hub for file paths.
	rec, ok := st.MatchProjectForFilePath(`C:\Vibe_Coding\Zker67\pro-memory\internal\hook\runtime.go`)
	if !ok || rec.Key != "promem-22222222" {
		t.Fatalf("expected promem-22222222 for child file path, got ok=%v rec=%+v", ok, rec)
	}
	// Hub-level file falls back cleanly to hub.
	hubRec, ok := st.MatchProjectForFilePath(`C:\Vibe_Coding\Zker67\REPOS.md`)
	if !ok || hubRec.Key != "hub-11111111" {
		t.Fatalf("expected hub-11111111 for root REPOS.md, got ok=%v rec=%+v", ok, hubRec)
	}

	// 2) Mentioning own child path inside pro-memory must NOT falsely match enclosing hub or sibling prefix "pro".
	ownMatches, err := st.MatchProjectsInTextScored(`Modified C:\Vibe_Coding\Zker67\pro-memory\cmd\main.go`, "promem-22222222", 4)
	if err != nil {
		t.Fatalf("MatchProjectsInTextScored own path: %v", err)
	}
	if len(ownMatches) != 0 {
		t.Fatalf("expected 0 external matches when mentioning own child path, got %+v", ownMatches)
	}

	// 3) Mentioning pro-memory path from another project matches ONLY pro-memory with MatchedByPath=true.
	extMatches, err := st.MatchProjectsInTextScored(`Updated file:///C:/Vibe_Coding/Zker67/pro-memory/internal/store/store.go`, "other-proj", 4)
	if err != nil {
		t.Fatalf("MatchProjectsInTextScored ext path: %v", err)
	}
	if len(extMatches) != 1 || extMatches[0].Record.Key != "promem-22222222" || !extMatches[0].MatchedByPath || !extMatches[0].HighConfidence {
		t.Fatalf("expected single path match for pro-memory, got %+v", extMatches)
	}
}
