package native

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func extraFixture(t *testing.T, root, rel, body string) string {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func readExtraFixture(t *testing.T, host, root, path string, start Cursor) ([]Record, Cursor, error) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	var got []Record
	end, err := parseExtra(context.Background(), host, path, root, start, info.Size(), func(r Record) error { got = append(got, r); return nil })
	return got, end, err
}

func TestExtraGeminiSnapshots(t *testing.T) {
	root := t.TempDir()
	project := t.TempDir()
	registry, _ := json.Marshal(map[string]any{"projects": map[string]string{project: "slug"}})
	extraFixture(t, root, "projects.json", string(registry))
	msgs := `[{"id":"1","type":"user","content":[{"text":"hi"},{"text":"private","thought":true}]},{"id":"2","type":"gemini","content":"reply"}]`
	for name, body := range map[string]string{
		"session-test.jsonl": `{"sessionId":"s"}
{"$set":{"messages":[{"type":"user","content":"old"}]}}
{"$set":{"messages":` + msgs + `}}
{"$set":`,
		"session-test.json": `{"sessionId":"s","messages":` + msgs + "}",
	} {
		path := extraFixture(t, root, "tmp/slug/chats/"+name, body)
		got, end, err := readExtraFixture(t, "gemini", root, path, Cursor{})
		if err != nil || end.Offset != 0 || len(got) != 2 || got[0].CWD != project || got[0].Text != "hi" || got[1].Role != "assistant" || got[1].Text != "reply" || got[1].Parent != "1" || got[1].Session != "s" {
			t.Fatalf("%s: %+v, %v", name, got, err)
		}
		got, _, err = readExtraFixture(t, "gemini", filepath.Dir(path), path, Cursor{})
		if err != nil || len(got) != 2 || got[0].CWD != "" {
			t.Fatalf("metadata outside root: %+v, %v", got, err)
		}
	}
}

func TestExtraCursorIncrement(t *testing.T) {
	root := t.TempDir()
	name := "agent-transcripts/s/s.jsonl"
	body := `{"role":"user","message":{"content":[{"type":"text","text":"context<user_query>real request</user_query>"}]}}
`
	tail := `{"role":"assistant","message":{"content":[{"type":"tool_result","text":"hidden"},{"type":"text","text":"reply"}]}}`
	path := extraFixture(t, root, name, body+tail)
	got, start, err := readExtraFixture(t, "cursor", root, path, Cursor{})
	if err != nil || len(got) != 1 || got[0].Text != "real request" || got[0].Session != "s" || start.Offset != int64(len(body)) || strings.Contains(start.State, "real request") {
		t.Fatalf("unexpected %v, %+v, %+v", err, start, got)
	}
	extraFixture(t, root, name, body+tail+"\n")
	after, end, err := readExtraFixture(t, "cursor", root, path, start)
	if err != nil || len(after) != 1 || after[0].Text != "reply" || after[0].Parent != got[0].ID {
		t.Fatalf("append: %+v, %v", after, err)
	}
	again, _, err := readExtraFixture(t, "cursor", root, path, end)
	if err != nil || len(again) != 0 {
		t.Fatalf("no-op: %+v %v", again, err)
	}
	extraFixture(t, root, name, body+tail+"\ninvalid\n")
	_, retry, err := readExtraFixture(t, "cursor", root, path, end)
	if err == nil || retry != end {
		t.Fatalf("corrupt row advanced cursor: %+v %v", retry, err)
	}
}

func TestExtraDroidAndAntigravity(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct{ host, name, data string }{
		{"factory", "nested/test.jsonl", `{"type":"session_start","id":"sid","cwd":"/work"}
{"type":"message","id":"u","timestamp":"2025-11-14T13:43:21.387Z","message":{"role":"user","content":[{"type":"text","text":"hi"}]}}
{"type":"message","message":{"role":"user","content":[{"type":"tool_result","text":"hidden"}]}}
{"type":"message","id":"a","message":{"role":"assistant","content":"answer"}}
`},
		{"antigravity", "brain/sid/.system_generated/logs/transcript.jsonl", `{"type":"SYSTEM_MESSAGE","source":"SYSTEM_SDK","workspacePaths":["/work"]}
{"type":"USER_INPUT","step_index":0,"created_at":"2025-11-14T13:43:21Z","source":"USER_EXPLICIT","content":"<USER_REQUEST>hi</USER_REQUEST>metadata"}
{"type":"USER_INPUT","step_index":1,"source":"SYSTEM_SDK","content":"private"}
{"type":"PLANNER_RESPONSE","step_index":2,"source":"MODEL","thinking":"private","content":"answer"}
`},
	} {
		path := extraFixture(t, root, tc.name, tc.data)
		got, _, err := readExtraFixture(t, tc.host, root, path, Cursor{})
		if err != nil || len(got) != 2 || got[0].Timestamp == 0 || got[0].Text != "hi" || got[0].Role != "user" || got[1].Text != "answer" || got[1].Role != "assistant" || got[1].CWD != "/work" || got[1].Session != "sid" || got[1].Parent != got[0].ID {
			t.Fatalf("%s: %+v, %v", tc.host, got, err)
		}
	}
}

