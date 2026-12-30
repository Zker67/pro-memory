package native

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestKiroV3IdentityAndSegments(t *testing.T) {
	root := t.TempDir()
	dir := "sessions/workspace/cli_migrated_4"
	side := cliFixture(t, root, dir+"/session.json", `{"id":"ignored","title":"New Session","workspacePaths":[],"rootPaths":["/test/project"],"modelId":"model-a"}`)
	const first = `{"id":"meta","payload":{"type":"agent_note","content":"private"}}
{"id":"u","timestamp":"2026-01-01T00:00:00.100Z","payload":{"type":"user","content":[{"kind":"text","data":"question"},{"kind":"thinking","text":"ignore"},{"type":"image","text":"ignore"}]}}
{"id":"thought","payload":{"type":"assistant","operationType":"Reasoning","content":"private"}}
{"id":"start","timestamp":"2026-01-01T00:00:01Z","payload":{"type":"assistant","operationType":"Say","content":"first"}}
`
	const more = `{"id":"more","payload":{"type":"assistant","operationType":"Say","content":"second"}}
{"id":"call","payload":{"type":"tool_call","args":"private"}}
{"id":"result","payload":{"type":"tool_result","content":"private"}}
{"id":"tail","payload":{"type":"assistant","operationType":"Say","content":"final"}}
{"id":"summary","payload":{"type":"assistant","operationType":"Summary","content":"private"}}
{"timestamp":"2026-01-01T00:00:03.123Z","payload":{"type":"user","content":"yes"}}
{"timestamp":"2026-01-01T00:00:03.124Z","payload":{"type":"user","content":"yes"}}`
	path := cliFixture(t, root, dir+"/messages.jsonl", first+more)
	if !matchKiroV3("kiro", path) || !reflect.DeepEqual(kiroV3MetadataPaths(root, path), []string{side}) {
		t.Fatal("missing eligible Kiro session")
	}
	backfill := metadataSet{}
	if err := backfillKiroV3(backfill.context(t.Context()), root, path); err != nil || backfill["cli_migrated_4"].Model != "model-a" {
		t.Fatalf("metadata recovery: %+v %v", backfill, err)
	}
	read := func(body string) []Record {
		t.Helper()
		metadata := metadataSet{}
		var rows []Record
		next, err := parseKiroV3(metadata.context(t.Context()), "kiro", path, root, Cursor{}, int64(len(body)), func(r Record) error { rows = append(rows, r); return nil })
		if err != nil || next != (Cursor{}) {
			t.Fatalf("read %+v %v", next, err)
		}
		m := metadata["cli_migrated_4"]
		if m.Title != "" || m.Model != "model-a" {
			t.Fatalf("metadata %+v", m)
		}
		return rows
	}
	before, rows := read(first), read(first+more)
	if len(before) != 2 || len(rows) != 5 || before[1].ID != rows[1].ID || before[1].Text != "first" ||
		rows[0].ID != "v3:u" || rows[0].Timestamp != 1767225600 || rows[0].Text != "question" ||
		rows[1].ID != "v3:start" || rows[1].Text != "first\n\nsecond" || rows[1].Parent != "v3:u" ||
		rows[2].ID != "v3:tail" || rows[2].Text != "final" || rows[2].Parent != "v3:start" ||
		rows[3].ID == rows[4].ID || rows[3].ID == "" || rows[3].Text != "yes" {
		t.Fatalf("segments %+v %+v", before, rows)
	}
	for _, r := range rows {
		if r.Session != "cli_migrated_4" || r.CWD != "/test/project" || r.Subagent || r.OwnerSession != "" {
			t.Fatalf("ownership %+v", r)
		}
	}
}

func TestKiroV3GuardAndPartialWrites(t *testing.T) {
	root := t.TempDir()
	const dir = "sessions/ws/sess_1"
	for _, rel := range []string{"sessions/cli/messages.jsonl", dir + "/tool-outputs/messages.jsonl", dir + "/snapshots/messages.jsonl", dir + "/sub-executions/id.a.jsonl", dir + "/session.json", dir + "/sub-executions/.hidden.jsonl"} {
		if matchKiroV3("kiro", filepath.Join(root, rel)) {
			t.Fatalf("accepted unrelated transcript %q", rel)
		}
	}
	const body = `{"id":"u","payload":{"type":"user","content":"question"}}` + "\n" + `{"payload":`
	path := cliFixture(t, root, dir+"/messages.jsonl", body)
	src, ok := kiroV3Location(path)
	if !ok {
		t.Fatal("missing v3 source")
	}
	if _, err := src.sidecar(root); err == nil || errors.Is(err, errGrant) {
		t.Fatal("migration with missing sidecar")
	}
	cliFixture(t, root, dir+"/session.json", `{"title":`)
	if _, err := src.sidecar(root); err == nil {
		t.Fatal("migration with invalid sidecar")
	}
	cliFixture(t, root, dir+"/session.json", "{}")
	mustNotEmit := func(Record) error { t.Fatal("published partial snapshot"); return nil }
	if _, err := parseKiroV3(t.Context(), "kiro", path, root, Cursor{}, int64(len(body)), mustNotEmit); err == nil {
		t.Fatal("partial snapshot")
	}
	const sub = `{"id":"a","payload":{"type":"assistant","operationType":"Say","content":"answer"}}`
	child := cliFixture(t, root, dir+"/sub-executions/agent_1.jsonl", sub)
	if got := kiroV3MetadataPaths(filepath.Dir(child), child); len(got) != 0 {
		t.Fatalf("escaped root: %v", got)
	}
	if _, err := parseKiroV3(t.Context(), "kiro", child, filepath.Dir(child), Cursor{}, int64(len(sub)), mustNotEmit); !errors.Is(err, errGrant) {
		t.Fatalf("ungranted parent: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	meta := metadataSet{}
	var rows []Record
	_, err := parseKiroV3(meta.context(t.Context()), "kiro", child, root, Cursor{}, int64(len(sub)), func(r Record) error { rows = append(rows, r); return nil })
	if err != nil || len(rows) != 1 || rows[0].Text != "answer" || rows[0].Session != "agent_1" || !rows[0].Subagent || rows[0].OwnerSession != "sess_1" {
		t.Fatalf("orphaned subagent %+v %v", rows, err)
	}
}
