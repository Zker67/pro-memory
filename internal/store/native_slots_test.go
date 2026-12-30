package store

import (
	"errors"
	"github.com/Zker67/pro-memory/internal/historymatch"
	"slices"
	"testing"
)

func TestNativeAlternativeSources(t *testing.T) {
	for _, pair := range nativeSlots {
		t.Run(pair.primary, func(t *testing.T) {
			ctx := t.Context()
			st := historyFixture(t)
			primary, secondary := pair.primary, pair.fallback
			roots := map[string]string{primary: "current", secondary: "legacy"}
			legacy := map[string]string{secondary: "legacy"}
			main := map[string]string{primary: "current"}
			makeRow := func(host, key, session, text string) NativeMessage {
				return NativeMessage{UID: key, MessageID: key, Host: host, Root: roots[host], Session: session, Role: "user", TS: 30, CWD: "/" + host, Body: text, Status: "pending"}
			}
			write := func(f NativeFile, rows ...NativeMessage) {
				t.Helper()
				if _, _, err := st.CommitNative(ctx, f, rows); err != nil {
					t.Fatal(err)
				}
			}
			list := func(grants map[string]string, filter HistoryFilter, want int) HistoryPage {
				t.Helper()
				page, err := st.History(ctx, grants, filter)
				if err != nil || page.Total != want || len(page.Threads) != want {
					t.Fatalf("filter %+v: %+v %v", filter, page, err)
				}
				return page
			}
			next := func(grants map[string]string, want int) []NativeMessage {
				t.Helper()
				if n, err := st.NativePendingFor(grants); err != nil || int(n) != want {
					t.Fatalf("count %d want %d %v", n, want, err)
				}
				b, err := st.NativeBatch(grants, 10, 0)
				if err != nil || len(b) != want {
					t.Fatalf("batch %+v want %d %v", b, want, err)
				}
				if rows, err := st.ListNativePendingFor(grants, 10); err != nil || len(rows) != want {
					t.Fatalf("pending %+v %v", rows, err)
				}
				return b
			}
			f := NativeFile{Key: "old", Stamp: "done"}
			write(f, makeRow(secondary, "x", "same", "old variant"), makeRow(secondary, "y", "same", "repeated"), makeRow(secondary, "z", "other", "only legacy"))
			selection := list(roots, HistoryFilter{Query: "variant"}, 1).Threads[0]
			before := next(roots, 3)
			beforeLegacyOnly := next(legacy, 3)
			first := makeRow(primary, "a", "same", "new variant")
			first.MessageID = "x"
			repeat := makeRow(primary, "b", "same", "repeated")
			repeat.TS = 31
			f = NativeFile{Key: "main", Stamp: "done", SnapshotUIDs: []string{"a", "b"}}
			write(f, first, repeat)
			if err := st.StageNativeJobs(nil, before); !errors.Is(err, ErrNativeConflict) {
				t.Fatalf("stale fallback accepted: %v", err)
			}
			if _, err := st.Transcript(ctx, roots, selection, "", 0, 0, 10); !errors.Is(err, ErrHistoryUnavailable) {
				t.Fatalf("stale transcript visible: %v", err)
			}
			if text, err := st.Transcript(ctx, legacy, selection, "", 0, 0, 10); err != nil || text.Total != 2 {
				t.Fatalf("fallback not restored: %+v %v", text, err)
			}
			list(roots, HistoryFilter{}, 2)
			list(roots, HistoryFilter{Host: primary}, 1)
			list(roots, HistoryFilter{Host: secondary}, 1)
			list(roots, HistoryFilter{Query: "old variant"}, 0)
			list(roots, HistoryFilter{Host: secondary, Query: "old variant", Project: "/" + secondary}, 0)
			list(roots, HistoryFilter{Query: "new variant", Project: "/" + primary}, 1)
			list(map[string]string{primary: "other-root", secondary: "legacy"}, HistoryFilter{Query: "old variant"}, 1)
			page := list(roots, HistoryFilter{Host: secondary, Query: "legacy"}, 1)
			if !slices.Equal(page.Projects, []string{"/" + secondary}) {
				t.Fatalf("projects %+v", page.Projects)
			}
			rows := next(roots, 3)
			if counts, err := st.SourceCounts(roots); err != nil || counts[primary].Pending != 2 || counts[secondary].Pending != 1 {
				t.Fatalf("status %+v %v", counts, err)
			}
			for _, m := range rows {
				if m.Host == secondary && m.Session == "same" {
					t.Fatalf("wrong source: %+v", m)
				}
			}
			f.Revision++
			f.SnapshotUIDs = []string{}
			write(f)
			list(roots, HistoryFilter{Query: "old variant"}, 1)
			list(roots, HistoryFilter{Query: "new variant"}, 0)
			next(roots, 3)
			f.Revision++
			f.SnapshotUIDs = []string{"a", "b"}
			write(f, first, repeat)
			list(roots, HistoryFilter{Query: "old variant"}, 0)
			if err := st.StageNativeJobs([]SyncJob{{Source: "native", Messages: []byte("one")}}, next(roots, 3)); err != nil {
				t.Fatal(err)
			}
			next(legacy, 0)
			next(main, 0)
			if err := st.StageNativeJobs(nil, beforeLegacyOnly[:1]); !errors.Is(err, ErrNativeConflict) {
				t.Fatalf("duplicate claim: %v", err)
			}
			// A second identical turn must survive the switch of grant.
			write(NativeFile{Key: "more", Stamp: "done"}, makeRow(secondary, "second", "same", "repeated"))
			if got := next(legacy, 1); got[0].Body != "repeated" {
				t.Fatalf("wrong repeat %+v", got)
			}
			if n, _, _, err := st.JobCounts(); err != nil || n != 1 {
				t.Fatalf("duplicate jobs: %d, %v", n, err)
			}
		})
	}
}

