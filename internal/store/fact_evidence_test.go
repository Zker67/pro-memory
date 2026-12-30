package store

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Zker67/pro-memory/internal/nativeclaim"
)

func evidenceFixture(t *testing.T) (*Store, []nativeclaim.Row, string) {
	t.Helper()
	fx := newFixture(t)
	fx.project("alpha", "")
	st, ctx := fx.st, t.Context()
	dir := filepath.Join(st.HomeDir(), "alpha")
	input := []NativeMessage{
		{UID: "one", Host: "codex", Root: "account", CWD: dir, Session: "thread", Role: "user", TS: 1, Body: "Keep immutable backups.\nRepeated statement.", Status: "pending"},
		{UID: "two", Host: "codex", Root: "account", CWD: dir, Session: "thread", Role: "user", TS: 2, Body: "Repeated statement.", Status: "pending"},
		{UID: "three", Host: "codex", Root: "account", CWD: dir, Session: "thread", Role: "assistant", TS: 3, Body: "I agree.", Status: "pending"},
	}
	if _, _, err := st.CommitNative(ctx, NativeFile{Key: "f", Stamp: "ok"}, input); err != nil {
		t.Fatal(err)
	}
	rows, err := st.NativeBatch(map[string]string{"codex": "account"}, 20, 0)
	if err != nil || len(rows) != 3 {
		t.Fatal(err, rows)
	}
	var claims []nativeclaim.Row
	for _, m := range rows {
		claims = append(claims, nativeclaim.Row{ID: m.ID, Revision: m.Revision, Digest: nativeclaim.Material(m.Host, m.Root, m.Session, m.CWD, m.Role, m.Body, m.Subagent, m.Files)})
	}
	return st, claims, HistoryRef("codex", "account", "thread", dir)
}

