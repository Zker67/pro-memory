package native

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestKiroV3BatchReusesDispatchesWithinGrant(t *testing.T) {
	root := t.TempDir()
	const dir = "sessions/workspace/sess_parent"
	const body = `{"payload":{"type":"sub_agent_start","subSessionId":"first","prompt":"sensitive first prompt","explanation":"first title"}}
{"payload":{"type":"sub_agent_start","subSessionId":"second","prompt":"sensitive second prompt","explanation":"second title"}}
`
	path := cliFixture(t, root, dir+"/messages.jsonl", body)
	cliFixture(t, root, dir+"/session.json", `{"modelId":"example"}`)
	batch := &kiroBatch{root: root}
	ctx := context.WithValue(t.Context(), kiroBatchKey{}, batch)
	next, err := parseKiroV3(ctx, "kiro", path, root, Cursor{}, int64(len(body)), func(Record) error { return nil })
	if err != nil || next.State == "" || strings.Contains(next.State, "sensitive") || strings.Contains(next.State, "first") || strings.Contains(next.State, "example") {
		t.Fatalf("checkpoint retained dispatch contents: %q %v", next.State, err)
	}
	check := func(ctx context.Context, b *kiroBatch) {
		t.Helper()
		start := b.index
		for _, id := range []string{"first", "second", "missing", "first"} {
			src := kiroV3Source{dir: filepath.Dir(path), session: id, owner: "sess_parent"}
			prompt, title, err := src.dispatch(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			if start == nil {
				start = b.index
			}
			if start == nil || b.index != start {
				t.Fatal("rescanned parent for a sibling")
			}
			if id == "missing" {
				if prompt.Text != "" || title != "" {
					t.Fatal("borrowed a different task")
				}
			} else if prompt.Text != "sensitive "+id+" prompt" || title != id+" title" {
				t.Fatalf("task %q %+v", id, prompt)
			}
		}
	}
	check(ctx, batch)
	// A group of notifications may contain children but no parent.
	onlyChildren := &kiroBatch{root: root}
	check(context.WithValue(t.Context(), kiroBatchKey{}, onlyChildren), onlyChildren)
	other := t.TempDir()
	otherPath := cliFixture(t, other, dir+"/messages.jsonl", strings.ReplaceAll(body, "sensitive", "unrelated"))
	cliFixture(t, other, dir+"/session.json", "{}")
	src := kiroV3Source{dir: filepath.Dir(otherPath), session: "first", owner: "sess_parent"}
	prompt, _, err := src.dispatch(ctx, other)
	if err != nil || prompt.Text != "unrelated first prompt" {
		t.Fatalf("grant isolation %+v %v", prompt, err)
	}
	if _, _, err := src.dispatch(ctx, root); err == nil {
		t.Fatal("used a dispatch beyond the grant")
	}
}