func TestNativeAlternativeLatePrimary(t *testing.T) {
	for _, pair := range nativeSlots {
		t.Run(pair.primary, func(t *testing.T) {
			ctx := t.Context()
			st := historyFixture(t)
			roots := map[string]string{pair.primary: "main", pair.fallback: "mirror"}
			add := func(host, uid string) {
				row := NativeMessage{UID: uid, MessageID: uid, Host: host, Root: roots[host], Session: "same", Role: "assistant", TS: 90, Body: "shared", Status: "pending"}
				if _, _, err := st.CommitNative(ctx, NativeFile{Key: uid, Stamp: "ok"}, []NativeMessage{row}); err != nil {
					t.Fatal(err)
				}
			}
			add(pair.fallback, "secondary")
			early, err := st.NativeBatch(map[string]string{pair.fallback: "mirror"}, 10, 0)
			if err != nil || len(early) != 1 {
				t.Fatal(err)
			}
			add(pair.primary, "primary")
			main, err := st.NativeBatch(roots, 10, 0)
			if err != nil || len(main) != 1 || main[0].Host != pair.primary {
				t.Fatal(err)
			}
			if err := st.StageNativeJobs(nil, early); err != nil {
				t.Fatal(err)
			}
			if err := st.StageNativeJobs(nil, main); !errors.Is(err, ErrNativeConflict) {
				t.Fatalf("accepted concurrent claim: %v", err)
			}
			if n, err := st.NativePendingFor(map[string]string{pair.primary: "main"}); err != nil || n != 0 {
				t.Fatalf("reopened after revocation: %d %v", n, err)
			}
			add(pair.primary, "future")
			if n, err := st.NativePendingFor(roots); err != nil || n != 1 {
				t.Fatalf("new turn suppressed: %d %v", n, err)
			}
		})
	}
}

func TestReadMirrorOnlyByRequest(t *testing.T) {
	for _, pair := range nativeSlots {
		t.Run(pair.primary, func(t *testing.T) {
			ctx := t.Context()
			s := historyFixture(t)
			roots := map[string]string{pair.primary: "file", pair.fallback: "ide"}
			const key = "separate-turn"
			for _, host := range []string{pair.primary, pair.fallback} {
				row := NativeMessage{Host: host, Root: roots[host], UID: host, Session: "same", Role: "user", TS: 100, CWD: "/same", Body: "shared", Status: "pending"}
				batch := []NativeMessage{row}
				if host == pair.fallback {
					row.UID = key
					row.Body = key
					row.TS++
					batch = append(batch, row)
				}
				if _, _, err := s.CommitNative(ctx, NativeFile{Key: host, RelativePath: host + ".jsonl", Stamp: "ok"}, batch); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.RefreshHistoryIndex(ctx); err != nil {
				t.Fatal(err)
			}
			m, err := historymatch.New(key, true)
			if err != nil {
				t.Fatal(err)
			}
			q := HistoryRequest{Host: pair.fallback, Limit: 10, Matcher: m, Accept: func(_, _, d string) bool { return d == "/same" }}
			if hits := compareIndex(t, s, roots, q); len(hits) != 0 {
				t.Fatal("default view revealed mirror")
			}
			q.IncludeMirrors = true
			rows := compareIndex(t, s, roots, q)
			if len(rows) != 1 || !rows[0].IncludeMirrors || rows[0].HitID == 0 {
				t.Fatal("missing expanded search result")
			}
			agent := rows[0].HistoryThread
			window, _, err := s.AgentWindow(ctx, roots, agent, agent.HitID, 0, 1, 0, false)
			if err != nil || len(window.Messages) != 1 || window.Messages[0].Body != key {
				t.Fatal("mirror read-back", err)
			}
			q.Accept = func(_, _, _ string) bool { return false }
			if hits := compareIndex(t, s, roots, q); len(hits) != 0 {
				t.Fatal("scope bypass")
			}
			page, err := s.History(ctx, roots, HistoryFilter{IncludeMirrors: true, Query: key, Project: "/same"})
			if err != nil || !page.MirrorSources || page.Total != 1 || page.HostCounts[pair.fallback] != 1 || !page.Threads[0].IncludeMirrors {
				t.Fatal(page, err)
			}
			th := page.Threads[0]
			if tx, err := s.Transcript(ctx, roots, th, "", 0, 0, 10); err != nil || tx.Total != 2 {
				t.Fatal("transcript unreachable", err)
			}
			if err := s.SetHistoryFlags(ctx, roots, th, true, true); err != nil {
				t.Fatal(err)
			}
			if pending, err := s.NativeBatch(roots, 10, 0); err != nil || len(pending) != 1 || pending[0].Host != pair.primary {
				t.Fatal("view changed dispatch", err)
			}
			roots[pair.fallback] = "switched"
			if _, err := s.Transcript(ctx, roots, th, "", 0, 0, 10); !errors.Is(err, ErrHistoryUnavailable) {
				t.Fatal("former account still readable", err)
			}
			if _, _, err := s.AgentWindow(ctx, roots, agent, agent.HitID, 0, 1, 0, false); !errors.Is(err, ErrHistoryUnavailable) {
				t.Fatal("stale reference", err)
			}
		})
	}
}
