package store

import (
	"errors"
	"testing"
)

func TestHistorySourcesUseLiveOriginsAndScope(t *testing.T) {
	s := historyFixture(t)
	ctx := t.Context()
	roots := map[string]string{"claude": "root"}
	commit := func(key string, rev int64, messages ...NativeMessage) {
		t.Helper()
		uids := []string{}
		for _, m := range messages {
			uids = append(uids, m.UID)
		}
		_, _, err := s.CommitNative(ctx, NativeFile{Key: key, RelativePath: key + ".jsonl", Stamp: "seen", SnapshotUIDs: uids, Revision: rev}, messages)
		if err != nil {
			t.Fatal(err)
		}
	}
	m := NativeMessage{Host: "claude", Root: "root", Session: "abc", Role: "user", Body: "hello", CWD: "p", UID: "uid", Status: "history", TS: 222}
	commit("a", 0, m)
	commit("b", 0, m)
	p, err := s.History(ctx, roots, HistoryFilter{Project: "p"})
	if err != nil || len(p.Threads) != 1 {
		t.Fatal(p, err)
	}
	thread := p.Threads[0]
	files, err := s.HistorySources(ctx, roots, thread)
	if err != nil || len(files) != 2 {
		t.Fatal(files, err)
	}
	commit("a", 1)
	files, err = s.HistorySources(ctx, roots, thread)
	if err != nil || len(files) != 1 || files[0].RelativePath != "b.jsonl" {
		t.Fatal(files, err)
	}
	if _, err = s.HistorySources(ctx, map[string]string{"claude": "other"}, thread); !errors.Is(err, ErrHistoryUnavailable) {
		t.Fatal(err)
	}
	m.UID = "another"
	m.CWD = "q"
	commit("c", 0, m)
	files, err = s.HistorySources(ctx, roots, thread)
	if err != nil || len(files) != 1 || !files[0].Restricted || files[0].RelativePath != "" {
		t.Fatal(files, err)
	}
	commit("b", 1)
	if _, err = s.HistorySources(ctx, roots, thread); !errors.Is(err, ErrHistoryUnavailable) {
		t.Fatal(err)
	}
}
func TestHistorySourcesCheckMirrorPriority(t *testing.T) {
	s := historyFixture(t)
	ctx := t.Context()
	roots := map[string]string{"cursor_ide": "ide", "cursor": "cli"}
	add := func(h string) {
		_, _, err := s.CommitNative(ctx, NativeFile{Key: h, RelativePath: h + ".jsonl", Stamp: "ok"}, []NativeMessage{{Host: h, Root: roots[h], UID: h, Session: "abc", Body: "some text", Role: "user", CWD: "x", Status: "history", TS: 1}})
		if err != nil {
			t.Fatal(err)
		}
	}
	add("cursor_ide")
	p, err := s.History(ctx, roots, HistoryFilter{Host: "cursor_ide"})
	if err != nil || len(p.Threads) != 1 {
		t.Fatal(p, err)
	}
	add("cursor")
	if _, err := s.HistorySources(ctx, roots, p.Threads[0]); !errors.Is(err, ErrHistoryUnavailable) {
		t.Fatal(err)
	}
}
