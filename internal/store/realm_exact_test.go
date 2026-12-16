package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/project"
)

func TestAllowsCrossProjectRealm(t *testing.T) {
	cases := []struct {
		src, dst string
		want     bool
	}{
		{"", "", true},
		{"work", "work", true},
		{"Work", " work ", true},
		{"work", "personal", false},
		{"work", "", false},
		{"", "work", false},
	}
	for _, c := range cases {
		if got := AllowsCrossProjectRealm(c.src, c.dst); got != c.want {
			t.Fatalf("AllowsCrossProjectRealm(%q,%q)=%v want %v", c.src, c.dst, got, c.want)
		}
	}
	if NormalizeRealm(" IndieArk Co! ") != "indiearkco" {
		t.Fatalf("unexpected realm normalization %q", NormalizeRealm(" IndieArk Co! "))
	}
}

func TestHubRealmFlowsToChildren(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	hubRoot := filepath.Join(home, "Zker67")
	childRoot := filepath.Join(hubRoot, "notes-app")
	lateRoot := filepath.Join(hubRoot, "late-app")
	for _, d := range []string{childRoot, lateRoot} {
		_ = os.MkdirAll(d, 0o755)
	}
	if _, err := st.UpsertProjectRecord(ProjectRecord{Key: "child-1", Name: "notes-app", Root: childRoot, Role: project.RoleProject}); err != nil {
		t.Fatalf("child: %v", err)
	}
	if _, err := st.UpsertProjectRecord(ProjectRecord{Key: "hub-1", Name: "Zker67", Root: hubRoot, Role: project.RoleHub, Realm: "Personal"}); err != nil {
		t.Fatalf("hub: %v", err)
	}
	child, _ := st.GetProjectByKey("child-1")
	if child.ParentKey != "hub-1" || child.Realm != "personal" {
		t.Fatalf("expected existing child to inherit hub realm, got parent=%q realm=%q", child.ParentKey, child.Realm)
	}
	// Projects registered later (e.g. first hook capture) inherit too.
	if err := st.UpsertProject(project.Identity{Key: "late-1", Name: "late-app", Root: lateRoot}); err != nil {
		t.Fatalf("late: %v", err)
	}
	late, _ := st.GetProjectByKey("late-1")
	if late.Realm != "personal" {
		t.Fatalf("expected newly registered child to inherit realm, got %q", late.Realm)
	}
	// An explicit child realm is not overwritten by the hub.
	_, _ = st.UpsertProjectRecord(ProjectRecord{Key: "child-1", Name: "notes-app", Root: childRoot, Role: project.RoleProject, ParentKey: "hub-1", Realm: "lab"})
	_, _ = st.UpsertProjectRecord(ProjectRecord{Key: "hub-1", Name: "Zker67", Root: hubRoot, Role: project.RoleHub, Realm: "personal"})
	if c, _ := st.GetProjectByKey("child-1"); c.Realm != "lab" {
		t.Fatalf("explicit child realm must be preserved, got %q", c.Realm)
	}
}

