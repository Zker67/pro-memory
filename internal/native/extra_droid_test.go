package native

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestDroidForkPreservesIndependentQuestions(t *testing.T) {
	root := t.TempDir()
	header := `{"type":"session_start","id":"child","parent":"original","forkedAtMessageId":"cut","lastCwd":"/new","cwd":"/old"}` + "\n"
	prefix := `{"type":"message","id":"one","sessionId":"original","cwd":"/other","message":{"role":"user","content":"same question"}}
{"type":"message","message":{"role":"assistant","content":"no stable ID"}}
{"type":"message","id":"cut","message":{"role":"assistant","content":"inherited answer"}}
`
	after := `{"type":"message","id":"new","message":{"role":"user","content":"same question"}}
{"type":"message","id":"newer","message":{"role":"user","content":"same question"}}
`
	for _, rel := range []string{"project/fork.jsonl", "btw/aside.jsonl"} {
		t.Run(rel, func(t *testing.T) {
			// There is no original file under this grant. Every record must
			// remain available to the store, even when an owner is known.
			path := extraFixture(t, root, rel, header+prefix+after)
			rows, cursor, err := readExtraFixture(t, "factory", root, path, Cursor{})
			if err != nil || len(rows) != 5 {
				t.Fatalf("read %d rows: %v", len(rows), err)
			}
			for i, want := range []string{"original", "", "original", "", ""} {
				if rows[i].Session != "child" || rows[i].OwnerSession != want || rows[i].Subagent {
					t.Fatalf("row %d has incorrect attribution: %+v", i, rows[i])
				}
			}
			if rows[0].CWD != "/other" || rows[3].CWD != "/new" || rows[3].ID == rows[4].ID ||
				rows[3].Text != rows[0].Text || rows[4].Parent != rows[3].ID {
				t.Fatalf("fork lost independent identity or workspace: %+v", rows)
			}
			if strings.Contains(cursor.State, "same question") || strings.Contains(cursor.State, "answer") {
				t.Fatal("cursor kept message text")
			}
			more, _, err := readExtraFixture(t, "factory", root, path, cursor)
			if err != nil || len(more) != 0 {
				t.Fatalf("incremental replayed %d rows: %v", len(more), err)
			}
		})
	}
}

func TestDroidCutAcrossSectionsAndLateAppend(t *testing.T) {
	root := t.TempDir()
	header := `{"type":"session_start","id":"fork","parent":"p","forkedAtMessageId":"hidden"}` + "\n"
	one := `{"type":"message","id":"a","message":{"role":"user","content":"first"}}` + "\n"
	padding := `{"type":"todo_state","text":"` + strings.Repeat("x", 1<<20) + `"}` + "\n"
	cut := `{"type":"message","id":"hidden","message":{"role":"user","visibility":"llm_only","content":"tool context"}}` + "\n"
	own := `{"type":"message","id":"b","message":{"role":"user","content":"first"}}` + "\n"
	body := header + one + padding + cut + own
	path := extraFixture(t, root, "fork.jsonl", body)
	snapshot := int64(len(body))
	boundary := int64(len(header + one))
	var rows []Record
	emit := func(r Record) error { rows = append(rows, r); return nil }
	first, err := parseDroid(t.Context(), path, root, Cursor{}, 1<<20, snapshot, emit)
	if err != nil || first.Offset != boundary || len(rows) != 1 || rows[0].OwnerSession != "p" {
		t.Fatalf("copied prefix across windows: %+v, %v", rows, err)
	}
	last, err := parseDroid(t.Context(), path, root, first, snapshot, snapshot, emit)
	if err != nil || last.Offset != snapshot || len(rows) != 2 || rows[1].OwnerSession != "" || rows[1].ID != "b" {
		t.Fatalf("hidden cut point: %+v, %v", rows, err)
	}
	// A partial last record must not turn the rest of the file into a copy.
	rows = nil
	partialEnd := int64(len(header+one+padding+cut) - 1)
	partial, err := parseDroid(t.Context(), path, root, Cursor{}, partialEnd, partialEnd, emit)
	if err != nil || len(rows) != 1 || rows[0].OwnerSession != "" {
		t.Fatalf("unverified cutoff: %+v, %v", rows, err)
	}
	if redo, err := droidRestart(t.Context(), path, root, partial.State, partial.Offset, partialEnd); err != nil || redo {
		t.Fatalf("uncommitted marker caused restart %t, %v", redo, err)
	}
	if redo, err := droidRestart(t.Context(), path, root, partial.State, partial.Offset, snapshot); err != nil || !redo {
		t.Fatalf("late marker did not restart %t, %v", redo, err)
	}
	if redo, err := droidRestart(t.Context(), path, root, last.State, last.Offset, snapshot); err != nil || redo {
		t.Fatalf("completed fork restarted %t, %v", redo, err)
	}
}

