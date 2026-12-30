package history

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/historysource"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

func TestClientCountsFollowVisibleList(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "codex", "claude")
	peer, private := testutil.TempProject(t), testutil.TempProject(t)
	l.register(l.here, "work")
	peerKey := l.register(peer, "work")
	l.register(private, "private")
	l.add("codex", "moved", l.here, "one", 1, "question", "answer")
	l.add("codex", "moved", private, "two", 4, "outside")
	l.add("codex", "moved", peer, "three", 5, "peer")
	l.add("claude", "current", l.here, "four", 7, "current")
	l.add("claude", "other", "", "five", 9, "unassigned")
	r := l.reader("all")
	for _, indexed := range []bool{false, true} {
		if indexed {
			if err := l.s.RefreshHistoryIndex(ctx); err != nil {
				t.Fatal(err)
			}
		}
		for _, f := range []Filter{{Scope: "project"}, {Scope: "realm"}, {Scope: "all"}, {Agent: "codex"}, {Project: peerKey}} {
			list, err := r.List(ctx, ListInput{Filter: f})
			if err != nil || list.Total == 0 {
				t.Fatal(list, err)
			}
			counts := map[string]store.HistoryClientCount{}
			for _, h := range list.Sessions {
				c := counts[h.Agent]
				c.Sessions++
				c.Messages += h.Count
				c.LastTS = max(c.LastTS, h.LastTS)
				counts[h.Agent] = c
			}
			total := len(counts)
			for n := 0; n <= total; n++ {
				page, err := r.Clients(ctx, ClientsInput{Filter: f, Offset: n, Limit: 1})
				if err != nil || page.Total != total || page.Offset != n || len(page.Clients) != min(1, total-n) ||
					(n+1 < total && page.NextOffset != n+1) || (n+1 >= total && page.NextOffset != 0) {
					t.Fatal(indexed, f, page, err)
				}
				for _, client := range page.Clients {
					expected := counts[client.Agent]
					if client.Name == "" || client.Sessions != expected.Sessions || client.Messages != expected.Messages || client.LastTS != expected.LastTS {
						t.Fatal(client, expected)
					}
					delete(counts, client.Agent)
				}
			}
			if len(counts) > 0 {
				t.Fatal(counts)
			}
		}
	}
	if _, err := l.reader("project").Clients(ctx, ClientsInput{Filter: Filter{Scope: "all"}}); !errors.Is(err, errScope) {
		t.Fatal(err)
	}
	if _, err := r.Clients(ctx, ClientsInput{Limit: 51}); err == nil {
		t.Fatal("oversized page")
	}
}

func TestInspectReturnsOnlyOneAuthorizedSection(t *testing.T) {
	l := newLibrary(t, "codex")
	ctx := t.Context()
	root := l.cfg.Collector.Roots["codex"]
	l.add("codex", "base", l.here, "a", 1, "BODY_PRIVATE", "answer")
	l.add("codex", "child", l.here, "b", 4, "child body")
	l.add("codex", "sibling", l.here, "c", 6, "other body")
	l.add("codex", "external", testutil.TempProject(t), "d", 7, "hidden")
	if err := l.s.SaveHistoryMetadata(ctx, "codex", root, []store.SessionMetadata{
		{Session: "base", Model: "model", GitBranch: "feat/inspect", Source: "/private/path", Tokens: 4321},
		{Session: "child", ParentSession: "base", Relation: "fork"},
		{Session: "sibling", ParentSession: "base", Relation: "fork"},
		{Session: "external", ParentSession: "base", Relation: "fork"},
	}); err != nil {
		t.Fatal(err)
	}
	r := l.reader("project")
	ref := store.HistoryRef("codex", root, "base", l.here)
	for _, indexed := range []bool{false, true} {
		if indexed {
			if err := l.s.RefreshHistoryIndex(ctx); err != nil {
				t.Fatal(err)
			}
		}
		got, err := r.Inspect(ctx, InspectInput{Session: ref})
		if err != nil || got.Info == nil || got.Info.Ref != ref || got.Info.Model != "model" || got.Info.GitBranch != "feat/inspect" || got.Info.Tokens != 4321 || got.Info.Title != "" || got.Info.Origin != "" || !got.Info.ToolsSupported {
			t.Fatal(indexed, got, err)
		}
		data, err := json.Marshal(got)
		if err != nil || strings.Contains(string(data), "BODY_PRIVATE") || strings.Contains(string(data), "/private") || got.Source != nil || got.Tools != nil || got.Resume != nil || got.Relations != nil {
			t.Fatal(string(data), err)
		}
		seen := map[string]bool{}
		one := 1
		for offset := 0; offset < 2; offset++ {
			link, err := r.Inspect(ctx, InspectInput{Session: ref, Section: "relations", Offset: &offset, Limit: &one})
			p := link.Relations
			if err != nil || p == nil || p.Total != 2 || len(p.Items) != 1 || p.NextOffset != 1-offset || p.Items[0].Parent || seen[p.Items[0].Session] {
				t.Fatal(indexed, p, err)
			}
			seen[p.Items[0].Session] = true
			back, err := r.Inspect(ctx, InspectInput{Session: p.Items[0].Session, Section: "relations"})
			if err != nil || back.Relations == nil || len(back.Relations.Items) != 1 || !back.Relations.Items[0].Parent || back.Relations.Items[0].Session != ref {
				t.Fatal(back, err)
			}
		}
	}
	if _, err := r.Inspect(ctx, InspectInput{Session: ref, Section: "tools"}); !errors.Is(err, errTools) {
		t.Fatal(err)
	}
	zero := 0
	for _, in := range []InspectInput{{Session: "base"}, {Session: "h1_" + strings.Repeat("x", 32)}, {Session: ref, Section: "raw"}, {Session: ref, Offset: &zero}, {Session: ref, Section: "relations", Limit: &zero}, {Session: ref, Filter: Filter{Scope: "all"}}} {
		if _, err := r.Inspect(ctx, in); err == nil {
			t.Fatal(in)
		}
	}
	l.cfg.Collector.Roots["codex"] = t.TempDir()
	l.save()
	l.add("codex", "base", l.here, "new", 10, "replacement")
	for _, section := range []string{"info", "relations", "tools", "source", "resume"} {
		if _, err := r.Inspect(ctx, InspectInput{Session: ref, Section: section}); !errors.Is(err, errMissing) {
			t.Fatal(section, err)
		}
	}
}