func TestExactSearchLiteralMatchingPagingAndSnippets(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	add := func(pk, content, tags string) Fact {
		f, err := st.AddFact(Fact{Scope: ScopeProject, ProjectKey: pk, Content: content, Tags: tags})
		if err != nil {
			t.Fatalf("add: %v", err)
		}
		return f
	}
	add("p1", "VPS 192.255.195.224 runs Caddy on port 8443", "ops")
	add("p1", "Discount rule: 100% off only with code_x", "pricing")
	add("p1", `Windows path C:\tools\bin must be on PATH`, "")
	add("p1", "前端统一使用中文文案，错误提示也写中文", "")
	long := add("p1", strings.Repeat("背景说明很长的一段文字。", 30)+"关键端口 5432 用于数据库"+strings.Repeat("后续补充说明。", 30), "")
	add("other", "VPS 192.255.195.224 belongs to another project", "")
	_, _ = st.AddFact(Fact{Scope: ScopeGlobal, Content: "Global note mentions 192.255.195.224 too"})
	for i := 0; i < 12; i++ {
		add("p1", "retry policy uses ERR_TIMEOUT_42 backoff step "+string(rune('a'+i)), "")
	}

	ctx := context.Background()
	res, err := st.ExactSearch(ctx, ExactSearchOptions{Query: "192.255.195.224", ProjectKeys: []string{"p1"}, IncludeGlobal: true})
	if err != nil || res.Total != 2 {
		t.Fatalf("expected 2 scoped hits (project + global), got total=%d err=%v", res.Total, err)
	}

	// LIKE wildcards are matched literally.
	if r, _ := st.ExactSearch(ctx, ExactSearchOptions{Query: "100%", ProjectKeys: []string{"p1"}}); r.Total != 1 {
		t.Fatalf("expected literal %% match, got %d", r.Total)
	}
	if r, _ := st.ExactSearch(ctx, ExactSearchOptions{Query: "code_x", ProjectKeys: []string{"p1"}}); r.Total != 1 {
		t.Fatalf("expected literal _ match, got %d", r.Total)
	}
	if r, _ := st.ExactSearch(ctx, ExactSearchOptions{Query: "%", ProjectKeys: []string{"p1"}}); r.Total != 0 {
		t.Fatalf("single ASCII char must be rejected or match nothing")
	}
	if r, _ := st.ExactSearch(ctx, ExactSearchOptions{Query: `C:\tools`, ProjectKeys: []string{"p1"}}); r.Total != 1 {
		t.Fatalf("expected literal backslash match, got %d", r.Total)
	}

	// Single ASCII char rejected, single CJK char allowed.
	if _, err := st.ExactSearch(ctx, ExactSearchOptions{Query: "a", ProjectKeys: []string{"p1"}}); !errors.Is(err, ErrExactQueryTooShort) {
		t.Fatalf("expected too-short error, got %v", err)
	}
	if r, err := st.ExactSearch(ctx, ExactSearchOptions{Query: "中", ProjectKeys: []string{"p1"}}); err != nil || r.Total != 1 {
		t.Fatalf("expected single CJK char to be allowed, got total=%d err=%v", r.Total, err)
	}

	// Paging with stable total.
	p1, _ := st.ExactSearch(ctx, ExactSearchOptions{Query: "err_timeout_42", ProjectKeys: []string{"p1"}, Limit: 5})
	p3, _ := st.ExactSearch(ctx, ExactSearchOptions{Query: "ERR_TIMEOUT_42", ProjectKeys: []string{"p1"}, Limit: 5, Offset: 10})
	if p1.Total != 12 || len(p1.Hits) != 5 || p3.Total != 12 || len(p3.Hits) != 2 || p3.Offset != 10 {
		t.Fatalf("unexpected paging p1=%d/%d p3=%d/%d", p1.Total, len(p1.Hits), p3.Total, len(p3.Hits))
	}

	// Exact id ranks first; long content gets a centered snippet with ellipses on both sides.
	r, _ := st.ExactSearch(ctx, ExactSearchOptions{Query: "5432", ProjectKeys: []string{"p1"}})
	if len(r.Hits) != 1 || r.Hits[0].Fact.ID != long.ID {
		t.Fatalf("expected long fact hit")
	}
	snip := r.Hits[0].Snippet
	if !strings.HasPrefix(snip, "…") || !strings.HasSuffix(snip, "…") || !strings.Contains(snip, "5432") || len([]rune(snip)) > ExactSnippetMaxRunes+2 {
		t.Fatalf("unexpected centered snippet %q", snip)
	}
	byID, _ := st.ExactSearch(ctx, ExactSearchOptions{Query: long.ID, ProjectKeys: []string{"p1"}})
	if len(byID.Hits) == 0 || byID.Hits[0].Fact.ID != long.ID {
		t.Fatalf("exact id must rank first")
	}

	if ShouldHintHybridFallback("怎么部署这个服务") || !ShouldHintHybridFallback("怎么把这个服务部署到新的服务器上") || !ShouldHintHybridFallback("how to deploy") || ShouldHintHybridFallback("8443") {
		t.Fatalf("unexpected hybrid fallback hint heuristics")
	}
}
