package native

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestFinchBranchForkAndMetadata(t *testing.T) {
	root := t.TempDir()
	body := `{"kind":"header","id":"new-fork","createdAt":1800000000000,"cwd":"/projects/app","parentSessionId":"parent"}
{"kind":"entry","id":"copy","type":"message","message":{"role":"assistant","content":"copied","usage":{"totalTokens":1000}}}
{"kind":"entry","id":"cut","parentId":"copy","type":"custom","customType":"finch.session_fork_committed","data":{"entryId":"copy"}}
[{"kind":"entry","id":"u","parentId":"cut","type":"message","timestamp":1800000001000,"message":{"role":"user","content":"new question"}},{"kind":"entry","id":"old","parentId":"u","type":"message","message":{"role":"assistant","content":"old answer","model":"stale","usage":{"totalTokens":800}}}]
{"kind":"value","op":"set","namespace":"pi.branch.tip","key":"main","value":"old"}
{"kind":"entry","id":"custom","parentId":"u","type":"custom","customType":"finch.session_info","data":{"name":"original title"}}
{"kind":"entry","id":"think","parentId":"custom","type":"message","message":{"role":"assistant","content":[{"type":"thinking","text":"private reasoning"}],"usage":{"totalTokens":8}}}
{"kind":"entry","id":"tool","parentId":"think","type":"message","message":{"role":"toolResult","content":"private tool output"}}
{"kind":"entry","id":"a","parentId":"tool","type":"message","message":{"role":"assistant","model":"small","timestamp":1800000002000,"usage":{"totalTokens":17},"content":[{"type":"text","text":"new answer"},{"type":"text","hidden":true,"text":"private"},{"type":"toolCall","text":"tool"}]}}
[{"kind":"value","op":"set","namespace":"pi.session.name","value":"Renamed"},{"kind":"value","op":"set","namespace":"pi.branch.tip","key":"main","value":"a"},{"kind":"value","op":"set","namespace":"pi.branch.tip","key":"main","value":null}]
{"kind":"value","op":"set","namespace":"pi.branch.tip","key":"side","value":"old"}
{"kind":"usage","totalTokens":90000}
`
	path := cliFixture(t, root, "pi/sessions/sample/stamp_fallback.jsonl", body)
	metadata := metadataSet{}
	var records []Record
	next, err := parseFinch(metadata.context(t.Context()), "finch", path, root, Cursor{}, int64(len(body)), func(r Record) error {
		records = append(records, r)
		return nil
	})
	want := []Record{
		{ID: "u", Session: "new-fork", CWD: "/projects/app", Role: "user", Text: "new question", Timestamp: 1800000001},
		{ID: "a", Session: "new-fork", Parent: "u", CWD: "/projects/app", Role: "assistant", Text: "new answer", Timestamp: 1800000002},
	}
	if err != nil || next != (Cursor{}) || !reflect.DeepEqual(records, want) {
		t.Fatalf("branch: %+v %+v %v", records, next, err)
	}
	if m := metadata["new-fork"]; m.Title != "Renamed" || m.Model != "small" || m.Tokens != 25 {
		t.Fatalf("active metadata: %+v", m)
	}
	backfill := metadataSet{}
	if err := backfillFinch(backfill.context(t.Context()), root, path); err != nil || !reflect.DeepEqual(backfill, metadata) {
		t.Fatalf("metadata replay: %+v %v", backfill, err)
	}
}

func TestFinchLegacyAndInterruptedSnapshots(t *testing.T) {
	root := t.TempDir()
	const question = `{"kind":"entry","type":"message","id":"first","message":{"role":"user","content":"question"}}`
	const tip = `{"kind":"value","op":"set","namespace":"pi.branch.tip","key":"main","value":"unknown"}`
	read := func(ctx context.Context, body string) ([]Record, error) {
		t.Helper()
		path := cliFixture(t, root, "time_legacy.jsonl", body)
		var rows []Record
		_, err := parseFinch(ctx, "finch", path, root, Cursor{}, int64(len(body)), func(r Record) error { rows = append(rows, r); return nil })
		return rows, err
	}
	for _, body := range []string{question, question + "\n" + tip, question + "\n" + question} {
		rows, err := read(t.Context(), body)
		if err != nil || len(rows) != 1 || rows[0].Session != "legacy" || rows[0].ID != "first" {
			t.Fatalf("legacy: %+v %v", rows, err)
		}
	}
	for _, body := range []string{"", question + "\n" + `[{"kind":`, `{"kind":"entry","type":"message","id":"unknown","parentId":"unknown"}` + "\n" + tip} {
		if rows, err := read(t.Context(), body); err == nil || len(rows) != 0 {
			t.Fatalf("invalid snapshot published: %+v %v", rows, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := read(ctx, question); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestFinchForkCutSurvivesBranchRewind(t *testing.T) {
	root := t.TempDir()
	body := `{"kind":"header","id":"fork","parentSessionId":"main"}
{"kind":"value","namespace":"pi.session.name","op":"set","value":"parent title"}
{"kind":"entry","type":"message","id":"u","message":{"role":"user","content":"inherited"}}
{"kind":"entry","type":"message","id":"a","parentId":"u","message":{"role":"assistant","content":"copy"}}
{"kind":"entry","type":"custom","customType":"finch.session_fork_committed","id":"mark","parentId":"a","data":{"entryId":"a"}}
{"kind":"entry","type":"message","id":"own","parentId":"u","message":{"role":"user","content":"branch only"}}
{"kind":"value","op":"set","namespace":"pi.branch.tip","key":"main","value":"own"}
`
	path := cliFixture(t, root, "stamp_fork.jsonl", body)
	meta := metadataSet{}
	var got []Record
	_, err := parseFinch(meta.context(t.Context()), "finch", path, root, Cursor{}, int64(len(body)), func(r Record) error { got = append(got, r); return nil })
	if err != nil || len(got) != 1 || got[0].ID != "own" || got[0].OwnerSession != "" || got[0].HistoryOnly {
		t.Fatalf("fork %+v %v", got, err)
	}
	if m := meta["fork"]; m.Title != "" || m.Relation != "fork" || m.ParentSession != "main" {
		t.Fatalf("relation %+v", m)
	}
}