func TestExtraCursorSQLite(t *testing.T) {
	root := t.TempDir()
	extraFixture(t, root, "workspaceStorage/ws/workspace.json", `{"folder":"file:///some%20project"}`)
	dir := filepath.Join(root, "globalStorage")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "state.vscdb")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`PRAGMA journal_mode=WAL;
CREATE TABLE cursorDiskKV(key TEXT PRIMARY KEY,value TEXT);
CREATE TABLE composerHeaders(composerId TEXT PRIMARY KEY,workspaceId TEXT);
INSERT INTO composerHeaders VALUES('c','ws');
INSERT INTO cursorDiskKV VALUES('composerData:c','{"fullConversationHeadersOnly":[{"type":1,"bubbleId":"b"}]}'),('bubbleId:c:b','{"text":"hello"}');`)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := readExtraFixture(t, "cursor", root, path, Cursor{})
	if err != nil || len(got) != 1 || got[0].Session != "c" || got[0].ID != "b" || got[0].Role != "user" || got[0].Text != "hello" || got[0].CWD != filepath.FromSlash("/some project") {
		t.Fatalf("%+v, %v", got, err)
	}
	_, err = db.Exec(`UPDATE cursorDiskKV SET value='{"headerLog":{"count":2,"chunkCount":1}}' WHERE key='composerData:c';
INSERT INTO cursorDiskKV VALUES('composerConvHeaders:c:000000','[{"type":1,"bubbleId":"b"},{"type":2,"bubbleId":"a"}]');`)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = readExtraFixture(t, "cursor", root, path, Cursor{})
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing bubble unexpectedly accepted: %v", err)
	}
	_, err = db.Exec(`INSERT INTO cursorDiskKV VALUES('bubbleId:c:a','{"text":"world"}')`)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err = readExtraFixture(t, "cursor", root, path, Cursor{})
	if err != nil || len(got) != 2 || got[1].Parent != "b" || got[1].Text != "world" || got[1].Role != "assistant" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestExtraGeminiJournal(t *testing.T) {
	root := t.TempDir()
	path := extraFixture(t, root, "tmp/slug/chats/session-test.jsonl", `{"sessionId":"s"}
{"id":"a","type":"gemini","content":"part"}
{"id":"u","type":"user","content":"hello"}
{"id":"removed","type":"user","content":"deleted"}
{"id":"old","type":"user","content":"deleted"}
{"$rewindTo":"old"}
{"$patch":{"id":"a","content":"final"}}
{"$patch":{"updates":[{"id":"u","content":"new"}],"orderIds":["u","a"],"removeIds":["removed"]}}
{"$set":{"lastUpdated":"2025-01-01T00:00:00Z"}}
`)
	got, _, err := readExtraFixture(t, "gemini", root, path, Cursor{})
	if err != nil || len(got) != 2 || got[0].Session != "s" || got[0].Text != "new" || got[1].Parent != "u" || got[1].Text != "final" {
		t.Fatalf("unexpected journal result: %+v, %v", got, err)
	}
}

func TestExtraAntigravityHiddenAndReusedStep(t *testing.T) {
	root := t.TempDir()
	path := extraFixture(t, root, "sid/transcript_full.jsonl", `{"type":"SYSTEM_MESSAGE","source":"SYSTEM_SDK","content":"Workspace Path: /work"}
{"type":"USER_INPUT","source":"USER_EXPLICIT","step_index":2,"created_at":"2025-11-14T13:43:21Z","content":"<ADDITIONAL_METADATA>private</ADDITIONAL_METADATA>hello<HOOK_OUTPUT>private</HOOK_OUTPUT>"}
{"type":"USER_INPUT","source":"USER_EXPLICIT","step_index":2,"created_at":"2025-11-14T13:44:21Z","content":"hello"}
`)
	got, _, err := readExtraFixture(t, "antigravity", root, path, Cursor{})
	if err != nil || len(got) != 2 || got[0].Text != "hello" || got[0].CWD != "/work" || got[0].ID == got[1].ID {
		t.Fatalf("reused step: %+v %v", got, err)
	}
}

