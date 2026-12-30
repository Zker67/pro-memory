package native

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func parseLocalLines(t *testing.T, host, path string, data []byte, start Cursor) (Cursor, []Record, error) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	var rows []Record
	next, err := parseLineSource(t.Context(), host, path, filepath.Dir(path), start, int64(len(data)), func(r Record) error {
		rows = append(rows, r)
		return nil
	})
	return next, rows, err
}

func TestLineSourcePiBranchWithHiddenParents(t *testing.T) {
	for _, host := range []string{"pi", "omp"} {
		t.Run(host, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "topic.jsonl")
			prefix := `{"type":"session","version":3,"id":"p","cwd":"C:/example"}
{"type":"message","id":"q","parentId":null,"message":{"role":"user","timestamp":1700000000123,"content":"核对源数据"}}
{"type":"message","id":"draft","parentId":"q","message":{"role":"assistant","content":"旧版"}}
`
			if host == "omp" {
				prefix = "{\"type\":\"title\",\"title\":\"example\"}\n" + prefix
			}
			branch := `{"type":"message","id":"action","parentId":"q","message":{"role":"toolResult","content":"unseen"}}
{"type":"compaction","id":"compact","parentId":"action","summary":"unseen"}
{"type":"message","id":"revision","parentId":"compact","message":{"role":"assistant","content":[{"type":"thinking","text":"unseen"},{"type":"text","text":"修订"},{"type":"toolCall","text":"unseen"}]}}
{"type":"message","id":"follow","parentId":"revision","message":{"role":"user","content":"再看一下"}}
`
			first, rows, err := parseLocalLines(t, host, path, []byte(prefix+branch[:45]), Cursor{})
			if err != nil || len(rows) != 2 || rows[0].Timestamp != 1700000000 || rows[1].Parent != "q" || first.Offset != int64(len(prefix)) {
				t.Fatalf("bad partial cursor: %v %#v %v", first, rows, err)
			}
			last, tail, err := parseLocalLines(t, host, path, []byte(prefix+branch), first)
			if err != nil || len(tail) != 2 || tail[0].Branch != "action" || tail[0].Parent != "q" || tail[0].Text != "修订" || tail[1].Branch != "action" || tail[1].Parent != "revision" || strings.Contains(last.State, "修订") {
				t.Fatalf("bad branch cursor: %v %#v %v", last, tail, err)
			}
			all := append(rows, tail...)
			_, replay, err := parseLocalLines(t, host, path, []byte(prefix+branch), Cursor{})
			if err != nil || !reflect.DeepEqual(all, replay) {
				t.Fatal("resumed rows differ from a single pass")
			}
			_, replay, err = parseLocalLines(t, host, path, []byte(prefix+branch), last)
			if err != nil || len(replay) != 0 {
				t.Fatal("already committed rows were replayed")
			}
			if host == "omp" {
				var b bytes.Buffer
				gz := gzip.NewWriter(&b)
				if _, err = gz.Write([]byte(prefix + branch)); err != nil {
					t.Fatal(err)
				}
				if err = gz.Close(); err != nil {
					t.Fatal(err)
				}
				_, compressed, err := parseLocalLines(t, host, path+".gz", b.Bytes(), Cursor{})
				if err != nil || !reflect.DeepEqual(all, compressed) {
					t.Fatalf("archive changed message identities: %v", err)
				}
				if _, _, err = parseLocalLines(t, host, path+".gz", b.Bytes()[:b.Len()-3], Cursor{}); err == nil {
					t.Fatal("accepted truncated gzip")
				}
			}
		})
	}
}

func TestLineSourceBuddyEnvelopes(t *testing.T) {
	data := []byte(`{"type":"message","role":"user","sessionId":"buddy","cwd":"C:/work","id":"u","content":[{"type":"input_text","text":"<system-reminder role=\"system\">unseen</system-reminder>\n<user_query>真实问题</user_query>"}]}
{"type":"message","role":"user","providerData":{"isMeta":true},"content":"unseen"}
{"type":"message","role":"user","providerData":{"teammateMessage":{"id":"worker"}},"content":"unseen"}
{"type":"message","role":"user","content":"<system-reminder>unseen"}
{"type":"message","role":"user","content":"<cb_summary>unseen</cb_summary>"}
{"type":"function_call_output","content":"unseen"}
{"type":"user","isSidechain":true,"message":{"content":"unseen"}}
{"type":"assistant","uuid":"a","timestamp":"2026-04-18T14:15:16Z","message":{"content":[{"type":"thinking","text":"unseen"},{"type":"output_text","text":"可见答案"}]}}
{"type":"message","role":"assistant","id":"b","content":"<pro-memory-context>unseen</pro-memory-context>末行"}
`)
	path := filepath.Join(t.TempDir(), "work.jsonl")
	next, got, err := parseLocalLines(t, "workbuddy", path, data, Cursor{})
	if err != nil || len(got) != 3 || got[0].Text != "真实问题" || got[1].Text != "可见答案" || got[1].ID != "a" || got[1].Parent != "u" || got[1].Timestamp <= 0 || got[2].Session != "buddy" || got[2].Text != "末行" || got[2].CWD != "C:/work" || strings.Contains(next.State, "unseen") {
		t.Fatalf("bad Buddy transcript: %#v %v", got, err)
	}
}

