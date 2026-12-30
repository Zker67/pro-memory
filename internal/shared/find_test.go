package shared

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestInterleavedPagesUnevenSources(t *testing.T) {
	// Uneven buckets exercise the partial final round and exhaustion mid-page.
	totals := []int{0, 3, 1, 57, 22}
	var want []string
	for i := 0; i < 57; i++ {
		for j, n := range totals {
			if i < n {
				want = append(want, fmt.Sprintf("%d/%d", j, i))
			}
		}
	}
	for _, limit := range []int{1, 2, 3, 4, 5, 8, 19, 20} {
		for offset := 0; offset <= len(want)+1; offset++ {
			var groups []findGroup
			for j, n := range totals {
				if n == 0 {
					continue
				}
				load := func(from, limit int) ([]FindHit, int, error) {
					var items []FindHit
					for i := from; i < min(n, from+limit); i++ {
						items = append(items, FindHit{ID: fmt.Sprintf("%d/%d", j, i)})
					}
					return items, n, nil
				}
				items, _, _ := load(0, limit)
				groups = append(groups, findGroup{items: items, total: n, load: load})
			}
			var out FindPage
			check(t, out.merge(groups, offset, limit))
			var got []string
			for _, hit := range out.Items {
				got = append(got, hit.ID)
			}
			if !slices.Equal(got, want[min(len(want), offset):min(len(want), offset+limit)]) {
				t.Fatalf("offset=%d limit=%d %v", offset, limit, got)
			}
			if offset+limit < len(want) && out.NextOffset != offset+limit || offset+limit >= len(want) && out.NextOffset != 0 {
				t.Fatal("next offset")
			}
		}
	}
}