func TestExtraUnsupportedAndCanceled(t *testing.T) {
	root := t.TempDir()
	for host, rel := range map[string]string{"factory": "bad.jsonl", "cursor": "agent-transcripts/bad.jsonl", "gemini": "session-foo.jsonl", "antigravity": "s/transcript.jsonl"} {
		path := extraFixture(t, root, rel, "{}\n")
		_, _, err := readExtraFixture(t, host, root, path, Cursor{})
		if !errors.Is(err, errExtraFormat) {
			t.Fatalf("%s: %v", host, err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := parseExtra(ctx, host, path, root, Cursor{}, 3, nil); !errors.Is(err, context.Canceled) {
			t.Fatalf("%s: %v", host, err)
		}
	}
}

func TestExtraCursorLegacyWorkspace(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "state.vscdb")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec("CREATE TABLE ItemTable(key TEXT PRIMARY KEY,value TEXT)")
	if err != nil {
		t.Fatal(err)
	}
	const body = `{"tabs":[{"tabId":"t","bubbles":[
 {"id":"u","type":"user","richText":"{\"root\":{\"children\":[{\"type\":\"paragraph\",\"children\":[{\"type\":\"text\",\"text\":\"question\"},{\"type\":\"attachment\",\"text\":\"private\"}]}]}}"},
 {"id":"a","type":"ai","rawText":"response","thinking":"private"}]}]}`
	_, err = db.Exec("INSERT INTO ItemTable VALUES(?,?)", "workbench.panel.aichat.view.aichat.chatdata", body)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := readExtraFixture(t, "cursor", root, path, Cursor{})
	if err != nil || len(got) != 2 || got[0].Text != "question" || got[0].Session != "t" || got[1].Text != "response" || got[1].Parent != "u" {
		t.Fatalf("workspace: %+v %v", got, err)
	}
}

func TestExtraGeminiToolPath(t *testing.T) {
	root := t.TempDir()
	path := extraFixture(t, root, "session-v1.jsonl", `{"sessionId":"s","cwd":"/work"}
{"id":"a","type":"gemini","toolCalls":[{"name":"write_file","args":{"file_path":"test.go","content":"private"}}]}
{"id":"b","type":"gemini","content":"done"}
`)
	got, _, err := readExtraFixture(t, "gemini", root, path, Cursor{})
	if err != nil || len(got) != 1 || len(got[0].ModifiedFiles) != 1 || got[0].ModifiedFiles[0] != filepath.Join("/work", "test.go") || got[0].Text != "done" {
		t.Fatalf("tool output escaped: %+v %v", got, err)
	}
}

func TestExtraStableSnapshotsAndAuthorizedProject(t *testing.T) {
	root, project := t.TempDir(), t.TempDir()
	extraFixture(t, root, "slug/.project_root", project+"\r\n")
	var prior string
	for _, body := range []string{"partial", "complete"} {
		path := extraFixture(t, root, "slug/chats/session-v1.json", fmt.Sprintf(`{"sessionId":"s","messages":[{"type":"gemini","content":%q}]}`, body))
		got, _, err := readExtraFixture(t, "gemini", root, path, Cursor{})
		if err != nil || len(got) != 1 || got[0].Text != body || got[0].CWD != project || got[0].ID == "" || prior != "" && got[0].ID != prior {
			t.Fatalf("mutable Gemini snapshot: %+v %v", got, err)
		}
		prior = got[0].ID
		got, _, err = readExtraFixture(t, "gemini", filepath.Dir(path), path, Cursor{})
		if err != nil || len(got) != 1 || got[0].CWD != "" {
			t.Fatalf("project marker escaped grant: %+v %v", got, err)
		}
	}
	prior = ""
	for _, body := range []string{"partial", "complete"} {
		chat := map[string]any{"bubbles": []any{map[string]any{"role": "assistant", "text": body}}}
		var got Record
		err := cursorEmit(context.Background(), nil, "s", "", chat, func(r Record) error { got = r; return nil })
		if err != nil || got.Text != body || got.ID == "" || prior != "" && got.ID != prior {
			t.Fatalf("mutable Cursor snapshot: %+v %v", got, err)
		}
		prior = got.ID
	}
}

func TestExtraAntigravityMatchingStep(t *testing.T) {
	root := t.TempDir()
	partial := `{"type":"SYSTEM_MESSAGE","source":"SYSTEM_SDK"}
{"type":"USER_INPUT","source":"USER_EXPLICIT","step_index":1,"created_at":100,"content":"<USER_REQUEST><truncated 123></USER_REQUEST>"}
{"type":"PLANNER_RESPONSE","source":"MODEL","step_index":2,"created_at":101,"content":"<truncated 3>"}
`
	path := extraFixture(t, root, "s/transcript.jsonl", partial)
	full := strings.ReplaceAll(strings.ReplaceAll(partial, "<truncated 123>", "ask"), "<truncated 3>", "ok")
	extraFixture(t, root, "s/transcript_full.jsonl", full)
	got, _, err := readExtraFixture(t, "antigravity", root, path, Cursor{})
	if err != nil || len(got) != 2 || got[0].Text != "ask" || got[1].Text != "ok" {
		t.Fatalf("did not recover mirrored turns: %+v %v", got, err)
	}
	extraFixture(t, root, "s/transcript_full.jsonl", strings.ReplaceAll(full, `"step_index":1`, `"step_index":4`))
	got, _, err = readExtraFixture(t, "antigravity", root, path, Cursor{})
	if err != nil || len(got) != 2 || got[0].Text == "ask" || got[1].Text != "ok" {
		t.Fatalf("unrelated mirror step: %+v %v", got, err)
	}
}

func TestExtraCursorArchivedBatchAndExpiry(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "state.vscdb")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE cursorDiskKV(key TEXT PRIMARY KEY,value TEXT)"); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var headers []map[string]any
	for i := 68; i >= 0; i-- {
		id := fmt.Sprint(i)
		headers = append(headers, map[string]any{"bubbleId": id, "type": 2})
		if _, err := tx.Exec("INSERT INTO cursorDiskKV VALUES(?,?)", "bubbleId:c:"+id, fmt.Sprintf(`{"text":"body-%d"}`, i)); err != nil {
			t.Fatal(err)
		}
	}
	chat, _ := json.Marshal(map[string]any{"fullConversationHeadersOnly": headers, "lastUpdatedAt": 100})
	if _, err := tx.Exec("INSERT INTO cursorDiskKV VALUES('composerData:c',?)", chat); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	got, start, err := readExtraFixture(t, "cursor", root, path, Cursor{})
	if err != nil || len(got) != 69 || strings.Contains(start.State, "body-") {
		t.Fatalf("unexpected initial snapshot %d %v", len(got), err)
	}
	for i, r := range got {
		if r.Text != fmt.Sprintf("body-%d", 68-i) {
			t.Fatalf("wrong header order at %d", i)
		}
	}
	if _, err := db.Exec("INSERT INTO cursorDiskKV VALUES('unrelated','another UI setting')"); err != nil {
		t.Fatal(err)
	}
	got, next, err := readExtraFixture(t, "cursor", root, path, start)
	if err != nil || len(got) != 0 || cursorRecheckDue("cursor", path, next.State, time.Now().Unix()) || !cursorRecheckDue("cursor", path, next.State, time.Now().Unix()+cursorReviewSeconds+1) {
		t.Fatalf("archived conversation replay: %d %v", len(got), err)
	}
	if _, err := db.Exec(`UPDATE cursorDiskKV SET value='{"text":"corrected"}' WHERE key='bubbleId:c:68'`); err != nil {
		t.Fatal(err)
	}
	var snapshot cursorSnapshot
	if err := json.Unmarshal([]byte(next.State), &snapshot); err != nil {
		t.Fatal(err)
	}
	snapshot.Checked -= cursorReviewSeconds + 1
	state, _ := json.Marshal(snapshot)
	got, _, err = readExtraFixture(t, "cursor", root, path, Cursor{State: string(state)})
	if err != nil || len(got) != 69 || got[0].Text != "corrected" {
		t.Fatalf("expired snapshot did not repair bubble: %d %v", len(got), err)
	}
}