func TestDroidSessionAttribution(t *testing.T) {
	for _, tt := range []struct {
		name, fields, owner string
		subagent            bool
	}{
		{"called", `"callingSessionId":"caller","callingToolUseId":"tool","decompSessionType":"worker","decompMissionId":"other","parent":"another"`, "caller", true},
		{"worker", `"decompSessionType":"worker","decompMissionId":"mission","parent":"branch"`, "mission", true},
		{"unknown-worker-owner", `"decompSessionType":"worker"`, "", true},
		{"orchestrator", `"decompSessionType":"orchestrator","decompMissionId":"s"`, "", false},
		{"aside", `"parent":"p"`, "", false},
		{"self-link", `"parent":"s","forkedAtMessageId":"x"`, "", false},
		{"missing-parent", `"forkedAtMessageId":"x"`, "", false},
		{"missing-marker", `"parent":"p","forkedAtMessageId":"unknown"`, "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			header := fmt.Sprintf(`{"type":"session_start","title":"old","session":{"id":"s","sessionTitle":"Renamed session","lastCwd":"/work",%s}}`, tt.fields)
			body := header + "\n" + `{"type":"message","id":"x","message":{"role":"user","content":"request"}}` + "\n"
			path := extraFixture(t, root, "nested/a.jsonl", body)
			meta := metadataSet{}
			var got []Record
			_, err := parseExtra(meta.context(t.Context()), "factory", path, root, Cursor{}, int64(len(body)), func(r Record) error {
				got = append(got, r)
				return nil
			})
			if err != nil || len(got) != 1 || got[0].Session != "s" || got[0].CWD != "/work" ||
				got[0].OwnerSession != tt.owner || got[0].Subagent != tt.subagent || meta["s"].Title != "Renamed session" {
				t.Fatalf("bad header: %+v, %+v, %v", got, meta, err)
			}
			if tt.name == "called" && got[0].Parent != "tool" {
				t.Fatal("missing Task dispatch ID")
			}
		})
	}
}

func TestDroidContextAndAutomation(t *testing.T) {
	root := t.TempDir()
	var body strings.Builder
	body.WriteString(`{"type":"session_start","id":"s"}` + "\n")
	for _, attrs := range []string{
		`"systemNotice":true`, `"visibility":"llm_only"`, `"visibility":"user_only"`,
		`"isUserVisible":false`, `"hiddenFromUserViews":true`, `"hookEventName":"Stop"`,
		`"sessionRename":{"title":"hidden"}`, `"isCompactSummary":true`, `"isMeta":true`,
	} {
		fmt.Fprintf(&body, `{"type":"message","message":{"role":"user","content":"hidden",%s}}`+"\n", attrs)
	}
	body.WriteString(`{"type":"message","message":{"role":"assistant","systemNotice":true,"content":"hidden"}}
{"type":"message","message":{"role":"user","userMessageSource":"automation","content":"build report"}}
{"type":"message","message":{"role":"user","content":[{"type":"tool_result","text":"hidden"}]}}
{"type":"message","message":{"role":"assistant","content":"worker response"}}
{"type":"message","message":{"role":"user","userMessageSource":"desktop","content":[{"type":"text","text":"<system-reminder source='cli'>hidden</system-reminder>actual prompt"},{"type":"text","visibility":"llm_only","text":"hidden"}]}}
{"type":"message","message":{"role":"assistant","content":[{"type":"reasoning","text":"hidden"},{"type":"text","text":"reply"}]}}
{"type":"message","message":{"role":"user","content":"quoted <system-reminder>example</system-reminder> here"}}
{"type":"message","message":{"role":"user","content":"[image] [image] <system-reminder>tool inventory</system-reminder>question after image"}}
`)
	path := extraFixture(t, root, "test.jsonl", body.String())
	rows, _, err := readExtraFixture(t, "factory", root, path, Cursor{})
	if err != nil || len(rows) != 6 {
		t.Fatalf("messages %+v: %v", rows, err)
	}
	for i, want := range []string{"build report", "worker response", "actual prompt", "reply", "quoted <system-reminder>example</system-reminder> here", "question after image"} {
		if rows[i].Text != want || rows[i].Subagent != (i < 2) {
			t.Fatalf("wrong visible content or attribution: %+v", rows[i])
		}
	}
}

func TestDroidFailureKeepsCheckpoint(t *testing.T) {
	root := t.TempDir()
	body := `{"type":"session_start","id":"s"}
{"type":"message","id":"a","message":{"role":"user","content":"one"}}
`
	path := extraFixture(t, root, "a.jsonl", body)
	stop := errors.New("stop")
	cursor, err := parseDroid(t.Context(), path, root, Cursor{}, int64(len(body)), int64(len(body)), func(Record) error { return stop })
	if !errors.Is(err, stop) || cursor != (Cursor{}) {
		t.Fatal("failed emit advanced checkpoint")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := parseDroid(ctx, path, root, Cursor{}, int64(len(body)), int64(len(body)), nil); !errors.Is(err, context.Canceled) {
		t.Fatal("cancel ignored")
	}
	if _, err := parseDroid(t.Context(), path, t.TempDir(), Cursor{}, int64(len(body)), int64(len(body)), nil); !errors.Is(err, errGrant) {
		t.Fatal("out-of-root transcript was accepted")
	}
	if _, err := parseDroid(t.Context(), path, root, Cursor{}, int64(len(body)), int64(len(body))+1, nil); !errors.Is(err, errChanged) {
		t.Fatal("truncated snapshot was accepted")
	}
}