func TestFindSeparationAndMixedPaging(t *testing.T) {
	ctx := t.Context()
	s, other, st := fixture(t)
	cfg := must(config.Load(s.home))
	query := "海棠Atlas"
	must(store.WriteBoundedMarkdown(store.GlobalProfilePath(s.home), strings.Repeat("甲", 220)+query+" profile", 25))
	must(st.AddFact(store.Fact{Content: "project " + query, Scope: "project", ProjectKey: s.ProjectKey(), Category: "fact", Source: "manual"}))
	must(st.AddFact(store.Fact{Content: "private " + query, Scope: "project", ProjectKey: other.ProjectKey(), Category: "fact", Source: "manual"}))
	for i, workspace := range []*Service{s, other} {
		dir := filepath.Join(workspace.current.Root, "notes")
		check(t, os.Mkdir(dir, 0700))
		check(t, os.WriteFile(filepath.Join(dir, "atlas.md"), []byte(query+fmt.Sprint(i)), 0600))
		must(workspace.Grant(ctx, "hermes", "<project>/notes", "project"))
		must(workspace.Grant(ctx, "hermes", "<project>/notes/atlas.md", "project"))
		for _, agent := range []string{"claude", "codex"} {
			uid := fmt.Sprintf("%d%s", i, agent)
			m := store.NativeMessage{UID: uid, Host: agent, Root: cfg.Collector.Roots[agent], CWD: workspace.current.Root, Session: "same", Role: "user", Body: query + " history", TS: 1, Status: "history"}
			_, _, err := st.CommitNative(ctx, store.NativeFile{Key: uid, Stamp: "ok"}, []store.NativeMessage{m})
			check(t, err)
		}
	}
	page := must(s.Find(ctx, FindInput{Query: query}))
	if len(page.Items) != 5 || len(page.Unavailable) != 0 || page.NextOffset != 0 {
		t.Fatalf("unexpected results %+v", page)
	}
	first := must(s.Find(ctx, FindInput{Query: query, Source: "memory", Limit: 1}))
	second := must(s.Find(ctx, FindInput{Query: query, Source: "memory", Limit: 1, Offset: first.NextOffset}))
	if first.NextOffset != 1 || second.NextOffset != 0 || len(first.Items) != 1 || len(second.Items) != 1 ||
		first.Items[0].Source != "fact" || second.Items[0].Source != "profile" || !slices.Equal([]FindHit{first.Items[0], second.Items[0]}, page.Items[:2]) {
		t.Fatalf("memory paging: %+v / %+v", first, second)
	}
	if _, err := s.Find(ctx, FindInput{Query: query, Source: "memory", Agent: "codex"}); err == nil {
		t.Fatal("client filter must not be ignored")
	}
	counts := map[string]int{}
	for _, item := range page.Items {
		counts[item.Source]++
		if !strings.Contains(item.Snippet, query) || item.ProjectKey == other.ProjectKey() {
			t.Fatalf("wrong excerpt %+v", item)
		}
		switch item.Source {
		case "profile":
			if first := must(s.GlobalProfile(ctx, item.CharOffset, 160)); first.Body != item.Snippet {
				t.Fatal("profile continuation")
			}
		case "native":
			body := must(s.NativeRead(ctx, ReadInput{Grant: item.Grant, Ref: item.Ref, CharOffset: item.CharOffset}))
			if !strings.Contains(body.Body, query+"0") {
				t.Fatal("native continuation")
			}
		}
	}
	if !reflect.DeepEqual(counts, map[string]int{"profile": 1, "fact": 1, "native": 1, "history": 2}) {
		t.Fatal(counts)
	}
	var parts []FindHit
	for offset := 0; ; {
		p := must(s.Find(ctx, FindInput{Query: query, Limit: 2, Offset: offset}))
		parts = append(parts, p.Items...)
		if p.NextOffset == 0 {
			break
		}
		if p.NextOffset <= offset {
			t.Fatal("unstable cursor")
		}
		offset = p.NextOffset
	}
	if !slices.Equal(parts, page.Items) {
		t.Fatal("not stable")
	}
	if _, err := s.Find(ctx, FindInput{Query: query, Scope: "all"}); err == nil {
		t.Fatal("scope escalation")
	}
	all := must(s.WithHistoryScope("all").Find(ctx, FindInput{Query: query}))
	if len(all.Items) != 7 {
		t.Fatalf("history scope: %+v", all)
	}
	for _, h := range all.Items {
		if h.Source != "history" && h.ProjectKey == other.ProjectKey() {
			t.Fatal("crossed memory scope")
		}
	}
	if p := must(s.Find(ctx, FindInput{Query: query, Agent: "hermes"})); len(p.Items) != 1 || p.Items[0].Kind != "document" {
		t.Fatal("filter mismatch")
	}
	if p := must(s.Find(ctx, FindInput{Query: query, PromptsOnly: true})); len(p.Items) != 2 || p.Items[0].Source != "history" {
		t.Fatal("not user history")
	}
	if _, err := s.Find(ctx, FindInput{Query: query, Offset: -1}); err == nil {
		t.Fatal("negative offset")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.Find(cancelled, FindInput{Query: query}); err == nil {
		t.Fatal("cancelled")
	}
}

func TestProjectTemplatesStayLocalAndAtomic(t *testing.T) {
	ctx := t.Context()
	s, other, st := fixture(t)
	const pattern = "<project>/CODEBUDDY.md"
	for _, w := range []*Service{s, other} {
		check(t, os.WriteFile(filepath.Join(w.current.Root, "CODEBUDDY.md"), []byte("atlas"), 0600))
	}
	for _, path := range []string{"<project>/../CODEBUDDY.md", "<project>/", "<project>//outside.md", "<project>/./../x.md"} {
		if _, err := s.Grant(ctx, "codebuddy", path, "project"); err == nil {
			t.Fatal(path)
		}
	}
	if _, err := s.Grant(ctx, "codebuddy", pattern, "global"); err == nil {
		t.Fatal("global template")
	}
	rec := must(st.GetProjectByKey(other.ProjectKey()))
	rec.Realm = "work"
	must(st.UpsertProjectRecord(rec))
	if _, err := s.GrantProjects(ctx, "codebuddy", pattern, []string{other.current.Root}); err == nil {
		t.Fatal("foreign realm")
	}
	_, selections, err := st.NativeSettings(ctx, s.current.Key, "all")
	check(t, err)
	if len(selections) != 0 {
		t.Fatal("partial grant")
	}
	if rows := must(s.NativeList(ctx, NativeInput{Query: "atlas"})).Items; len(rows) != 1 || !AutomaticSource(rows[0].Grant) || rows[0].ProjectKey != s.current.Key {
		t.Fatal("automatic discovery crossed projects or duplicated aliases")
	}
	rec.Realm = ""
	must(st.UpsertProjectRecord(rec))
	got := must(s.GrantProjects(ctx, "codebuddy", pattern, []string{other.current.Root, other.current.Root}))
	if len(got) != 2 || got[0].ProjectKey == got[1].ProjectKey {
		t.Fatal("scope")
	}
	if repeated := must(s.GrantProjects(ctx, "codebuddy", pattern, []string{other.current.Root})); !slices.Equal(got, repeated) {
		t.Fatal("not idempotent")
	}
	check(t, s.Revoke(ctx, got[0].ID))
	if len(must(s.NativeList(ctx, NativeInput{})).Items) != 0 || len(must(other.NativeList(ctx, NativeInput{})).Items) != 1 {
		t.Fatal("revocation leaked")
	}
}

func TestFindPinnedNestedWorkspace(t *testing.T) {
	parent, _, st := fixture(t)
	ctx := t.Context()
	cfg := must(config.Load(parent.home))
	root := filepath.Join(parent.current.Root, "nested")
	marker := filepath.Join(root, ".git")
	check(t, os.MkdirAll(marker, 0700))
	s := must(New(parent.home, root))
	if s.ProjectKey() == parent.ProjectKey() {
		t.Fatal("nested repository did not resolve independently")
	}
	m := store.NativeMessage{UID: "parent-message", Host: "codex", Root: cfg.Collector.Roots["codex"], CWD: parent.current.Root, Session: "parent-session", Role: "user", Body: "confined-to-parent", TS: 1, Status: "history"}
	_, _, err := st.CommitNative(ctx, store.NativeFile{Key: m.UID, Stamp: "ok"}, []store.NativeMessage{m})
	check(t, err)
	check(t, os.Rename(marker, marker+"-former"))
	q := FindInput{Source: "history", Query: m.Body}
	if len(must(parent.Find(ctx, q)).Items) != 1 || len(must(s.Find(ctx, q)).Items) != 0 {
		t.Fatal("a changed checkout widened the history scope of a running service")
	}
}

func TestMissingGrantIdentifiedWithoutHidingHealthyMatches(t *testing.T) {
	s, _, _ := fixture(t)
	ctx := t.Context()
	dir := t.TempDir()
	var first Grant
	for _, name := range []string{"first", "second"} {
		path := filepath.Join(dir, name+".md")
		check(t, os.WriteFile(path, []byte("needle"), 0600))
		g := must(s.Grant(ctx, "hermes", path, "project"))
		if name == "first" {
			first = g
			check(t, os.Rename(path, path+".other"))
		}
	}
	q := FindInput{Query: "needle", Source: "native"}
	res := must(s.Find(ctx, q))
	page := must(s.NativeList(ctx, NativeInput{Query: q.Query}))
	if len(res.Items) != 1 || len(page.Items) != 1 || !slices.Equal(res.NativeGaps, page.NativeGaps) || !slices.Equal(res.NativeGaps, []NativeGap{{Agent: "hermes", Grant: first.ID, Unavailable: true}}) {
		t.Fatalf("lost partial results %+v", res)
	}
	check(t, s.Revoke(ctx, first.ID))
	if again := must(s.Find(ctx, q)); len(again.NativeGaps) > 0 || len(again.Unavailable) > 0 {
		t.Fatal("revoked grant visible")
	}
}
