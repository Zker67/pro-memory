package store

import (
	"errors"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/historymatch"
)

func TestClearHistoryReplayAndStaleReferences(t *testing.T) {
	for _, host := range []string{"codex", "alma"} {
		t.Run(host, func(t *testing.T) {
			st, ctx := historyFixture(t), t.Context()
			roots := map[string]string{host: "owner"}
			m := NativeMessage{UID: "old", Host: host, Root: "owner", Session: "chat", CWD: "/sample", Role: "user", Body: "old-isolated-phrase", Status: "history", TS: 1}
			f := NativeFile{Key: "a", RelativePath: "chat_threads.db", Stamp: "first"}
			if _, _, err := st.CommitNative(ctx, f, []NativeMessage{m}); err != nil {
				t.Fatal(err)
			}
			if err := st.SaveHistoryMetadata(ctx, host, "owner", []SessionMetadata{{Session: "chat", Title: "private title", ParentSession: "other", Relation: "fork"}}); err != nil {
				t.Fatal(err)
			}
			if err := st.RefreshHistoryIndex(ctx); err != nil {
				t.Fatal(err)
			}
			p, err := st.History(ctx, roots, HistoryFilter{})
			if err != nil || p.Total != 1 {
				t.Fatal(err, p.Total)
			}
			thread := p.Threads[0]
			transcript, err := st.Transcript(ctx, roots, thread, "", 0, 0, 1)
			if err != nil || transcript.Total != 1 {
				t.Fatal(err, transcript)
			}
			oldID := transcript.Messages[0].ID
			fact, err := st.AddFact(Fact{Scope: "global", Category: "preference", Content: "preserved global preference", Source: "manual"})
			if err != nil {
				t.Fatal(err)
			}
			before, err := st.PreviewHistoryClear(ctx, roots, host)
			if err != nil || before.Sessions != 1 || before.Messages != 1 || before.Token == "" {
				t.Fatal(err, before)
			}
			if err := st.SetHistoryFlags(ctx, roots, thread, true, false); err != nil {
				t.Fatal(err)
			}
			if _, err = st.ClearHistory(ctx, roots, host, before.Token); !errors.Is(err, ErrHistoryClearChanged) {
				t.Fatalf("stale preview %v", err)
			}
			saved, err := st.PreviewHistoryClear(ctx, roots, host)
			if err != nil || saved.Sessions != 0 || saved.Protected != 1 || saved.Token != "" {
				t.Fatal(err, saved)
			}
			if err := st.SetHistoryFlags(ctx, roots, thread, false, false); err != nil {
				t.Fatal(err)
			}
			after, err := st.ClearHistory(ctx, roots, host, before.Token)
			if err != nil || after.Messages != 1 || after.Token != "" {
				t.Fatal(err, after)
			}
			if _, err = st.ClearHistory(ctx, roots, host, before.Token); !errors.Is(err, ErrHistoryClearChanged) {
				t.Fatal("replayed clear", err)
			}
			if _, err = st.Transcript(ctx, roots, thread, "", oldID, 0, 1); !errors.Is(err, ErrHistoryUnavailable) {
				t.Fatal("stale selection", err)
			}
			for _, table := range []string{"history_metadata", "history_parents", "native_origins"} {
				var n int
				if err := st.db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil || n != 0 {
					t.Fatal(table, n, err)
				}
			}
			if got, err := st.GetFact(fact.ID); err != nil || got.Content != fact.Content {
				t.Fatal("fact changed", err)
			}
			matcher, err := historymatch.New("old-isolated-phrase", true)
			if err != nil {
				t.Fatal(err)
			}
			query := HistoryRequest{Limit: 5, Matcher: matcher, Accept: func(_, _, _ string) bool { return true }}
			if hits := compareIndex(t, st, roots, query); len(hits) != 0 {
				t.Fatal("index retained message")
			}
			f, err = st.NativeProgress(ctx, "a")
			if err != nil {
				t.Fatal(err)
			}
			m.Body = "old-isolated-phrase changed after clear"
			m.Status = "pending"
			fresh := m
			fresh.UID, fresh.Body, fresh.TS = "new", "fresh", 2
			n, _, err := st.CommitNative(ctx, f, []NativeMessage{m, fresh})
			if err != nil || n != 1 {
				t.Fatal(n, err)
			}
			jobs, err := st.NativeBatch(roots, 100, 0)
			if err != nil || len(jobs) != 1 || jobs[0].Body != "fresh" || jobs[0].ID == oldID {
				t.Fatal("claim changed", jobs, err)
			}
			if err := st.RefreshHistoryIndex(ctx); err != nil {
				t.Fatal(err)
			}
			if hits := compareIndex(t, st, roots, query); len(hits) != 0 {
				t.Fatal("replayed message")
			}
		})
	}
}