func TestInspectionDisplayBounds(t *testing.T) {
	for _, value := range []string{"/home/me", `C:\private`, "https://example.org/data", "spoof\u202e", "test\nx"} {
		if displayField(value) != "" {
			t.Fatal("unsafe field")
		}
	}
	if len([]rune(displayField(strings.Repeat("字", 130)))) != 80 {
		t.Fatal("unbounded metadata")
	}
	for _, value := range []string{"sk-abcdefghijklmnopqrstu", "gho_abcdefghijklmnopqrstuvwxyz"} {
		hint := manualResume(historysource.HistoryActions{ResumeCommand: "codex resume " + value, ResumeLink: "alma://thread/" + value})
		if hint.Command != "" || hint.Link != "" || hint.Status == "" {
			t.Fatal("sensitive resume hint")
		}
	}
}

func TestMetadataOnlyKeepsReferencesWithoutFallbackOrExcerpts(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "codex")
	l.add("codex", "a", l.here, "a", 1, "privateneedle question", "privateneedle answer")
	l.add("codex", "b", l.here, "b", 6, "private message")
	if err := l.s.SaveHistoryMetadata(ctx, "codex", l.cfg.Collector.Roots["codex"], []store.SessionMetadata{{Session: "b", Title: "native title"}}); err != nil {
		t.Fatal(err)
	}
	r := l.reader("")
	for _, indexed := range []bool{false, true} {
		if indexed {
			if err := l.s.RefreshHistoryIndex(ctx); err != nil {
				t.Fatal(err)
			}
		}
		normal, err := r.List(ctx, ListInput{})
		if err != nil || len(normal.Sessions) != 2 || !strings.Contains(normal.Sessions[1].Title, "privateneedle") {
			t.Fatal(normal, err)
		}
		minimal := ListInput{MetadataOnly: true}
		page, err := r.List(ctx, minimal)
		if err != nil || len(page.Sessions) != 2 || page.Sessions[0].Title != "native title" || page.Sessions[1].Title != "" || page.Sessions[1].Ref != normal.Sessions[1].Ref {
			t.Fatal(page, err)
		}
		for _, s := range []string{"", page.Sessions[1].Ref} {
			res, err := r.Search(ctx, SearchInput{ListInput: minimal, Query: "privateneedle", Session: s})
			b, _ := json.Marshal(res)
			if err != nil || strings.Contains(string(b), "private") || s == "" && (len(res.Sessions) != 1 || res.Sessions[0].MessageID == 0) || s != "" && (len(res.Matches) != 2 || res.Matches[0].MessageID == 0) {
				t.Fatal(indexed, res, err)
			}
		}
	}
}