func TestLineSourceHarnessMigrationsAndForks(t *testing.T) {
	root := t.TempDir()
	old := filepath.Join(root, "session.v3.jsonl")
	latest := filepath.Join(root, "session.v4.jsonl.zstd")
	header := `{"type":"session","version":4,"id":"fork","cwd":"C:/work","isSeeded":true,"parentSession":"parent","origin":"subagent"}
`
	prefix := `{"type":"user/message","seq":0,"surfaceOp":"append","data":{"content":"旧提问","source":{"kind":"user"}}}
{"type":"session/end-seed","seq":1,"data":{"inherited":true}}
{"type":"user/message","seq":2,"data":{"content":"unseen","source":{"kind":"runtime-context"}}}
{"type":"user/message","seq":3,"surfaceOp":"append","time":1700000123456,"data":{"id":"u","content":"新提问","source":{"kind":"user"}}}
{"type":"user/message","seq":4,"surfaceOp":{"op":"replace","startSeq":3,"endSeq":3},"data":{"content":"unseen"}}
`
	reply := `{"type":"assistant/message","seq":5,"data":{"message":{"content":[{"type":"reasoning","text":"unseen"},{"type":"text","text":"答复"},{"type":"tool-call","text":"unseen"}]}}}
`
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	var frames []byte
	for _, part := range []string{header, prefix, reply} {
		frames = encoder.EncodeAll([]byte(part), frames)
	}
	_, rows, err := parseLocalLines(t, "deepseek_harness", latest, frames, Cursor{})
	if err != nil || len(rows) != 3 || rows[0].OwnerSession != "parent" || rows[1].OwnerSession != "" || !rows[1].Subagent || rows[1].Timestamp != 1700000123 || rows[1].Text != "新提问" || rows[2].ID != "event:5" || rows[2].Parent != "u" || rows[2].Text != "答复" {
		t.Fatalf("bad fork: %#v %v", rows, err)
	}
	if _, stale, err := parseLocalLines(t, "deepseek_harness", old, []byte("obsolete\n"), Cursor{}); err != nil || len(stale) != 0 {
		t.Fatal("parsed superseded generation")
	}
	if _, _, err := parseLocalLines(t, "deepseek_harness", latest, frames[:len(frames)-2], Cursor{}); err == nil {
		t.Fatal("accepted truncated zstd frame")
	}
	plain := filepath.Join(t.TempDir(), "session.v4.jsonl")
	first, _, err := parseLocalLines(t, "deepseek_harness", plain, []byte(header+prefix), Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	broken := strings.Replace(reply, "\"seq\":5", "\"seq\":6", 1)
	if cursor, _, err := parseLocalLines(t, "deepseek_harness", plain, []byte(header+prefix+broken), first); err == nil || cursor != first {
		t.Fatal("advanced across gap")
	}
	_, tail, err := parseLocalLines(t, "deepseek_harness", plain, []byte(header+prefix+reply), first)
	if err != nil || !reflect.DeepEqual(rows[2:], tail) {
		t.Fatalf("repair changed identities: %v", err)
	}
}

func TestLineSourceGuards(t *testing.T) {
	for host, name := range map[string]string{"workbuddy": "agent-123.jsonl", "pi": "changes.jsonl", "omp": "changes.jsonl.gz", "deepseek_harness": "session.v01.jsonl"} {
		if matchLineSource(host, name) {
			t.Fatalf("accepted %s sidecar", host)
		}
	}
	root := t.TempDir()
	path := filepath.Join(root, "topic.jsonl")
	if err := os.WriteFile(path, []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := parseLineSource(ctx, "pi", path, root, Cursor{}, 3, nil); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation")
	}
	if _, err := parseLineSource(t.Context(), "pi", path, t.TempDir(), Cursor{}, 3, nil); err == nil {
		t.Fatal("read outside root")
	}
	if _, err := parseLineSource(t.Context(), "pi", path, root, Cursor{}, 3, nil); err == nil {
		t.Fatal("accepted missing session header")
	}
}

func TestLineSourceNestedForkAcrossSlices(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "session.v4.jsonl")
	first := `{"type":"session","id":"leaf","version":4,"isSeeded":true,"parentSession":"parent"}
{"type":"session/end-seed","seq":0,"data":{"inherited":true}}
{"type":"user/message","seq":1,"data":{"content":"inherited question"}}
`
	tail := `{"type":"session/end-seed","seq":2,"data":{"inherited":true}}
{"type":"user/message","seq":3,"data":{"content":"new question"}}
`
	if err := os.WriteFile(path, []byte(first+tail), 0600); err != nil {
		t.Fatal(err)
	}
	var rows []Record
	next, err := parseLineSource(t.Context(), "deepseek_harness", path, root, Cursor{}, int64(len(first)), func(r Record) error { rows = append(rows, r); return nil })
	if err != nil || len(rows) != 1 || rows[0].OwnerSession != "parent" {
		t.Fatalf("inherited turn became dispatchable: %#v %v", rows, err)
	}
	_, rows, err = parseLocalLines(t, "deepseek_harness", path, []byte(first+tail), next)
	if err != nil || len(rows) != 1 || rows[0].OwnerSession != "" {
		t.Fatalf("new turn suppressed: %#v %v", rows, err)
	}
}