func TestExtraCursorClosedWALIsUnchanged(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "state.vscdb")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`PRAGMA journal_mode=WAL;
CREATE TABLE cursorDiskKV(key TEXT PRIMARY KEY,value TEXT);
INSERT INTO cursorDiskKV VALUES('composerData:s','{"conversation":[{"type":1,"text":"hello"}]}')`)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	assertNoSidecars := func() {
		t.Helper()
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			if _, err := os.Lstat(path + suffix); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected sidecar %s", suffix)
			}
		}
	}
	assertNoSidecars()
	got, _, err := readExtraFixture(t, "cursor", root, path, Cursor{})
	if err != nil || len(got) != 1 || got[0].Text != "hello" {
		t.Fatalf("closed WAL read: %+v %v", got, err)
	}
	assertNoSidecars()
	extraFixture(t, root, "state.vscdb-wal", "partial")
	if _, _, err := readExtraFixture(t, "cursor", root, path, Cursor{}); err == nil {
		t.Fatal("incomplete WAL silently ignored")
	}
	if _, err := os.Lstat(path + "-shm"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created missing shared memory file")
	}
}

func TestExtraCursorTerminalTurns(t *testing.T) {
	root := t.TempDir()
	const name = "agent-transcripts/s/s.jsonl"
	const ended = `{"type":"turn_ended","status":"failed","error":"private"}
{"type":"turn_ended","status":"cancelled"}
`
	path := extraFixture(t, root, name, ended)
	got, start, err := readExtraFixture(t, "cursor", root, path, Cursor{})
	if err != nil || len(got) != 0 || start.Offset != int64(len(ended)) || strings.Contains(start.State, "private") {
		t.Fatalf("terminal events %+v %v", got, err)
	}
	extraFixture(t, root, name, ended+`{"role":"user","message":{"content":[{"type":"text","text":"retry"}]}}
`+ended)
	got, _, err = readExtraFixture(t, "cursor", root, path, start)
	if err != nil || len(got) != 1 || got[0].Text != "retry" {
		t.Fatalf("next visible turn %+v %v", got, err)
	}
}

