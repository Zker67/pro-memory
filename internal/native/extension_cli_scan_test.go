package native_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Recovery after a turn grows beyond the scanner's normal section. Opening a
// new stream, completing it, then sweeping must retain one row per turn.
func TestCLIGrokSectionsAndResumedReply(t *testing.T) {
	f := newScanFixture(t)
	f.cfg.Collector.Roots = map[string]string{"grok": f.root}
	f.save(t)
	path := filepath.Join(f.root, "session", "updates.jsonl")
	writeScanFile(t, filepath.Join(f.root, "session", "summary.json"), fmt.Sprintf("{\"info\":{\"cwd\":%q}}", f.cwd))
	chunk := func(kind, text string) string {
		return fmt.Sprintf("{\"timestamp\":%d,\"params\":{\"update\":{\"sessionUpdate\":%q,\"content\":{\"type\":\"text\",\"text\":%q}}}}\n", f.ts, kind, text)
	}
	end := chunk("turn_completed", "")
	large := chunk("tool_call_update", strings.Repeat("x", 1100<<10))
	body := chunk("user_message_chunk", "question") + large + chunk("agent_message_chunk", "one") + end + chunk("user_message_chunk", "question") + large + chunk("agent_message_chunk", "two")
	writeScanFile(t, path, body)
	if scan := f.scan(t); scan.Added != 4 {
		t.Fatalf("first scan: %+v", scan)
	}
	check := func(want ...string) {
		batch, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, rec := range batch {
			got = append(got, rec.Body)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	check("question", "one", "question", "two")
	writeScanFile(t, path, body+chunk("agent_message_chunk", " continued")+end)
	if scan := f.scan(t, path); scan.Added != 0 {
		t.Fatalf("stream append duplicated: %+v", scan)
	}
	if scan := f.scan(t); scan.Added != 0 || scan.Skipped != 1 {
		t.Fatalf("replay: %+v", scan)
	}
	check("question", "one", "question", "two continued")
}

func TestCLIQoderRewindPending(t *testing.T) {
	f := newScanFixture(t)
	f.cfg.Collector.Roots = map[string]string{"qoder": f.root}
	f.save(t)
	path := filepath.Join(f.root, "project", "q.jsonl")
	body := fmt.Sprintf("{\"type\":\"user\",\"timestamp\":%d,\"cwd\":%q,\"uuid\":\"first\",\"message\":{\"content\":\"question\"}}\n", f.ts, f.cwd) +
		fmt.Sprintf("{\"type\":\"assistant\",\"timestamp\":%d,\"uuid\":\"answer\",\"parentUuid\":\"first\",\"message\":{\"content\":\"reply\"}}\n", f.ts)
	writeScanFile(t, path, body)
	if scan := f.scan(t); scan.Added != 2 {
		t.Fatalf("first scan: %+v", scan)
	}
	writeScanFile(t, path, body+"{\"type\":\"active-leaf\",\"leafUuid\":\"first\"}\n")
	if scan := f.scan(t, path); scan.Added != 0 {
		t.Fatalf("rewind added messages: %+v", scan)
	}
	batch, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0)
	if err != nil || len(batch) != 1 || batch[0].Body != "question" {
		t.Fatalf("stale branch: %v, %d rows", err, len(batch))
	}
}
