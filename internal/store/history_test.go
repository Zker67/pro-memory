package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func historyFixture(t testing.TB) *Store {
	t.Helper()
	home := t.TempDir()
	st, err := Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestHistoryScopeOrderingAndNavigation(t *testing.T) {
	st := historyFixture(t)
	ctx := t.Context()
	roots := map[string]string{"codex": "new", "claude": "root2"}
	makeMessage := func(uid, role, cwd, body string, ts int64) NativeMessage {
		return NativeMessage{UID: uid, Host: "codex", Root: "new", Session: "session", Role: role, TS: ts, Body: body, CWD: cwd, Status: "pending"}
	}
	commit := func(key, path string, input ...NativeMessage) {
		t.Helper()
		if _, _, err := st.CommitNative(ctx, NativeFile{Key: key, RelativePath: path, Stamp: "ok"}, input); err != nil {
			t.Fatal(err)
		}
	}
	project, other := "/dev/main/app", "/test/main/app"
	first := makeMessage("first", "user", project, "跨端搜索与历史回放", 2)
	reply := makeMessage("reply", "assistant", project, strings.Repeat("继续测试", 60)+"导出 foo_v1.go", 3)
	reply.Parent, reply.Branch = "first", "left"
	// Import a later volume before the beginning of the session.
	commit("main", "sessions/main.jsonl", reply,
		makeMessage("again", "user", project, "导出真的好用吗？", 4),
		makeMessage("context", "assistant", project, "单独查看", 4),
		makeMessage("other", "user", other, "导出到另一个项目", 5))
	commit("archive", `archived_sessions\a.jsonl`, first, reply)
	alt := makeMessage("claude", "user", other, "导出操作", 10)
	alt.Host, alt.Root = "claude", "root2"
	commit("claude", "active/session", alt)
	alt.UID, alt.Host, alt.Root, alt.CWD, alt.Body = "hidden", "codex", "old", "/secret", "secret"
	commit("hidden", "session", alt)
	unassigned := makeMessage("unknown", "assistant", "", "没有工作区", 7)
	unassigned.Session, unassigned.Status = "other", "unassigned"
	commit("other", "misc", unassigned)

	run := func(f HistoryFilter) HistoryPage {
		t.Helper()
		p, err := st.History(ctx, roots, f)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	before, err := st.NativePending()
	if err != nil {
		t.Fatal(err)
	}
	p := run(HistoryFilter{Query: "导出", Limit: 1})
	if p.Total != 2 || len(p.Threads) != 1 || p.Threads[0].Host != "claude" || !slices.Equal(p.Projects, []string{project, other, HistoryUnassigned}) {
		t.Fatalf("search scope and pagination: %+v", p)
	}
	p = run(HistoryFilter{Query: "导出", Offset: 1})
	if len(p.Threads) != 1 {
		t.Fatalf("second page: %+v", p)
	}
	thread := p.Threads[0]
	if thread.FirstTS != 2 || thread.LastTS != 5 || thread.Count != 5 || thread.Hits != 3 || thread.HitID == 0 || thread.Title != first.Body ||
		!strings.Contains(thread.Snippet, "导出 foo_v1.go") || len([]rune(thread.Snippet)) > 181 || !thread.Archived {
		t.Fatalf("chronology, hit, mirror or archive: %+v", thread)
	}
	for _, tc := range []struct {
		f     HistoryFilter
		count int
	}{
		{HistoryFilter{Query: "secret"}, 0},
		{HistoryFilter{Query: "Foo_V1.go"}, 1},
		{HistoryFilter{Query: "foo%v1.go"}, 0},
		{HistoryFilter{Query: "' OR 1=1 --"}, 0},
		{HistoryFilter{Host: "x"}, 0},
		{HistoryFilter{Host: "codex", Archive: "active"}, 1},
		{HistoryFilter{Host: "codex", Archive: "archived"}, 1},
		{HistoryFilter{Project: HistoryUnassigned}, 1},
		{HistoryFilter{Since: 8}, 1},
		{HistoryFilter{Since: 5, Project: project}, 0},
		{HistoryFilter{Project: other, Query: "历史"}, 0},
	} {
		if got := run(tc.f); got.Total != tc.count {
			t.Fatalf("filter %+v: expected %d, got %+v", tc.f, tc.count, got)
		}
	}
	if got := run(HistoryFilter{Sort: "created", Asc: true}); got.Threads[0].FirstTS != 2 {
		t.Fatalf("created sort: %+v", got)
	}
	if got := run(HistoryFilter{Sort: "messages"}); got.Threads[0].Count != 5 {
		t.Fatalf("size sort: %+v", got)
	}
	get := func(th HistoryThread, anchor int64, offset, limit int) Transcript {
		t.Helper()
		page, err := st.Transcript(ctx, roots, th, "导出", anchor, offset, limit)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	one := get(thread, thread.HitID, 0, 1)
	if one.Total != 5 || one.Offset != 1 || one.HitIndex != 1 || one.Hits != 3 || one.PrevHit != 0 || one.NextHit == 0 ||
		len(one.Messages) != 1 || !one.Messages[0].Match || one.Messages[0].Body != reply.Body || one.Messages[0].Branch != "left" || one.Messages[0].Parent != "first" {
		t.Fatalf("first hit: %+v", one)
	}
	two := get(thread, one.NextHit, 0, 2)
	if two.Offset != 2 || two.HitIndex != 2 || two.PrevHit != thread.HitID || two.NextHit == 0 || two.Messages[1].Match {
		t.Fatalf("second hit: %+v", two)
	}
	gap := get(thread, 0, 3, 1)
	if gap.HitIndex != 0 || gap.PrevHit != one.NextHit || gap.NextHit != two.NextHit {
		t.Fatalf("reading context: %+v", gap)
	}
	scoped := run(HistoryFilter{Query: "导出", Project: project}).Threads[0]
	if got := get(scoped, 0, 0, 50); got.Total != 4 || got.Hits != 2 {
		t.Fatalf("project-filtered transcript: %+v", got)
	}
	if _, err := st.Transcript(ctx, roots, scoped, "", two.NextHit, 0, 4); !errors.Is(err, ErrHistoryUnavailable) {
		t.Fatalf("foreign anchor: %v", err)
	}
	if n, err := st.NativePending(); err != nil || n != before {
		t.Fatalf("browsing consumed work: %d vs %d, %v", n, before, err)
	}
	var jobs int
	if err := st.db.QueryRow("SELECT count(*) FROM sync_jobs").Scan(&jobs); err != nil || jobs != 0 {
		t.Fatalf("browsing created jobs: %d %v", jobs, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := st.History(cancelled, roots, HistoryFilter{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
}

func TestHistoryExplicitArchiveAndBranchNavigation(t *testing.T) {
	st := historyFixture(t)
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "archived_sessions")
	roots := map[string]string{"codex": dir}
	var input []NativeMessage
	for _, m := range []struct{ key, parent, status, project string }{
		{"withdrawn", "", "withdrawn", "/private"},
		{"first", "", "history", "/work"},
		{"reply", "first", "history", "/work"},
		{"branch", "first", "history", "/work"},
		{"fork", "first", "history", "/elsewhere"},
		{"other", "withdrawn", "history", "/elsewhere"},
		{"cross", "first", "history", "/elsewhere"},
	} {
		input = append(input, NativeMessage{
			UID: m.key, MessageID: m.key, Parent: m.parent, Host: "codex", Root: dir,
			Session: "rollout", Role: "user", CWD: m.project, TS: int64(len(input) + 1),
			Body: m.key, Status: m.status,
		})
	}
	if _, _, err := st.CommitNative(ctx, NativeFile{Key: "f", RelativePath: "old.jsonl", Stamp: "ok"}, input); err != nil {
		t.Fatal(err)
	}
	list, err := st.History(ctx, roots, HistoryFilter{Archive: "archived"})
	if err != nil || list.Total != 1 || list.Threads[0].Title != "first" || list.Threads[0].Count != 6 || slices.Contains(list.Projects, "/private") {
		t.Fatalf("archived/withdrawn list: %+v %v", list, err)
	}
	thread := list.Threads[0]
	page, err := st.Transcript(ctx, roots, thread, "withdrawn", 0, 0, 10)
	if err != nil || page.Total != 6 || page.Hits != 0 || page.Messages[1].ParentID != 0 || page.Messages[2].ParentID != page.Messages[0].ID || page.Messages[4].ParentID != 0 {
		t.Fatalf("branch links: %+v %v", page, err)
	}
	scoped, err := st.History(ctx, roots, HistoryFilter{Project: "/elsewhere", Query: "cross"})
	if err != nil || scoped.Total != 1 {
		t.Fatalf("scoped history: %+v %v", scoped, err)
	}
	page, err = st.Transcript(ctx, roots, scoped.Threads[0], "cross", scoped.Threads[0].HitID, 0, 10)
	if err != nil || len(page.Messages) != 1 || page.Messages[0].ParentID != 0 {
		t.Fatalf("hidden parent: %+v %v", page, err)
	}
	if _, err := st.db.Exec("UPDATE native_messages SET status='withdrawn'"); err != nil {
		t.Fatal(err)
	}
	if page, err := st.Transcript(ctx, roots, thread, "", 0, 0, 10); !errors.Is(err, ErrHistoryUnavailable) || page.Total != 0 {
		t.Fatalf("withdrawn selection: %+v %v", page, err)
	}
}

func BenchmarkHistory(b *testing.B) {
	st := historyFixture(b)
	ctx := b.Context()
	roots := map[string]string{"codex": "one", "claude": "two"}
	for s := range 500 {
		host := []string{"claude", "codex"}[s%2]
		id := fmt.Sprint(s)
		input := make([]NativeMessage, 40)
		for i := range input {
			body := strings.Repeat("合成消息 myproject/feature.go 原文与技术说明，保留过滤条件。", 6)
			if i == 20 && s%5 == 0 {
				body += "索引"
			}
			input[i] = NativeMessage{UID: fmt.Sprintf("%d-%d", s, i), Host: host, Root: roots[host], Session: id, Role: []string{"user", "assistant"}[i%2], TS: int64(100*s + i), CWD: fmt.Sprintf("/project/%d", s%20), Body: body, Status: "history"}
		}
		if _, _, err := st.CommitNative(ctx, NativeFile{Key: id, RelativePath: id, Stamp: "ok"}, input); err != nil {
			b.Fatal(err)
		}
	}
	for name, q := range map[string]string{"recent": "", "short_CJK": "索引", "filename": "Feature.go"} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				p, err := st.History(ctx, roots, HistoryFilter{Query: q, Limit: 30})
				if err != nil || len(p.Threads) != 30 {
					b.Fatalf("search: %d %v", len(p.Threads), err)
				}
			}
		})
	}
}

func BenchmarkHistoryTranscript(b *testing.B) {
	st := historyFixture(b)
	ctx := b.Context()
	roots := map[string]string{"codex": "one"}
	for batch := range 50 {
		input := make([]NativeMessage, 40)
		for i := range input {
			n := 40*batch + i
			body := strings.Repeat("长会话中的测试片段，保持角色、顺序和分页。", 8)
			if n%100 == 0 {
				body += "索引"
			}
			input[i] = NativeMessage{UID: fmt.Sprint(n), Host: "codex", Root: "one", Session: "long",
				MessageID: fmt.Sprint(n), Parent: fmt.Sprint(n - 1), Role: []string{"user", "assistant"}[i%2],
				TS: int64(n), CWD: "/work", Body: body, Status: "history",
			}
		}
		if _, _, err := st.CommitNative(ctx, NativeFile{Key: fmt.Sprint(batch), Stamp: "ok"}, input); err != nil {
			b.Fatal(err)
		}
	}
	p, err := st.History(ctx, roots, HistoryFilter{Query: "索引"})
	if err != nil || p.Total != 1 {
		b.Fatalf("thread: %+v %v", p, err)
	}
	for b.Loop() {
		t, err := st.Transcript(ctx, roots, p.Threads[0], "索引", 0, 1200, 20)
		if err != nil || t.HitIndex != 13 || t.Hits != 20 || t.Total != 2000 || len(t.Messages) != 20 || t.PrevHit == 0 || t.NextHit == 0 {
			b.Fatalf("transcript: %+v %v", t, err)
		}
	}
}