func TestExtraAntigravityBlockReplay(t *testing.T) {
	root := t.TempDir()
	const name = "s/transcript.jsonl"
	const block = `{"type":"PLANNER_RESPONSE","source":"MODEL","step_index":1,"created_at":100,"content":"one"}
{"type":"SYSTEM_MESSAGE","source":"SYSTEM_SDK","step_index":2,"created_at":100}
{"type":"SYSTEM_MESSAGE","source":"SYSTEM_SDK","step_index":3,"created_at":100}
{"type":"SYSTEM_MESSAGE","source":"SYSTEM_SDK","step_index":4,"created_at":100}
{"type":"PLANNER_RESPONSE","source":"MODEL","step_index":5,"created_at":100,"content":"two"}
`
	const tail = `{"type":"PLANNER_RESPONSE","source":"MODEL","step_index":6,"created_at":100,"content":"two"}
`
	path := extraFixture(t, root, name, block)
	first, start, err := readExtraFixture(t, "antigravity", root, path, Cursor{})
	if err != nil || len(first) != 2 {
		t.Fatalf("original turns %+v %v", first, err)
	}
	extraFixture(t, root, name, block+block+tail)
	next, _, err := readExtraFixture(t, "antigravity", root, path, start)
	if err != nil || len(next) != 1 || next[0].Parent != first[1].ID || next[0].Text != "two" || next[0].ID == first[1].ID {
		t.Fatalf("incremental replay %+v %v", next, err)
	}
	all, _, err := readExtraFixture(t, "antigravity", root, path, Cursor{})
	if err != nil || len(all) != 3 || all[0].ID != first[0].ID || all[1].ID != first[1].ID || all[2].ID != next[0].ID {
		t.Fatalf("full replay %+v %v", all, err)
	}
	var stats auditExtraStats
	want, err := auditExtraWant("antigravity", path, &stats)
	if err != nil || len(want) != 5 {
		t.Fatalf("physical rows %d %v", len(want), err)
	}
	stats.check(want, func(emit func(Record) error) error {
		for _, r := range all {
			if err := emit(r); err != nil {
				return err
			}
		}
		return nil
	})
	if stats.SourceReplays != 2 || stats.Answers != 3 || stats.DuplicateIDs+stats.CountErrors+stats.OrderErrors+stats.TextErrors != 0 {
		t.Fatalf("oracle %+v", stats)
	}
}

func TestExtraMutablePositionReuse(t *testing.T) {
	for _, host := range []string{"cursor", "gemini"} {
		read := func(created, origin, body string) string {
			t.Helper()
			msg := map[string]any{"type": "assistant", "content": body, "parentId": origin, "timestamp": created}
			if host == "gemini" {
				g := geminiHistory{messages: make(map[string]Record)}
				if err := g.put(msg); err != nil {
					t.Fatal(err)
				}
				return g.order[0]
			}
			var id string
			err := cursorEmit(context.Background(), nil, "s", "", map[string]any{"conversation": []any{msg}}, func(r Record) error { id = r.ID; return nil })
			if err != nil {
				t.Fatal(err)
			}
			return id
		}
		const ts = "2025-01-01T00:00:01.102Z"
		id := read(ts, "u", "first")
		if id == "" || id != read(ts, "u", "extended") || id == read(ts, "v", "first") || id == read("2025-01-01T00:00:01.103Z", "u", "first") {
			t.Fatalf("%s ambiguous mutable position", host)
		}
	}
}