func TestClearHistoryProtectsMixedSessionsAndEvidence(t *testing.T) {
	st, ctx := historyFixture(t), t.Context()
	roots := map[string]string{"codex": "r", "claude": "c"}
	var batch []NativeMessage
	for i, status := range []string{"history", "history", "pending", "queued", "unassigned", "filtered", "withdrawn", "history", "history"} {
		id := string(rune('A' + i))
		m := NativeMessage{UID: id, Host: "codex", Root: "r", Session: id, Status: status, Role: "user", Body: "contents", TS: int64(i + 1)}
		if i == 2 {
			m.Session = "B"
		}
		batch = append(batch, m)
	}
	if _, _, err := st.CommitNative(ctx, NativeFile{Key: "f", Stamp: "ok"}, batch); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{"c", "disabled"} {
		if _, _, err := st.CommitNative(ctx, NativeFile{Key: root, Stamp: "ok"}, []NativeMessage{{UID: root, Host: "claude", Root: root, Session: "A", Status: "history", Role: "user", Body: "other source"}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.db.Exec(sharedSchema + extractionSchema + `
 INSERT INTO extraction_turns SELECT 'x',id,'s','v' FROM native_messages WHERE uid='H';
 INSERT INTO shared_proposals(` + sharedColumns + `) SELECT 'c','pending','project','project','decision','item','','','','codex','x','h','','','s','v','',id,1,1 FROM native_messages WHERE uid='I';`); err != nil {
		t.Fatal(err)
	}
	plan, err := st.PreviewHistoryClear(ctx, roots, "codex")
	if err != nil || plan.Sessions != 1 || plan.Protected != 6 || plan.Messages != 1 {
		t.Fatalf("preview=%+v err=%v", plan, err)
	}
	if _, err := st.ClearHistory(ctx, roots, "", plan.Token); !errors.Is(err, ErrHistoryClearChanged) {
		t.Fatal("broader scope", err)
	}
	if _, err := st.ClearHistory(ctx, roots, "codex", plan.Token); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := st.db.QueryRow("SELECT count(*) FROM native_messages WHERE body<>''").Scan(&n); err != nil || n != 10 {
		t.Fatal(n, err)
	}
}

func TestClearHistoryProtectsExistingAlternateCopy(t *testing.T) {
	st, ctx := historyFixture(t), t.Context()
	roots := map[string]string{"claude": "owner"}
	m := NativeMessage{Host: "claude", Root: "owner", Session: "chat", MessageID: "one", Status: "history", Role: "user", Body: "protected", TS: 1}
	save := func() {
		t.Helper()
		m.UID = config.NativeMessageUID(m.Host, config.SourceRootIdentity(m.Root), m.Session, m.Branch, m.MessageID, m.Role)
		if _, _, err := st.CommitNative(ctx, NativeFile{Key: m.Host, Stamp: "ok"}, []NativeMessage{m}); err != nil {
			t.Fatal(err)
		}
	}
	save()
	// Existing rows use the pre-clear scanner UID. A change here would
	// allow an unchanged input to enter the queue as a new message.
	if m.UID != "e37b3293a07fabc4007360ee7fd7aff4f059b2e0727b1508df1928eac884091c" {
		t.Fatal("legacy UID changed", m.UID)
	}
	preview, err := st.PreviewHistoryClear(ctx, roots, "claude")
	if err != nil || preview.Messages != 1 {
		t.Fatal(err, preview)
	}
	m.Host = config.SourceGrantID("claude", m.Root)
	m.Status = "pending"
	save()
	if _, err := st.ClearHistory(ctx, roots, "claude", preview.Token); !errors.Is(err, ErrHistoryClearChanged) {
		t.Fatal("stale preview", err)
	}
	for _, grants := range []map[string]string{roots, {m.Host: m.Root}} {
		plan, err := st.PreviewHistoryClear(ctx, grants, "claude")
		if err != nil || plan.Messages != 0 || plan.Protected != 1 || plan.Token != "" {
			t.Fatal(err, plan)
		}
		page, err := st.History(ctx, grants, HistoryFilter{})
		if err != nil || page.Total != 1 || page.Threads[0].Count != 1 {
			t.Fatal(err, page)
		}
	}
}
