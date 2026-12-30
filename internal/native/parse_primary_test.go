package native

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func primaryFixture(t *testing.T, file, host, body string, start Cursor) (Cursor, []Record) {
	t.Helper()
	data := []byte(body)
	if strings.HasSuffix(file, ".zst") {
		enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
		if err != nil {
			t.Fatal(err)
		}
		data = enc.EncodeAll(data, nil)
		enc.Close()
	}
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	var records []Record
	next, err := parsePrimary(context.Background(), host, file, start, int64(len(data)), func(r Record) error { records = append(records, r); return nil })
	if err != nil {
		t.Fatal(err)
	}
	return next, records
}

func TestPrimaryCodexBoundaries(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "rollout-session.jsonl")
	const first = `{"type":"session_meta","payload":{"session_id":"demo","cwd":"/workspace"}}
{"type":"response_item","ordinal":1,"payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>hidden</environment_context>"},{"type":"input_text","text":"继续"}]}}
`
	const more = `{"type":"event_msg","payload":{"type":"user_message","message":"继续"}}
{"type":"response_item","payload":{"type":"reasoning","summary":[{"text":"hidden"}]}}
{"type":"response_item","payload":{"type":"custom_tool_call","name":"apply_patch","input":"*** Begin Patch\n*** Add File: foo.go\n+hidden\n*** End Patch"}}
{"type":"response_item","payload":{"type":"function_call_output","output":"hidden"}}
{"type":"event_msg","timestamp":"2026-03-01T00:00:01.500Z","payload":{"type":"agent_message","message":"<pro-memory-context>hidden</pro-memory-context>done token=verysecretvalue"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done token=verysecretvalue"}]}}
{"type":"event_msg","payload":{"type":"user_message","message":"继续"}}
`
	next, rs := primaryFixture(t, path, "codex", first+more[:20], Cursor{})
	if next.Offset != int64(len(first)) || len(rs) != 1 || rs[0].Text != "继续" || rs[0].CWD != "/workspace" || rs[0].Session != "demo" {
		t.Fatalf("%+v %+v", next, rs)
	}
	end, tail := primaryFixture(t, path, "codex", first+more, next)
	got := append(rs, tail...)
	if len(got) != 3 || got[0].ID == got[2].ID || got[1].Text != "done token=[REDACTED]" || got[1].Timestamp != 1772323201 || len(got[1].ModifiedFiles) != 1 || filepath.Base(got[1].ModifiedFiles[0]) != "foo.go" {
		t.Fatalf("%+v", got)
	}
	if strings.Contains(end.State, "继续") || strings.Contains(end.State, "verysecretvalue") {
		t.Fatal("body leaked to cursor")
	}
	_, archived := primaryFixture(t, path+".zst", "codex", first+more, Cursor{})
	if !reflect.DeepEqual(got, archived) {
		t.Fatalf("archive changed results: %+v", archived)
	}
	_, repeat := primaryFixture(t, path, "codex", first+more, end)
	if len(repeat) != 0 {
		t.Fatal("replayed")
	}
}

func TestPrimaryClaudeRolesAndPrivacy(t *testing.T) {
	const data = `{"sessionId":"s","cwd":"/test","type":"user","uuid":"u1","timestamp":1700000000123,"message":{"content":"<system-reminder>hidden</system-reminder>do this"}}
{"sessionId":"s","type":"assistant","message":{"content":[{"type":"thinking","text":"hidden"},{"type":"tool_use","name":"Edit","input":{"file_path":"x.go","content":"hidden"}}]}}
{"sessionId":"s","type":"user","message":{"content":[{"type":"tool_result","content":"hidden"}]}}
{"sessionId":"s","type":"assistant","parentUuid":"u1","uuid":"a1","message":{"content":[{"type":"text","text":"fixed"}]}}
{"sessionId":"s","type":"user","isSidechain":true,"uuid":"sub","message":{"content":"subagent"}}
`
	cur, rs := primaryFixture(t, filepath.Join(t.TempDir(), "a.jsonl"), "claude", data, Cursor{})
	if len(rs) != 3 || rs[0].ID != "u1" || rs[0].Text != "do this" || rs[0].Timestamp != 1700000000 || rs[1].Parent != "u1" || rs[1].Text != "fixed" || len(rs[1].ModifiedFiles) != 1 || !rs[2].Subagent {
		t.Fatalf("%+v", rs)
	}
	raw, _ := json.Marshal(rs)
	if strings.Contains(string(raw)+cur.State, "hidden") {
		t.Fatal("tool or reasoning leaked")
	}
}

