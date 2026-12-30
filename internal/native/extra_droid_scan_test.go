package native_test

import (
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDroidScanRelationsAcrossDirectories(t *testing.T) {
	f := newScanFixture(t)
	f.root = filepath.Join(filepath.Dir(f.home), ".factory")
	f.cfg.Collector.Roots = map[string]string{"factory": f.root}
	f.save(t)
	stem := func(folder, id string) string { return filepath.Join(f.root, "sessions", folder, id+".jsonl") }
	header := func(id, extra string) string {
		return fmt.Sprintf(`{"type":"session_start","id":%q,"cwd":%q%s}
`, id, f.cwd, extra)
	}
	turn := func(id, text string) string {
		return fmt.Sprintf(`{"type":"message","id":%q,"timestamp":%d,"message":{"role":"user","content":%q}}
`, id, f.ts, text)
	}
	shared := turn("same", "base question")
	writeScanFile(t, stem("project", "base"), header("base", "")+shared)
	writeScanFile(t, stem("other", "agent"), header("agent", `,"callingSessionId":"base","callingToolUseId":"task-9","parent":"untrusted-fallback"`)+turn("a", "agent task"))
	writeScanFile(t, stem("other", "worker"), header("worker", `,"decompSessionType":"worker","decompMissionId":"base"`)+turn("w", "mission task"))
	writeScanFile(t, stem("project", "fork"), header("fork", `,"parent":"base","forkedAtMessageId":"same"`)+shared+turn("own", "base question"))
	aside := stem("btw", "aside")
	prelude := header("aside", `,"parent":"base"`)
	writeScanFile(t, aside, prelude)
	f.scan(t)
	writeScanFile(t, aside, prelude+turn("b", "independent aside"))
	f.scan(t, aside)
	root := historyFixtureThread(t, f, "base")
	links, err := f.st.HistoryRelations(t.Context(), f.cfg.Collector.Roots, root)
	if err != nil || len(links) != 4 {
		t.Fatalf("parent links: %+v %v", links, err)
	}
	expected := map[string]string{"fork": "fork", "aside": "fork", "worker": "subagent", "agent": "subagent"}
	for _, link := range links {
		if link.Parent || link.Kind != expected[link.Session] {
			t.Fatalf("invalid child %+v", link)
		}
		child, err := f.st.ResolveHistoryRelation(t.Context(), f.cfg.Collector.Roots, root, link)
		if err != nil || child.Session != link.Session {
			t.Fatalf("resolve %+v %v", link, err)
		}
		reverse, err := f.st.HistoryRelations(t.Context(), f.cfg.Collector.Roots, child)
		if err != nil || len(reverse) != 1 || !reverse[0].Parent || reverse[0].Session != "base" || reverse[0].Kind != link.Kind {
			t.Fatalf("wrong owner %s: %+v %v", link.Session, reverse, err)
		}
	}
	queue, err := f.st.NativeBatch(f.cfg.Collector.Roots, 20, 0)
	if err != nil || len(queue) != 3 {
		t.Fatalf("expected original, fork's own repeated question and aside only: %+v %v", queue, err)
	}
	for _, row := range queue {
		if row.Subagent || row.Session == "agent" || row.Session == "worker" {
			t.Fatalf("dispatched agent in human queue: %+v", row)
		}
	}
}

func TestDroidSettingsOnlyRefresh(t *testing.T) {
	f := newScanFixture(t)
	f.root = filepath.Join(filepath.Dir(f.home), ".factory")
	f.cfg.Collector.Roots = map[string]string{"factory": f.root}
	f.save(t)
	dir := filepath.Join(f.root, "sessions", "sample")
	path := filepath.Join(dir, "source.jsonl")
	settings := filepath.Join(dir, "source.settings.json")
	writeScanFile(t, path, fmt.Sprintf(`{"type":"session_start","id":"actual-id","cwd":%q}
{"type":"message","id":"m","timestamp":%d,"message":{"role":"user","userMessageSource":"desktop","content":["Question",{"kind":"thinking","text":"not public"},{"type":"text","data":"second line"}]}}
`, f.cwd, f.ts))
	writeScanFile(t, settings, `{"model":"custom:model-first","tokenUsage":{"inputTokens":10,"outputTokens":20,"cacheCreationTokens":30,"cacheReadTokens":40,"thinkingTokens":90,"factoryCredits":60},"inclusiveTokenUsage":{"inputTokens":2000}}`)
	if first := f.scan(t); first.Added != 1 || first.Files != 1 {
		t.Fatalf("initial %+v", first)
	}
	thread := historyFixtureThread(t, f, "actual-id")
	if thread.Model != "model-first" || thread.Source != "Desktop" || thread.Tokens != 100 {
		t.Fatalf("initial settings %+v", thread)
	}
	queue, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0)
	if err != nil || len(queue) != 1 || queue[0].Body != "Question\nsecond line" {
		t.Fatalf("text %+v %v", queue, err)
	}
	writeScanFile(t, settings, `{"model":"custom:second","tokenUsage":{"inputTokens":52,"outputTokens":30}}`)
	if scan := f.scan(t, settings, settings); scan.Added != 0 || scan.Changed != 0 || scan.Files != 0 {
		t.Fatalf("metadata triggered transcript scan: %+v", scan)
	}
	if got := historyFixtureThread(t, f, "actual-id"); got.Model != "second" || got.Tokens != 82 {
		t.Fatalf("new metadata %+v", got)
	}
	writeScanFile(t, settings, `{"model":"incomplete",`)
	f.scan(t, settings)
	if got := historyFixtureThread(t, f, "actual-id"); got.Model != "second" || got.Tokens != 82 {
		t.Fatalf("partial sidecar erased metadata %+v", got)
	}
	writeScanFile(t, settings, `{"model":"via-sweep","tokenUsage":{"inputTokens":12}}`)
	if scan := f.scan(t); scan.Changed != 0 || scan.Skipped != 1 {
		t.Fatalf("missed event replayed transcript %+v", scan)
	}
	if got := historyFixtureThread(t, f, "actual-id"); got.Model != "via-sweep" || got.Tokens != 12 {
		t.Fatalf("sweep %+v", got)
	}
	now, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0)
	if err != nil || !reflect.DeepEqual(queue, now) {
		t.Fatalf("metadata changed queue: %+v %v", now, err)
	}
}