func TestFactEvidenceLocalBatchAndReverse(t *testing.T) {
	st, claims, session := evidenceFixture(t)
	ctx := t.Context()
	q := "Keep immutable backups."
	batch, err := st.ExtractionInputs(ctx, "alpha", claims, map[string]bool{q: true, "Repeated statement.": true, "I agree.": true})
	if err != nil {
		t.Fatal(err)
	}
	add := func(scope, key, quote, content string) Fact {
		t.Helper()
		f, err := st.AddExtractedFact(batch, quote, Fact{Scope: scope, ProjectKey: key, Category: "decision", Source: "incremental_transcript", Content: content})
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	direct := add(ScopeGlobal, "", q, "Global preference")
	ambiguous := add(ScopeProject, "alpha", "Repeated statement.", "Aggregation")
	other := add(ScopeProject, "beta", q, "Routed elsewhere")
	assistant := add(ScopeProject, "alpha", "I agree.", "From assistant")
	add(ScopeGlobal, "", "Repeated statement.", "Global preference")
	check := func(key, id, kind string, n int) {
		t.Helper()
		items, err := st.FactEvidence(ctx, key, id, 0, 10, 0)
		if err != nil || len(items) != n {
			t.Fatalf("%v error %v want %v", items, err, n)
		}
		for _, e := range items {
			if e.Kind != kind || e.FactID != id || e.Session != session || e.SourceVersion == "" || e.Agent != "codex" {
				t.Fatal(e)
			}
			text, err := json.Marshal(e)
			if err != nil || strings.Contains(string(text), e.SourceVersion) || strings.Contains(string(text), "thread") || strings.Contains(string(text), "account") {
				t.Fatal(string(text), err)
			}
		}
	}
	check("alpha", direct.ID, "history", 1)
	check("beta", direct.ID, "", 0)
	check("alpha", ambiguous.ID, "batch", 3)
	check("alpha", assistant.ID, "batch", 3)
	check("beta", other.ID, "", 0)
	got, err := st.FactEvidence(ctx, "alpha", "", claims[0].ID, 10, 0)
	if err != nil || len(got) != 3 || got[0].FactID != direct.ID {
		t.Fatal(got, err)
	}
	got, err = st.MessageFactEvidence(ctx, "alpha", HistoryRef("codex", "account", "wrong", "wrong"), claims[0].ID, 1, 0)
	if err != nil || len(got) > 0 {
		t.Fatal("mismatched session exposed links", got, err)
	}
	got, err = st.MessageFactEvidence(ctx, "alpha", session, claims[0].ID, 1, 0)
	if err != nil || len(got) != 1 || got[0].FactID != direct.ID {
		t.Fatal(got, err)
	}
	got, err = st.SessionFactEvidence(ctx, "alpha", session, 10, 0)
	if err != nil || len(got) != 3 || got[0].FactID != direct.ID {
		t.Fatal(got, err)
	}
	got, err = st.FactEvidence(ctx, "alpha", ambiguous.ID, 0, 1, 1)
	if err != nil || len(got) != 1 || got[0].MessageID != claims[1].ID {
		t.Fatal(got, err)
	}
	before, err := st.FactEvidence(ctx, "alpha", ambiguous.ID, 0, 20, 0)
	if err != nil || len(before) != 3 {
		t.Fatal(before, err)
	}
	stale := before[2]
	if err = st.CheckHistoryEvidence(ctx, stale); err != nil {
		t.Fatal(err)
	}
	if _, err = st.db.Exec("UPDATE native_messages SET body='revised' WHERE uid='one'"); err != nil {
		t.Fatal(err)
	}
	if err = st.CheckHistoryEvidence(ctx, stale); err == nil {
		t.Fatal("read after source replacement")
	}
	check("alpha", direct.ID, "", 0)
	check("alpha", ambiguous.ID, "batch", 2)
	if _, err = st.db.Exec("UPDATE native_messages SET status='withdrawn' WHERE uid='two'"); err != nil {
		t.Fatal(err)
	}
	check("alpha", ambiguous.ID, "batch", 1)
	if _, err = st.db.Exec("UPDATE native_origins SET hidden=1"); err != nil {
		t.Fatal(err)
	}
	check("alpha", ambiguous.ID, "", 0)
}

func TestFactEvidenceApprovedAndRevoked(t *testing.T) {
	st, claims, session := evidenceFixture(t)
	ctx := t.Context()
	if err := st.SetSharedEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	_, version, err := readSharedPrompt(st.db.QueryRow(sharedPromptSQL, claims[0].ID))
	if err != nil {
		t.Fatal(err)
	}
	p := SharedProposal{ProjectKey: "alpha", Scope: ScopeProject, Category: "decision", Content: "Review transcript", Agent: "codex", Evidence: "Keep immutable backups.", SourceVersion: version, Session: session, MessageID: claims[0].ID}
	p = submitSuggestion(t, st, p)
	if got, err := st.SessionFactEvidence(ctx, "alpha", session, 20, 0); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	p, _, err = st.DecideShared(ctx, p, true, EditOptions{})
	if err != nil {
		t.Fatal(err)
	}
	check := func(id, kind string, n int) {
		t.Helper()
		got, err := st.FactEvidence(ctx, "alpha", id, 0, 10, 0)
		if err != nil || len(got) != n || n > 0 && (got[0].Kind != kind || got[0].FactID != id) {
			t.Fatal(got, err)
		}
	}
	check(p.FactID, "history", 1)
	g, err := st.PutSharedGrant(ctx, SharedGrant{ID: "grant", Agent: "codex", Path: "/example"})
	if err != nil {
		t.Fatal(err)
	}
	n := submitSuggestion(t, st, SharedProposal{ProjectKey: "alpha", Scope: ScopeProject, Category: "decision", Content: "Review client memory", Agent: "codex", Evidence: "A client note.", NativeGrant: g.ID, NativeRef: "nm1_example", SourceVersion: "v1"})
	n, _, err = st.DecideShared(ctx, n, true, EditOptions{})
	if err != nil {
		t.Fatal(err)
	}
	check(n.FactID, "native", 1)
	for _, key := range []string{"", "beta", ScopeGlobal} {
		if got, err := st.FactEvidence(ctx, key, n.FactID, 0, 20, 0); err != nil || len(got) > 0 {
			t.Fatal("global file grant leaked project", got, err)
		}
	}
	// Query both lazy sources together, including through a read-only handle.
	b, err := st.ExtractionInputs(ctx, "alpha", claims, nil)
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.AddExtractedFact(b, "", Fact{ProjectKey: "alpha", Scope: ScopeProject, Content: "Mixed evidence", Source: "incremental_transcript"})
	if err != nil {
		t.Fatal(err)
	}
	check(f.ID, "batch", 3)
	ro, err := OpenHistoryReader(st.HomeDir(), filepath.Join(st.HomeDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	got, err := ro.SessionFactEvidence(ctx, "alpha", session, 20, 0)
	if err != nil || len(got) != 2 || got[0].FactID != p.FactID || got[1].FactID != f.ID {
		t.Fatal(got, err)
	}
	if err = ro.CheckHistoryEvidence(ctx, got[0]); err != nil {
		t.Fatal(err)
	}
	if err = ro.CheckHistoryEvidence(ctx, got[1]); err != nil {
		t.Fatal(err)
	}
	if _, err = st.db.Exec("UPDATE facts SET category='planned',expires_at=1 WHERE id=?", f.ID); err != nil {
		t.Fatal(err)
	}
	if err = ro.CheckHistoryEvidence(ctx, got[1]); err == nil {
		t.Fatal("expired fact still linked")
	}
	check(f.ID, "batch", 0)
	if err = st.RemoveSharedGrant(ctx, g.ID, "alpha"); err != nil {
		t.Fatal(err)
	}
	check(n.FactID, "native", 0)
	if err = st.SupersedeFact(p.FactID, ""); err != nil {
		t.Fatal(err)
	}
	if err = ro.CheckHistoryEvidence(ctx, got[0]); err == nil {
		t.Fatal("superseded direct citation still linked")
	}
	check(p.FactID, "history", 0)
}

func TestFactEvidenceLazyAndAtomic(t *testing.T) {
	st, claims, session := evidenceFixture(t)
	ctx := t.Context()
	if items, err := st.SessionFactEvidence(ctx, "alpha", session, 20, 0); err != nil || len(items) != 0 {
		t.Fatal(items, err)
	}
	if _, err := st.db.Exec("SELECT 1 FROM extraction_facts"); err == nil {
		t.Fatal("read created extraction tables")
	}
	b, err := st.ExtractionInputs(ctx, "alpha", claims, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(extractionSchema + "CREATE TRIGGER reject_links BEFORE INSERT ON extraction_facts BEGIN SELECT RAISE(ABORT,'test'); END;"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddExtractedFact(b, "", Fact{Scope: ScopeProject, ProjectKey: "alpha", Content: "Must roll back."}); err == nil {
		t.Fatal("lost link")
	}
	if fs, err := st.ListFacts(ScopeProject, "alpha", StatusActive, 10); err != nil || len(fs) != 0 {
		t.Fatal(fs, err)
	}
}

func TestFactEvidenceIncompleteAndUnavailableInputs(t *testing.T) {
	st, claims, session := evidenceFixture(t)
	ctx := t.Context()
	const q = "Keep immutable backups."
	if _, err := st.db.Exec("UPDATE native_messages SET owner='parent' WHERE uid='one'"); err != nil {
		t.Fatal(err)
	}
	b, err := st.ExtractionInputs(ctx, "alpha", claims, map[string]bool{q: true})
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.AddExtractedFact(b, q, Fact{Scope: ScopeProject, ProjectKey: "alpha", Content: "Keep copies", Source: "incremental_transcript"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := st.FactEvidence(ctx, "alpha", f.ID, 0, 0, 0); err != nil || len(got) != 3 || got[0].Kind != "batch" {
		t.Fatal("forwarded input marked direct", got, err)
	}
	// One of the repeated user lines no longer matches its dispatch stamp.
	// The surviving one is not newly entitled to exclusive attribution.
	if _, err := st.db.Exec("UPDATE native_messages SET owner='' WHERE uid='one'"); err != nil {
		t.Fatal(err)
	}
	claims[1].Digest = "outdated"
	b, err = st.ExtractionInputs(ctx, "alpha", claims, map[string]bool{"Repeated statement.": true})
	if err != nil {
		t.Fatal(err)
	}
	other, err := st.AddExtractedFact(b, "Repeated statement.", Fact{Scope: ScopeProject, ProjectKey: "alpha", Content: "Incomplete input", Source: "incremental_transcript"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := st.FactEvidence(ctx, "alpha", other.ID, 0, 0, 0); err != nil || len(got) != 2 || got[0].Kind != "batch" {
		t.Fatal("stale input marked direct", got, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := st.SessionFactEvidence(cancelled, "alpha", session, 0, 0); !errors.Is(err, context.Canceled) || len(got) != 0 {
		t.Fatal(got, err)
	}
	if _, err := st.db.Exec("DROP TABLE extraction_turns"); err != nil {
		t.Fatal(err)
	}
	if got, err := st.FactEvidence(ctx, "alpha", other.ID, 0, 0, 0); err == nil || len(got) != 0 {
		t.Fatal("broken provenance misreported as no matching facts", got, err)
	}
}

func TestFactEvidenceQuoteOffsetAndOldLibrary(t *testing.T) {
	st, _, session := evidenceFixture(t)
	ctx := t.Context()
	prefix := strings.Repeat("审阅📄", 520) + "\r\n  "
	const quote = "原文在长消息末尾。"
	input := NativeMessage{UID: "long", Host: "codex", Root: "account", CWD: filepath.Join(st.HomeDir(), "alpha"), Session: "thread", Role: "user", TS: 99, Body: prefix + quote + "  ", Status: "pending"}
	if _, _, err := st.CommitNative(ctx, NativeFile{Key: "long", Stamp: "ok"}, []NativeMessage{input}); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := st.db.QueryRow("SELECT id FROM native_messages WHERE uid='long'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	claims := []nativeclaim.Row{{ID: id, Digest: nativeclaim.Material(input.Host, input.Root, input.Session, input.CWD, input.Role, input.Body, false, nil)}}
	b, err := st.ExtractionInputs(ctx, "alpha", claims, map[string]bool{quote: true})
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.AddExtractedFact(b, quote, Fact{Scope: ScopeProject, ProjectKey: "alpha", Content: "Long user turn", Source: "incremental_transcript"})
	if err != nil {
		t.Fatal(err)
	}
	check := func(want int) {
		t.Helper()
		got, err := st.MessageFactEvidence(ctx, "alpha", session, id, 10, 0)
		if err != nil || len(got) != 1 || got[0].FactID != f.ID || got[0].Kind != "history" || got[0].CharOffset != want {
			t.Fatal(got, err, want)
		}
		if err := st.CheckHistoryEvidence(ctx, got[0]); err != nil {
			t.Fatal(err)
		}
	}
	check(utf8.RuneCountInString(prefix))
	if _, err := st.db.Exec("DROP TABLE extraction_offsets"); err != nil {
		t.Fatal(err)
	}
	check(0)
}