func TestPrimaryForkAndVolumes(t *testing.T) {
	const fork = `{"type":"session_meta","timestamp":"2026-01-01T00:00:00Z","payload":{"id":"child","forked_from_id":"parent","cwd":"/child"}}
{"type":"session_meta","payload":{"id":"parent","cwd":"/parent"}}
{"type":"response_item","timestamp":"2025-01-01T00:00:00Z","payload":{"type":"message","role":"user","content":"inherited"}}
{"type":"response_item","timestamp":"2026-01-02T00:00:00Z","payload":{"type":"message","role":"user","content":"new"}}
`
	path := filepath.Join(t.TempDir(), "fork.jsonl")
	_, rs := primaryFixture(t, path, "codex", fork, Cursor{})
	if len(rs) != 2 || rs[0].OwnerSession != "parent" || rs[1].Session != "child" || rs[1].CWD != "/child" || rs[1].OwnerSession != "" {
		t.Fatalf("%+v", rs)
	}
	missingTime := strings.Replace(fork, `"timestamp":"2025-01-01T00:00:00Z",`, "", 1)
	_, rs = primaryFixture(t, path, "codex", missingTime, Cursor{})
	if len(rs) != 2 || rs[0].OwnerSession != "parent" || rs[1].OwnerSession != "" {
		t.Fatalf("ambiguous fork prefix was treated as a new turn: %+v", rs)
	}
	const head = `{"type":"session_meta","ordinal":0,"payload":{"session_id":"a","cwd":"/test"}}
`
	const msg = `{"type":"response_item","ordinal":8,"payload":{"type":"message","role":"user","content":"again"}}
`
	_, a := primaryFixture(t, path, "codex", head+msg, Cursor{})
	_, b := primaryFixture(t, path+".zst", "codex", strings.Replace(head, "ordinal\":0", "ordinal\":7", 1)+msg, Cursor{})
	if len(a) != 1 || len(b) != 1 || a[0].ID != b[0].ID {
		t.Fatalf("volume identity mismatch %+v %+v", a, b)
	}
	fail := errors.New("emit failure")
	cur, err := parsePrimary(context.Background(), "codex", path, Cursor{}, int64(len(head+msg)), func(r Record) error { return fail })
	if !errors.Is(err, fail) || cur.Offset != 0 {
		t.Fatalf("bad rollback: %+v %v", cur, err)
	}
}

func TestPrimaryRotatedAndWorkerIdentity(t *testing.T) {
	const body = `{"type":"session_meta","payload":{"id":"child","session_id":"main","source":{"subagent":{"parent_thread_id":"main"}}}}
{"type":"event_msg","timestamp":"2026-01-01T00:00:00.001Z","payload":{"type":"user_message","message":"继续"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":"# Context from my IDE setup:\nignored\n## My request for Codex:\n继续"}}
`
	path := filepath.Join(t.TempDir(), "worker.jsonl")
	_, a := primaryFixture(t, path, "codex", body, Cursor{})
	_, b := primaryFixture(t, path, "codex", strings.Replace(body, ".001Z", ".002Z", 1), Cursor{})
	if len(a) != 1 || len(b) != 1 || !a[0].Subagent || a[0].Session != "child" || a[0].ID == b[0].ID {
		t.Fatalf("worker or rotation collision: %+v %+v", a, b)
	}
	dir := filepath.Join(t.TempDir(), "subagents")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	_, c := primaryFixture(t, filepath.Join(dir, "agent-a.jsonl"), "claude", `{"sessionId":"main","type":"user","message":{"content":"task"}}`+"\n", Cursor{})
	if len(c) != 1 || !c[0].Subagent {
		t.Fatalf("worker classified as main: %+v", c)
	}
}

func TestPrimaryInvalidAndOversizedBoundary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	const header = `{"type":"session_meta","payload":{"id":"main"}}` + "\n"
	first, _ := primaryFixture(t, path, "codex", header, Cursor{})
	body := header + `{"type":"response_item","payload":{"type":"function_call_output","output":"` + strings.Repeat("x", 128<<10) + `"}}` + "\r\n"
	end, rs := primaryFixture(t, path, "codex", body, first)
	if end.Offset != int64(len(body)) || len(rs) > 0 {
		t.Fatalf("large tool row: %+v %+v", end, rs)
	}
	for _, bad := range []struct {
		data  string
		start Cursor
	}{{body + "{secret\n", end}, {"{\"unknown\":true}\n", Cursor{}}} {
		if err := os.WriteFile(path, []byte(bad.data), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := parsePrimary(context.Background(), "codex", path, bad.start, int64(len(bad.data)), func(Record) error { t.Fatal("unexpected record"); return nil })
		if err == nil || strings.Contains(err.Error(), "secret") || got != bad.start {
			t.Fatalf("invalid input advanced cursor or leaked body: %+v %v", got, err)
		}
	}
}

