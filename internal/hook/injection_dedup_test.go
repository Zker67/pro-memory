package hook

import (
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestDuplicateBulletsDoNotChangeStaticHeader(t *testing.T) {
	fx := newHubFixture(t)
	for _, dir := range []string{fx.hubDir, fx.childDir} {
		proj := project.Resolve(dir)
		render := func(md string) string {
			t.Helper()
			if _, err := store.WriteBoundedMarkdown(store.GlobalProfilePath(fx.home), md, 25); err != nil {
				t.Fatal(err)
			}
			return buildSessionStartContext(fx.home, fx.cfg, proj)
		}
		const pref = "- [preference] keep the API version stable"
		const md = "# Global Profile\n" + pref + "\n- [workflow] run tests before packaging"
		before := render(md)
		after := render(md + "\n" + pref)
		t.Logf("%s: original=%d duplicate-appended=%d bytes", proj.Name, len(before), len(after))
		if before != after {
			t.Errorf("duplicate bullet changed the session header or digest")
		}
		distinct := render(md + "\n## Other context\n" + pref)
		if strings.Count(distinct, pref) != 2 {
			t.Errorf("collapsed bullets under distinct headings")
		}
	}
}

func TestMountCoverageKeepsAdditionalConstraintsAndSources(t *testing.T) {
	fx := newHubFixture(t)
	child := project.Resolve(fx.childDir)
	target := store.ProjectRecord{Key: child.Key, Name: child.Name, Root: child.Root}
	const card = "Codex Hook trusted_hash 变化会阻止会话注入"
	const equivalent = "- [pitfall] Codex Hook `trusted_hash` 变化会阻止会话注入。"
	const constraint = "- [pitfall] " + card + "，修改前要备份设置"
	const planned = "- [planned] " + card
	const other = "- [decision] sync retries start after 10 minutes"
	const duplicate = "- [workflow] verify the client version"
	const notes = "# Project Notes\n" + equivalent + "\n" + constraint + "\n" + planned + "\n" + other + "\n" + duplicate + "\n" + duplicate
	path, _ := store.ResolveProjectNotesPath(fx.home, child)
	if _, err := store.WriteBoundedMarkdown(path, notes, 25); err != nil {
		t.Fatal(err)
	}
	got := buildMountBody(fx.home, target, []store.Fact{
		{Scope: store.ScopeProject, ProjectKey: child.Key, Category: "pitfall", Content: card},
		{Scope: store.ScopeProject, ProjectKey: "another-project", Category: "decision", Content: strings.TrimPrefix(other, "- [decision] ")},
	})
	t.Logf("mount=%d bytes (notes=%d)", len(got), len(notes))
	if want := strings.Join([]string{constraint, planned, other, duplicate}, "\n"); got != want {
		t.Fatalf("expected only equivalent same-project lines to be removed, got:\n%s", got)
	}
}

func TestMountDuplicateBudget(t *testing.T) {
	fx := newHubFixture(t)
	child := project.Resolve(fx.childDir)
	target := store.ProjectRecord{Key: child.Key, Name: child.Name, Root: child.Root}
	const repeated = "- [decision] use SQLite for local state\n"
	const final = "- [workflow] check migrations"
	path, _ := store.ResolveProjectNotesPath(fx.home, child)
	if _, err := store.WriteBoundedMarkdown(path, strings.Repeat(repeated, hubMountMaxLines)+final, 25); err != nil {
		t.Fatal(err)
	}
	got := buildMountBody(fx.home, target, nil)
	t.Logf("mounted=%d bytes; final=%t", len(got), strings.Contains(got, final))
	if got != repeated+final {
		t.Errorf("duplicate bullets consumed the mount budget")
	}
}

func TestNoteCoveragePreservesMeaning(t *testing.T) {
	cards := []store.Fact{{Category: "decision", Content: "Codex Hook 使用版本 12。更新前记录原配置。"}}
	for _, tc := range []struct {
		text string
		want bool
	}{
		{"Codex Hook 使用版本 12", true},
		{"Codex Hook 使用版本 1", false},
		{"Codex Hook 不使用版本 12", false},
		{"Codex Hook 使用版本 12，需用户授权", false},
	} {
		if repeatsRecalledCard("- [decision] "+tc.text, cards) != tc.want {
			t.Errorf("unexpected coverage for %q", tc.text)
		}
	}
	const repeated = "- preference\n- preference"
	for _, md := range []string{
		repeated + "\n\t- nested",
		repeated + "\nextra context",
		"```md\n" + repeated + "\n```",
	} {
		if store.UniqueNoteBullets(md) != md {
			t.Errorf("changed structured Markdown: %q", md)
		}
	}
}
