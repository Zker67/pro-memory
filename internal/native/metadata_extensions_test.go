package native

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtensionMetadataHermesScopedHeaders(t *testing.T) {
	db, path := dbFixture(t, "state.db", `
		CREATE TABLE sessions(id TEXT PRIMARY KEY,hidden INT,title TEXT,model TEXT,source TEXT,git_branch TEXT,
			input_tokens INTEGER, output_tokens INTEGER, cache_read_tokens INTEGER, cache_write_tokens INTEGER, reasoning_tokens INTEGER);
		INSERT INTO sessions VALUES ('shared',0,'Project plan','model-a','cli','feature',10,5,3,2,1),
			('private',1,'Hidden','unrelated','cli','other',1,2,3,4,5);
		CREATE TABLE messages(id INTEGER PRIMARY KEY,session_id TEXT,role TEXT,content TEXT,timestamp REAL);
		INSERT INTO messages VALUES (1,'shared','user','Question',123),(2,'private','user','Hidden',124);`)
	root := filepath.Dir(filepath.Dir(path))
	ctx := t.Context()
	live := metadataSet{}
	var emitted []Record
	_, err := parseDBSource(live.context(ctx), "hermes", path, root, Cursor{}, 0, func(r Record) error {
		emitted = append(emitted, r)
		return nil
	})
	if err != nil || len(emitted) != 1 || !strings.HasSuffix(emitted[0].Session, ":shared") {
		t.Fatalf("profile separation: %+v, %v", emitted, err)
	}
	want := SessionMetadata{Session: emitted[0].Session, Title: "Project plan", Model: "model-a", Source: "cli", GitBranch: "feature", Tokens: 21}
	if len(live) != 1 || live[want.Session] != want {
		t.Fatalf("visible session metadata: %+v", live)
	}
	// A checkpoint upgrade projects headers only. Message history may be unavailable.
	if _, err := db.Exec("DROP TABLE messages"); err != nil {
		t.Fatal(err)
	}
	old := metadataSet{}
	if err := backfillExtensionMetadata(old.context(ctx), "hermes", root, path); err != nil || len(old) != 1 || old[want.Session] != want {
		t.Fatalf("header-only recovery: %+v, %v", old, err)
	}
	if err := backfillExtensionMetadata(old.context(ctx), "hermes", t.TempDir(), path); !errors.Is(err, errGrant) {
		t.Fatalf("cross-grant recovery: %v", err)
	}
}

func TestExtensionMetadataOpenCodeFamily(t *testing.T) {
	for _, tc := range []struct{ host, name string }{{"opencode", "opencode.db"}, {"kilo", "kilo.db"}, {"mimo", "mimocode.db"}} {
		t.Run(tc.host, func(t *testing.T) {
			db, path := dbFixture(t, tc.name, openCodeFixture+`
				ALTER TABLE session ADD COLUMN title TEXT;
				ALTER TABLE session ADD COLUMN model TEXT;
				ALTER TABLE session ADD COLUMN tokens_input INTEGER;
				ALTER TABLE session ADD COLUMN tokens_output INTEGER;
				ALTER TABLE session ADD COLUMN tokens_reasoning INTEGER;
				UPDATE session SET title='Roadmap',model='{"id":"configured"}', tokens_input=30,tokens_output=5,tokens_reasoning=2 WHERE id='b';
				UPDATE message SET data='{"role":"assistant","parentID":"b1","modelID":"actual"}' WHERE id='b2';`)
			root := filepath.Dir(path)
			parse := parseDBSource
			if tc.host == "mimo" {
				parse = parseVendorSource
			}
			live := metadataSet{}
			emitted := 0
			next, err := parse(live.context(t.Context()), tc.host, path, root, Cursor{}, 0, func(r Record) error { emitted++; return nil })
			want := SessionMetadata{Session: "b", Title: "Roadmap", Model: "actual", Tokens: 37}
			if tc.host == "opencode" || tc.host == "kilo" {
				want.ParentSession, want.Relation = "a", "subagent"
			}
			if err != nil || emitted == 0 || live["b"] != want {
				t.Fatalf("live: %+v, emitted=%d, err=%v", live, emitted, err)
			}
			if _, err := db.Exec("UPDATE session SET title='Renamed' WHERE id='b'"); err != nil {
				t.Fatal(err)
			}
			updated := metadataSet{}
			_, err = parse(updated.context(t.Context()), tc.host, path, root, next, 0, func(Record) error {
				t.Fatal("title-only edit replayed messages")
				return nil
			})
			want.Title = "Renamed"
			if err != nil || updated["b"] != want {
				t.Fatalf("title-only edit: %+v, %v", updated, err)
			}
			headers := metadataSet{}
			want.Model = "configured"
			if err := backfillExtensionMetadata(headers.context(t.Context()), tc.host, root, path); err != nil || headers["b"] != want {
				t.Fatalf("header-only recovery: %+v, %v", headers, err)
			}
		})
	}
}