func TestPrimarySnapshotAndCancellation(t *testing.T) {
	const header = `{"type":"session_meta","payload":{"id":"session"}}` + "\n"
	const data = header + `{"type":"event_msg","payload":{"type":"user_message","message":"one"}}` + "\n" + `{"type":"event_msg","payload":{"type":"user_message","message":"two"}}` + "\n"
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	head, err := parsePrimary(context.Background(), "codex", path, Cursor{}, int64(len(header)), func(r Record) error { t.Fatalf("read beyond snapshot: %+v", r); return nil })
	if err != nil || head.Offset != int64(len(header)) {
		t.Fatalf("snapshot: %+v %v", head, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	n := 0
	cur, err := parsePrimary(ctx, "codex", path, head, int64(len(data)), func(r Record) error { n++; cancel(); return nil })
	if !errors.Is(err, context.Canceled) || cur != head || n != 1 {
		t.Fatalf("cancellation advanced progress: %+v %v (%d)", cur, err, n)
	}
	_, records := primaryFixture(t, path, "codex", data, cur)
	if len(records) != 2 || records[0].Text != "one" || records[1].Text != "two" {
		t.Fatalf("failed to resume: %+v", records)
	}
}

func TestPrimaryVolumeRollbackBoundary(t *testing.T) {
	const session = "00000000-0000-0000-0000-000000000001"
	const second = "00000000-0000-0000-0000-000000000002"
	const third = "00000000-0000-0000-0000-000000000003"
	stem := filepath.Join(t.TempDir(), "rollout-2026-01-01T00-00-00-"+session)
	one, two, three := stem+".jsonl", stem+"_"+second+".jsonl.zst", stem+"_"+third+".jsonl"
	head := fmt.Sprintf(`{"type":"session_meta","ordinal":0,"payload":{"session_id":%q}}`+"\n", session)
	next := func(thread string, end, offset int) string {
		return fmt.Sprintf(`{"type":"session_meta","ordinal":%d,"payload":{"session_id":%q,"history_base":{"thread_id":%q,"end_byte_offset":%d,"end_ordinal_exclusive":%d}}}`+"\n", end, session, thread, offset, end)
	}
	msg := func(n int, text string) string {
		return fmt.Sprintf(`{"type":"response_item","ordinal":%d,"payload":{"type":"message","role":"user","content":%q}}`+"\n", n, text)
	}
	first := head + msg(1, "第一卷")
	middle := next(session, 2, len(first)) + msg(3, "second")
	tail := next(second, 4, len(middle)) + msg(5, "third")
	_, c := primaryFixture(t, three, "codex", tail, Cursor{})
	_, b := primaryFixture(t, two, "codex", middle+msg(4, "abandoned"), Cursor{})
	content := first + msg(2, "rolled back")
	end, a := primaryFixture(t, one, "codex", content, Cursor{})
	if len(a) != 1 || len(b) != 1 || len(c) != 1 || a[0].Text != "第一卷" || b[0].Text != "second" || c[0].Text != "third" || end.Offset != int64(len(content)) {
		t.Fatalf("wrong volume boundary: %+v %+v %+v", a, b, c)
	}
	volumes := make(primaryVolumes)
	var replay []Record
	for _, path := range []string{one, two, three} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		_, err = parsePrimaryWithVolumes(t.Context(), "codex", path, Cursor{}, info.Size(), func(r Record) error {
			replay = append(replay, r)
			return nil
		}, volumes)
		if err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(replay, []Record{a[0], b[0], c[0]}) {
		t.Fatalf("shared volume cache changed history: %+v", replay)
	}
	before, err := parsePrimary(t.Context(), "codex", one, Cursor{}, int64(len(head)+4), func(Record) error { t.Fatal("committed partial row"); return nil })
	if err != nil || before.Offset != int64(len(head)) {
		t.Fatalf("invalid checkpoint: %+v %v", before, err)
	}
	_, resumed := primaryFixture(t, one, "codex", content, before)
	if !reflect.DeepEqual(a, resumed) {
		t.Fatalf("resume changed identity: %+v", resumed)
	}
	_, more := primaryFixture(t, one, "codex", content+msg(3, "later abandoned"), end)
	if len(more) != 0 {
		t.Fatal("read beyond declared prefix after append")
	}
	if err := os.Remove(two); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{next(session, 2, len(first)-1), next(session, 3, len(first)), next(session, 2, len(first)+1)} {
		// Replace the synthetic sibling with a single invalid link.
		if err := os.WriteFile(stem+"_"+second+".jsonl", []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		cur, err := parsePrimary(t.Context(), "codex", one, Cursor{}, int64(len(content)), func(Record) error { return nil })
		if err == nil || cur.Offset != 0 {
			t.Fatalf("advanced past invalid volume metadata: %+v %v", cur, err)
		}
	}
}
