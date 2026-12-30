package shared

import (
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/nativeclaim"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestTraceLateQuoteRelatedBatchAndRevocation(t *testing.T) {
	s, other, st := fixture(t)
	ctx := t.Context()
	cfg := must(config.Load(s.home))
	const quote = "确认只保留项目内的差异。"
	m := store.NativeMessage{Host: "codex", Root: cfg.Collector.Roots["codex"], Session: "source", CWD: s.current.Root, UID: "unique", Role: "user", TS: 100, Status: "pending", Body: strings.Repeat("长📎", 720) + "\n" + quote}
	_, _, err := st.CommitNative(ctx, store.NativeFile{Key: "item", Stamp: "ok"}, []store.NativeMessage{m})
	check(t, err)
	hit := must(s.Find(ctx, FindInput{Query: quote, Source: "history"})).Items[0]
	claim := nativeclaim.Row{ID: hit.MessageID, Digest: nativeclaim.Material(m.Host, m.Root, m.Session, m.CWD, m.Role, m.Body, false, nil)}
	batch := must(st.ExtractionInputs(ctx, s.current.Key, []nativeclaim.Row{claim}, map[string]bool{quote: true}))
	for i, kind := range []string{"history", "batch"} {
		q := quote
		if i == 1 {
			q = ""
		}
		f := must(st.AddExtractedFact(batch, q, store.Fact{Scope: "project", ProjectKey: s.current.Key, Content: "active " + kind, Source: "incremental_transcript"}))
		page := must(s.Trace(ctx, TraceInput{ID: f.ID}))
		if len(page.Items) != 1 {
			t.Fatalf("%s missing %+v", kind, page)
		}
		got := page.Items[0]
		if got.Kind != kind || got.Session != hit.Session || got.MessageID != hit.MessageID || kind == "history" && (got.CharOffset < 1000 || !strings.Contains(got.Snippet, quote)) {
			t.Fatalf("bad %s evidence %+v", kind, got)
		}
		if len(must(other.Trace(ctx, TraceInput{ID: f.ID})).Items) != 0 {
			t.Fatal("foreign evidence")
		}
	}
	if p := must(s.Trace(ctx, TraceInput{Session: hit.Session, MessageID: hit.MessageID})); len(p.Items) != 2 {
		t.Fatal(p)
	}
	if p := must(s.Trace(ctx, TraceInput{Session: "h1_" + strings.Repeat("0", 32), MessageID: hit.MessageID, Limit: 1})); p.NextOffset != 0 || len(p.Items) > 0 || p.Unavailable != 0 {
		t.Fatal("unrelated message leaked")
	}
	cfg.Collector.Roots = nil
	check(t, config.Save(s.home, cfg))
	if p := must(s.Trace(ctx, TraceInput{Session: hit.Session, Limit: 1})); len(p.Items) != 0 || p.Unavailable != 0 || p.NextOffset != 0 {
		t.Fatal("revoked evidence")
	}
}