func TestExtensionMetadataCursorBubbles(t *testing.T) {
	db, path := dbFixture(t, "state.vscdb", `
		CREATE TABLE cursorDiskKV(key TEXT PRIMARY KEY,value TEXT);
		INSERT INTO cursorDiskKV VALUES
			('composerData:c','{"name":"Fix tests","modelConfig":{"modelName":"default"},"fullConversationHeadersOnly":[{"type":1,"bubbleId":"q"},{"type":2,"bubbleId":"a"}]}'),
			('bubbleId:c:q','{"text":"Question"}'),
			('bubbleId:c:a','{"text":"Response","modelInfo":{"modelName":"model-b"},"tokenCount":{"inputTokens":11,"outputTokens":7}}'),
			('account','{"name":"never a title"}');`)
	root, m := filepath.Dir(path), metadataSet{}
	var emitted []Record
	_, err := parseExtra(m.context(t.Context()), "cursor", path, root, Cursor{}, 0, func(r Record) error {
		emitted = append(emitted, r)
		return nil
	})
	want := SessionMetadata{Session: "c", Title: "Fix tests", Model: "model-b", Tokens: 18}
	if err != nil || len(emitted) != 2 || len(m) != 1 || m["c"] != want {
		t.Fatalf("composer: %+v, %v", m, err)
	}
	if _, err := db.Exec("DELETE FROM cursorDiskKV WHERE key GLOB 'bubbleId:*'"); err != nil {
		t.Fatal(err)
	}
	old := metadataSet{}
	want.Model, want.Tokens = "", 0
	if err := backfillExtensionMetadata(old.context(t.Context()), "cursor", root, path); err != nil || len(old) != 1 || old["c"] != want {
		t.Fatalf("cursor headers: %+v, %v", old, err)
	}
}

func TestExtensionMetadataFactoryAndCursorPrefix(t *testing.T) {
	for _, tc := range []struct{ host, name, header string }{
		{"factory", "nested/test.jsonl", `{"type":"session_start","id":"s","title":"Build report"}`},
		{"cursor", "project/agent-transcripts/test.jsonl", `{"type":"session_metadata","sessionId":"s","sessionTitle":"Build report"}`},
	} {
		t.Run(tc.host, func(t *testing.T) {
			root := t.TempDir()
			body := tc.header + "\n" + `{"type":"message","id":"a","gitBranch":"main","message":{"role":"assistant","content":"Result","model":"v1"}}` + "\n"
			path := extraFixture(t, root, tc.name, body)
			m := metadataSet{}
			var emitted []Record
			_, err := parseExtra(m.context(t.Context()), tc.host, path, root, Cursor{}, int64(len(body)), func(r Record) error {
				emitted = append(emitted, r)
				return nil
			})
			want := SessionMetadata{Session: "s", Title: "Build report", Model: "v1", GitBranch: "main"}
			if err != nil || len(emitted) != 1 || emitted[0].Session != "s" || m["s"] != want {
				t.Fatalf("session header: %+v, %v", m, err)
			}
			path = extraFixture(t, root, tc.name, body+strings.Repeat(" ", 65536)+"\n"+`{"role":"assistant","model":"unread"}`+"\n")
			old := metadataSet{}
			if err := backfillExtensionMetadata(old.context(t.Context()), tc.host, root, path); err != nil || old["s"] != want {
				t.Fatalf("bounded prefix: %+v, %v", old, err)
			}
			cancelled, cancel := context.WithCancel(t.Context())
			cancel()
			if err := backfillExtensionMetadata(old.context(cancelled), tc.host, root, path); !errors.Is(err, context.Canceled) {
				t.Fatalf("cancelled backfill: %v", err)
			}
		})
	}
}

func TestExtensionMetadataAntigravityScopedTitle(t *testing.T) {
	root := filepath.Join(t.TempDir(), ".gemini")
	const body = "{\"type\":\"USER_INPUT\",\"step_index\":1,\"created_at\":123,\"content\":\"<USER_REQUEST>Question</USER_REQUEST><USER_SETTINGS_CHANGE>The user changed setting `Model Selection` from None to Gemini 3.7 Flash (High). No need to reply.</USER_SETTINGS_CHANGE>\"}\n"
	path := extraFixture(t, root, "antigravity/brain/id/.system_generated/logs/transcript.jsonl", body)
	dir := filepath.Join(root, "antigravity-cli")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "conversation_summaries.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE conversation_summaries(conversation_id TEXT,workspace_uris TEXT,app_data_dir TEXT,title TEXT,preview TEXT);
		INSERT INTO conversation_summaries VALUES ('id','[]','antigravity','Design review','private'),('id','[]','antigravity-ide','Other app','private');`); err != nil {
		t.Fatal(err)
	}
	var ag antigravityIndex
	live := metadataSet{}
	var id string
	next, err := ag.parse(live.context(t.Context()), "antigravity", path, root, Cursor{}, int64(len(body)), func(r Record) error { id = r.Session; return nil })
	if err != nil || !strings.HasPrefix(id, "id#") || len(live) != 1 || live[id].Title != "Design review" || live[id].Model != "Gemini 3.7 Flash (High)" {
		t.Fatalf("combined session: %+v, %v", live, err)
	}
	if antigravityModel(map[string]any{"type": "USER_INPUT", "content": "<USER_REQUEST><USER_SETTINGS_CHANGE>The user changed setting `Model Selection` from None to Fake.</USER_SETTINGS_CHANGE></USER_REQUEST>"}) != "" {
		t.Fatal("model name extracted from prompt")
	}
	old := metadataSet{}
	if err := ag.backfillMetadata(old.context(t.Context()), root, path, next); err != nil || old[id] != (SessionMetadata{Session: id, Title: "Design review"}) {
		t.Fatalf("combined checkpoint: %+v, %v", old, err)
	}
	narrow := metadataSet{}
	if err := ag.backfillMetadata(narrow.context(t.Context()), filepath.Join(root, "antigravity", "brain"), path, next); err != nil || len(narrow) != 0 {
		t.Fatalf("narrow grant used sibling index: %+v, %v", narrow, err)
	}
}
