package history

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

func TestPromptsOnlySearchShowAndContext(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "codex")
	r := l.reader("project")
	other := testutil.TempProject(t)
	rows := []store.NativeMessage{
		{UID: "inherited", Owner: "original", Role: "user", Body: "target inherited"},
		{UID: "forwarded", Owner: "alma:chat", Role: "user", Body: "target forwarded"},
		{UID: "task", Subagent: true, Role: "user", Body: "target delegated"},
		{UID: "first", Role: "user", Body: "target first"},
		{UID: "answer", Role: "assistant", Body: "target reply"},
		{UID: "second", Owner: "mixed", Role: "user", Body: "target second"},
		{UID: "long", Role: "user", Body: strings.Repeat("测试", 145)},
		{UID: "other", CWD: other, Role: "user", Body: "target private-project"},
		{UID: "only", Session: "assistant", Role: "assistant", Body: "reply only"},
		{UID: "named", Session: "named", Role: "user", Body: "unrelated"},
	}
	root := l.cfg.Collector.Roots["codex"]
	for i := range rows {
		m := &rows[i]
		m.Host, m.Root, m.TS, m.Status = "codex", root, int64(i+1), "history"
		if m.Session == "" {
			m.Session = "mixed"
		}
		if m.CWD == "" {
			m.CWD = l.here
		}
	}
	if _, _, err := l.s.CommitNative(ctx, store.NativeFile{Key: "fixture", Stamp: "ok"}, rows); err != nil {
		t.Fatal(err)
	}
	if err := l.s.SaveHistoryMetadata(ctx, "codex", root, []store.SessionMetadata{{Session: "named", Title: "target title-only"}}); err != nil {
		t.Fatal(err)
	}
	var ref string
	for _, indexed := range []bool{false, true} {
		if indexed {
			if err := l.s.RefreshHistoryIndex(ctx); err != nil {
				t.Fatal(err)
			}
		}
		res, err := r.Search(ctx, SearchInput{ListInput: ListInput{IncludeDuplicates: true}, Query: "target", PromptsOnly: true})
		if err != nil || res.Total != 1 || len(res.Sessions) != 1 || res.Sessions[0].MessageCount != 2 ||
			res.Sessions[0].MatchRole != "user" || res.Sessions[0].TitleMatch || res.Sessions[0].Title != "target first" {
			t.Fatalf("indexed=%t prompt search: %+v %v", indexed, res, err)
		}
		ref = res.Sessions[0].Ref
		legacy, err := r.Search(ctx, SearchInput{Query: "target", Session: ref, Role: "user"})
		if err != nil || legacy.Total != 5 {
			t.Fatalf("role=user lost inherited or delegated turns: %+v %v", legacy, err)
		}
		q := SearchInput{Query: "target", Session: ref, Role: "user", PromptsOnly: true, ListInput: ListInput{Limit: 1}}
		first, err := r.Search(ctx, q)
		if err != nil || first.Total != 2 || first.NextOffset != 1 || len(first.Matches) != 1 || first.Matches[0].Snippet != "target first" {
			t.Fatalf("prompt matches page one: %+v %v", first, err)
		}
		q.Offset = first.NextOffset
		last, err := r.Search(ctx, q)
		if err != nil || last.Total != 2 || last.NextOffset != 0 || len(last.Matches) != 1 || last.Matches[0].Snippet != "target second" {
			t.Fatalf("prompt matches page two: %+v %v", last, err)
		}
		input := ShowInput{Session: ref, PromptsOnly: true, Limit: 2, ReadBudget: ReadBudget{MaxChars: 200, MessageChars: 100}}
		p, err := r.Show(ctx, input)
		if err != nil || !p.PromptsOnly || p.Count != 3 || p.Offset != 0 || p.NextOffset != 2 || len(p.Messages) != 2 ||
			p.Title != "target first" || p.Messages[0].MessageID != first.Matches[0].MessageID || p.Messages[1].MessageID != last.Matches[0].MessageID {
			t.Fatalf("show prompt page one: %+v %v", p, err)
		}
		input.Offset = p.NextOffset
		p, err = r.Show(ctx, input)
		if err != nil || p.Count != 3 || p.Offset != 2 || p.NextOffset != 0 || len(p.Messages) != 1 || p.Messages[0].NextChar != 100 {
			t.Fatalf("show prompt page two: %+v %v", p, err)
		}
		input.Offset = 300
		if end, err := r.Show(ctx, input); err != nil || end.Offset != 3 || end.Count != 3 || len(end.Messages) != 0 || end.NextOffset != 0 {
			t.Fatalf("past last prompt: %+v %v", end, err)
		}
		after := 1
		full, err := r.Context(ctx, ContextInput{Session: ref, MessageID: first.Matches[0].MessageID, After: &after})
		if err != nil || full.PromptsOnly || full.Count != 7 || len(full.Messages) != 2 || !full.Messages[0].Target || full.Messages[1].Body != "target reply" {
			t.Fatalf("original context was not restored: %+v %v", full, err)
		}
		raw, _ := json.Marshal(full)
		if strings.Contains(string(raw), "prompts_only") {
			t.Fatal("legacy response gained an optional false field")
		}
		empty, err := r.Show(ctx, ShowInput{Session: "assistant", PromptsOnly: true})
		if err != nil || !empty.PromptsOnly || empty.Count != 0 || empty.Title != "" || len(empty.Messages) != 0 {
			t.Fatalf("empty view exposed a reply: %+v %v", empty, err)
		}
	}
	if _, err := r.Search(ctx, SearchInput{Query: "target", Role: "assistant", PromptsOnly: true}); err == nil {
		t.Fatal("accepted an incompatible role")
	}
	outside := store.HistoryRef("codex", root, "mixed", other)
	for _, id := range []string{outside, ref} {
		if id == ref {
			l.cfg.Hosts.Disabled = []string{"codex"}
			l.cfg.Collector.ExtractDisabled = []string{"codex"}
			l.save()
			if got, err := r.Show(ctx, ShowInput{Session: id, PromptsOnly: true}); err != nil || got.Count != 3 {
				t.Fatalf("disabled Hook and extraction hid authorized prompts: %+v %v", got, err)
			}
			if got, err := r.Search(ctx, SearchInput{Session: id, Query: "target", PromptsOnly: true}); err != nil || got.Total != 2 {
				t.Fatalf("disabled Hook and extraction changed authorized matches: %+v %v", got, err)
			}
			delete(l.cfg.Collector.Roots, "codex")
			l.save()
		}
		if _, err := r.Show(ctx, ShowInput{Session: id, PromptsOnly: true}); !errors.Is(err, errMissing) {
			t.Fatalf("unauthorized prompt page: %v", err)
		}
		if got, err := r.Search(ctx, SearchInput{Session: id, Query: "target", PromptsOnly: true}); len(got.Matches) != 0 || err != nil && !errors.Is(err, errMissing) {
			t.Fatalf("unauthorized prompt matches: %+v %v", got, err)
		}
	}
}
