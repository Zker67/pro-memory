package history

import (
	"errors"
	"testing"

	"github.com/Zker67/pro-memory/internal/testutil"
)

func TestOptionalMirrorVisibilityAndRevocation(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "cursor", "cursor_ide", "qwen_work", "qwen_legacy")
	const body = "独有内容"
	l.add("cursor", "same", l.here, "primary", 1, "primary")
	l.add("cursor_ide", "same", l.here, "copy", 2, "prompt", body)
	l.add("qwen_work", "q", l.here, "current", 5, "current")
	l.add("qwen_legacy", "q", l.here, "legacy", 6, body)
	l.add("cursor_ide", "same", testutil.TempProject(t), "foreign", 7, body)
	r := l.reader("project")
	input := ListInput{IncludeDuplicates: true, Filter: Filter{Agent: "cursor_ide"}}
	var hit Hit
	for _, indexed := range []bool{false, true} {
		if indexed {
			if err := l.s.RefreshHistoryIndex(ctx); err != nil {
				t.Fatal(err)
			}
		}
		if p, err := r.Search(ctx, SearchInput{Query: body}); err != nil || p.Total != 0 {
			t.Fatalf("default %+v %v", p, err)
		}
		list, err := r.List(ctx, ListInput{IncludeDuplicates: true})
		if err != nil || list.Total != 4 {
			t.Fatalf("expanded list %+v %v", list, err)
		}
		p, err := r.Search(ctx, SearchInput{ListInput: input, Query: body})
		if err != nil || p.Total != 1 || len(p.Sessions) != 1 || p.Sessions[0].Agent != "cursor_ide" || p.Sessions[0].MatchRole != "assistant" {
			t.Fatalf("expanded search %+v %v", p, err)
		}
		hit = p.Sessions[0]
		within, err := r.Search(ctx, SearchInput{ListInput: input, Query: body, Session: hit.Ref})
		if err != nil || len(within.Matches) != 1 || within.Matches[0].MessageID != hit.MessageID {
			t.Fatalf("expanded matches %+v %v", within, err)
		}
		if _, err = r.Show(ctx, ShowInput{Session: hit.Ref}); !errors.Is(err, errMissing) {
			t.Fatalf("implicit widening: %v", err)
		}
		if _, err = r.Show(ctx, ShowInput{Session: "same", IncludeDuplicates: true}); !errors.Is(err, errAmbiguous) {
			t.Fatalf("ambiguous native id: %v", err)
		}
		page, err := r.Show(ctx, ShowInput{Session: hit.Ref, IncludeDuplicates: true, PromptsOnly: true})
		if err != nil || len(page.Messages) != 1 || page.Messages[0].Body != "prompt" {
			t.Fatalf("user messages %+v %v", page, err)
		}
		page, err = r.Context(ctx, ContextInput{Session: hit.Ref, MessageID: hit.MessageID, IncludeDuplicates: true})
		if err != nil || len(page.Messages) != 1 || page.Messages[0].Body != body {
			t.Fatalf("context %+v %v", page, err)
		}
		if _, err = r.Context(ctx, ContextInput{Filter: Filter{Scope: "all"}, MessageID: hit.MessageID, IncludeDuplicates: true}); !errors.Is(err, errScope) {
			t.Fatalf("scope widened %v", err)
		}
	}
	f, err := l.s.NativeProgress(ctx, "copy")
	if err != nil {
		t.Fatal(err)
	}
	f.SnapshotUIDs = []string{"copy-0"}
	if _, _, err = l.s.CommitNative(ctx, f, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = r.Context(ctx, ContextInput{MessageID: hit.MessageID, IncludeDuplicates: true}); !errors.Is(err, errMissing) {
		t.Fatalf("hidden message remained available %v", err)
	}
	if err = l.s.RefreshHistoryIndex(ctx); err != nil {
		t.Fatal(err)
	}
	if p, err := r.Search(ctx, SearchInput{ListInput: input, Query: body}); err != nil || p.Total != 0 {
		t.Fatalf("hidden message returned %+v %v", p, err)
	}
	l.cfg.Collector.Roots["cursor_ide"] = t.TempDir()
	l.save()
	if _, err = r.Show(ctx, ShowInput{Session: hit.Ref, IncludeDuplicates: true}); !errors.Is(err, errMissing) {
		t.Fatalf("old reference survived root change: %v", err)
	}
}
