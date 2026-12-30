package store

import (
	"errors"
	"testing"
)

func TestAgentWindowTitleFollowsVisibilitySnapshot(t *testing.T) {
	ctx, s := t.Context(), historyFixture(t)
	roots := map[string]string{"alma": "root"}
	file := NativeFile{Key: "thread", Stamp: "complete"}
	write := func(messages ...NativeMessage) {
		t.Helper()
		file.SnapshotUIDs = []string{}
		for i := range messages {
			m := &messages[i]
			m.Host, m.Root, m.Session, m.Status = "alma", "root", "s", "history"
			if m.CWD == "" {
				m.CWD = "/work"
			}
			file.SnapshotUIDs = append(file.SnapshotUIDs, m.UID)
		}
		if _, _, err := s.CommitNative(ctx, file, messages); err != nil {
			t.Fatal(err)
		}
		file.Revision++
	}
	old := NativeMessage{UID: "a", TS: 1, Role: "user", Body: "withdrawn question"}
	answer := NativeMessage{UID: "b", TS: 2, Role: "assistant", Body: "still visible"}
	write(old, answer)
	if err := s.RefreshHistoryIndex(ctx); err != nil {
		t.Fatal(err)
	}
	rows, _, err := s.AgentHistory(ctx, roots, HistoryRequest{PromptsOnly: true, Accept: func(_, _, dir string) bool { return dir == "/work" }})
	if err != nil || len(rows) != 1 || rows[0].Title != old.Body {
		t.Fatalf("initial resolution: %+v, %v", rows, err)
	}
	// Keep using the original reference while a scanner finishes each new
	// snapshot in between resolution and the page read.
	stale := rows[0].HistoryThread
	check := func(prompts bool, offset, total int, wantTitle, wantBody string) {
		t.Helper()
		page, title, err := s.AgentWindow(ctx, roots, stale, 0, offset, 1, 0, prompts)
		if err != nil || title != wantTitle || page.Total != total || page.Offset != min(total, offset) {
			t.Fatalf("prompts=%v title=%q page=%+v err=%v", prompts, title, page, err)
		}
		if wantBody == "" && len(page.Messages) != 0 || wantBody != "" && (len(page.Messages) != 1 || page.Messages[0].Body != wantBody) {
			t.Fatalf("expected body %q, got %+v", wantBody, page)
		}
	}
	write(answer)
	check(true, 3, 0, "", "")
	check(false, 0, 1, answer.Body, answer.Body)

	task := NativeMessage{UID: "task", TS: 3, Role: "user", Subagent: true, Body: "delegated"}
	first := NativeMessage{UID: "first", TS: 4, Role: "user", Body: "first\n  visible"}
	last := NativeMessage{UID: "last", TS: 5, Role: "user", Body: "second visible"}
	write(answer, task, first, last)
	check(true, 1, 2, "first visible", last.Body)
	check(true, 9, 2, "first visible", "")
	check(false, 0, 4, task.Body, answer.Body)
	if err := s.SaveHistoryMetadata(ctx, "alma", "root", []SessionMetadata{{Session: "s", Title: "native"}}); err != nil {
		t.Fatal(err)
	}
	check(true, 1, 2, "native", last.Body)
	stale.Title = "native"
	other := NativeMessage{UID: "other", TS: 1, Role: "user", Body: "another project", CWD: "/private"}
	write(answer, first, last, other)
	check(true, 1, 2, "first visible", last.Body)
	check(false, 0, 3, "first visible", answer.Body)
	if _, title, err := s.AgentWindow(ctx, map[string]string{"alma": "revoked"}, stale, 0, 0, 1, 0, true); !errors.Is(err, ErrHistoryUnavailable) || title != "" {
		t.Fatalf("changed grant yielded %q, %v", title, err)
	}
	write(other)
	if _, title, err := s.AgentWindow(ctx, roots, stale, 0, 0, 1, 0, true); !errors.Is(err, ErrHistoryUnavailable) || title != "" {
		t.Fatalf("vanished projection yielded %q, %v", title, err)
	}
}
