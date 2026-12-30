package native

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

const openCodeSplitSchema = `
CREATE TABLE session_v2(id TEXT PRIMARY KEY, directory TEXT, title TEXT, hidden INT);
CREATE TABLE session_message(id TEXT, session_id TEXT, seq INTEGER, type TEXT, data TEXT);
CREATE TABLE session_part(session_id TEXT, message_id TEXT, ordinal INTEGER, type TEXT, data TEXT);
INSERT INTO session_v2 VALUES ('a','/main','visible',0), ('h','/elsewhere','private',1);
INSERT INTO session_message VALUES
 ('u','a',1,'user','{"text":"question"}'),
 ('m','a',2,'assistant','{"time":{"created":1710000000123,"completed":1710000010000},"content":[],"model":{"id":"my-model"},"parentID":"u"}'),
 ('i','a',3,'assistant','{"content":[{"type":"text","text":"inline"}]}'),
 ('j','a',4,'assistant','{"content":[{"type":"text","text":"also inline"}]}'),
 ('k','a',5,'assistant','{"content":[{"type":"text","text":"one copy"}]}'),
 ('l','a',6,'assistant','{"time":{"created":1710000001000},"content":[]}'),
 ('m','h',1,'assistant','{"content":[]}');
INSERT INTO session_part VALUES
 ('a','m',7,'text','{"text":"last"}'),
 ('a','m',3,'text','{"type":"other","text":"first"}'),
 ('a','m',1,'reasoning','{"type":"text","text":"private"}'),
 ('a','m',2,'tool','private'),
 ('a','m',4,'text','{"text":"private","ignored":true}'),
 ('a','m',5,'text','{"text":"private","synthetic":true}'),
 ('a','m',6,'text','{"text":"private","model_only":true}'),
 ('h','m',0,'text','{"text":"private"}'),
 ('a','u',0,'text','{"text":"not from user"}'),
 ('a','j',0,'text','{"text":"split"}'),
 ('a','k',0,'text','{"text":"one copy"}'),
 ('a','l',0,'text','{"text":"in flight"}');`

func TestNativeOpenCodeSplitAndInline(t *testing.T) {
	db, path := dbFixture(t, "opencode.db", openCodeFixture+openCodeSplitSchema+`
		ALTER TABLE session_v2 ADD COLUMN is_incognito INTEGER;
		INSERT INTO session_v2 VALUES ('private','/main','private',0,1);
		INSERT INTO session_message VALUES
			('x','private',1,'assistant','{"content":[]}'),
			('y','a',7,'assistant','{"hidden":true,"content":[]}'),
			('z','a',8,'assistant','{"model_only":true,"content":[]}');
		INSERT INTO session_part VALUES
			('private','x',0,'text','{"text":"private"}'),
			('a','y',0,'text','{"text":"hidden text"}'),
			('a','z',0,'text','{"text":"model context"}');`)
	meta := metadataSet{}
	var got []Record
	cur, err := parseDBSource(meta.context(t.Context()), "opencode", path, filepath.Dir(path), Cursor{}, 0, func(r Record) error {
		got = append(got, r)
		return nil
	})
	want := []string{"question", "first\nlast", "inline", "split\nalso inline", "one copy", "line 1\nline 2", "result"}
	if err != nil || len(got) != len(want) {
		t.Fatalf("split, inline and old sessions: %+v %v", got, err)
	}
	for i, s := range want {
		if got[i].Text != s {
			t.Fatalf("message %d: %+v", i, got[i])
		}
	}
	if got[1].CWD != "/main" || got[1].Timestamp != 1710000000 || got[1].Parent != "u" || got[1].Role != "assistant" ||
		meta["a"].Title != "visible" || meta["a"].Model != "my-model" || meta["h"].Session != "" || strings.Contains(cur.State, "first") {
		t.Fatalf("unexpected header, identity or cursor: %+v %+v %+v", got[1], meta, cur)
	}
	if replay, _ := readDBFixture(t, "opencode", path, cur); len(replay) != 0 {
		t.Fatal("unchanged split rows replayed")
	}
	if _, err := db.Exec(`UPDATE session_part SET data='{"text":"edit"}' WHERE session_id='a' AND message_id='m' AND ordinal=7`); err != nil {
		t.Fatal(err)
	}
	edited, after := readDBFixture(t, "opencode", path, cur)
	if after == cur || len(edited) != len(want) || edited[1].ID != got[1].ID || edited[1].Text != "first\nedit" {
		t.Fatalf("part-only edit lost or changed identity: %+v", edited)
	}
}

func TestNativeOpenCodeSplitFailureKeepsCursor(t *testing.T) {
	db, path := dbFixture(t, "opencode-next.db", openCodeSplitSchema)
	_, before := readDBFixture(t, "opencode", path, Cursor{})
	fail := errors.New("interrupted")
	for _, tc := range []struct {
		query string
		want  error
	}{
		{`UPDATE session_part SET data='{"text":"edited"}' WHERE ordinal=7`, fail},
		{`UPDATE session_part SET data='{"text":42}' WHERE ordinal=7`, errExtraFormat},
		{`UPDATE session_part SET data='{}' WHERE ordinal=7`, errExtraFormat},
		{`UPDATE session_part SET data=NULL WHERE ordinal=7`, errExtraFormat},
		{`UPDATE session_part SET data='{"text":' WHERE ordinal=7`, errExtraFormat},
		{`UPDATE session_part SET data='{"text":"ok"}',ordinal=NULL WHERE ordinal=7`, errExtraFormat},
		{`UPDATE session_part SET ordinal=7 WHERE ordinal IS NULL; UPDATE session_message SET data='null' WHERE id='m'`, errExtraFormat},
		{`ALTER TABLE session_part RENAME COLUMN ordinal TO unexpected`, errExtraFormat},
	} {
		if _, err := db.Exec(tc.query); err != nil {
			t.Fatal(err)
		}
		after, err := parseDBSource(t.Context(), "opencode", path, filepath.Dir(path), before, 0, func(Record) error { return fail })
		if !errors.Is(err, tc.want) || after != before {
			t.Fatalf("partial snapshot advanced cursor: %+v %v", after, err)
		}
	}
}

func TestNativeOpenCodeProfileParentAndBackfill(t *testing.T) {
	for _, host := range []string{"opencode", "kilo"} {
		_, path := dbFixture(t, host+".db", openCodeFixture+openCodeSplitSchema+`
			ALTER TABLE session_v2 ADD COLUMN parent_id TEXT;
			UPDATE session_v2 SET parent_id='parent' WHERE id='a';
			UPDATE session SET parent_id='stale' WHERE id='a';`)
		dir := filepath.Dir(path)
		root, profile := filepath.Dir(dir), filepath.Base(dir)
		parsed, backfilled := metadataSet{}, metadataSet{}
		if _, err := parseDBSource(parsed.context(t.Context()), host, path, root, Cursor{}, 0, func(Record) error { return nil }); err != nil {
			t.Fatal(err)
		}
		if err := backfillExtensionMetadata(backfilled.context(t.Context()), host, root, path); err != nil {
			t.Fatal(err)
		}
		for _, metadata := range []metadataSet{parsed, backfilled} {
			for child, parent := range map[string]string{"a": "parent", "b": "a"} {
				link := metadata[dbSessionID(profile, child)]
				if link.Relation != "subagent" || link.ParentSession != dbSessionID(profile, parent) {
					t.Fatalf("%s: profile or parent generation mismatch: %+v", host, metadata)
				}
			}
		}
	}
}
