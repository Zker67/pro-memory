package store

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/historymatch"
)

func TestHistoryCopiesRespectVisibleParentScopeAndRole(t *testing.T) {
	s, ctx := historyFixture(t), t.Context()
	roots := map[string]string{"codex": "root", "claude": "other"}
	var turns []NativeMessage
	add := func(id, host, dir, role string, child bool) {
		turns = append(turns, NativeMessage{UID: id, Session: id, Host: host, Root: roots[host],
			CWD: dir, Role: role, Subagent: child, TS: 100, Status: "history", Body: "复查同一条消息"})
	}
	add("first", "codex", "/p", "user", false)
	add("copy", "codex", "/p", "user", true)
	add("second", "codex", "/p", "user", false)
	add("answer", "codex", "/p", "assistant", true)
	add("another-dir", "codex", "/elsewhere", "user", true)
	add("another-host", "claude", "/p", "user", true)
	add("unauthorized", "codex", "/secret", "user", false)
	if _, _, err := s.CommitNative(ctx, NativeFile{Key: "copies", Stamp: "done"}, turns); err != nil {
		t.Fatal(err)
	}
	if err := s.RefreshHistoryIndex(ctx); err != nil {
		t.Fatal(err)
	}
	m, _ := historymatch.New("复查", false)
	q := HistoryRequest{Matcher: m, Accept: func(_, _, d string) bool { return d != "/secret" }}
	got := compareIndex(t, s, roots, q)
	if len(got) != 5 {
		t.Fatalf("lost a distinct parent, role or directory: %+v", got)
	}
	for _, hit := range got {
		if hit.Session == "copy" || hit.Session == "unauthorized" || (hit.Session == "second") != (hit.Collapsed == 1) {
			t.Fatalf("incorrect parent or leaked copy: %+v", hit)
		}
	}
	q.IncludeDuplicates = true
	if got := compareIndex(t, s, roots, q); len(got) != 6 {
		t.Fatalf("expanded results: %+v", got)
	}
}

func TestHistoryAdjacentSeedOrderAndWindow(t *testing.T) {
	s, ctx := historyFixture(t), t.Context()
	roots := map[string]string{"codex": "root"}
	var turns []NativeMessage
	add := func(role, body string) {
		id := fmt.Sprint(len(turns))
		turns = append(turns, NativeMessage{UID: id, MessageID: id, Host: "codex", Root: "root", CWD: "/p",
			Session: "s", Role: role, TS: 100, Body: body, Status: "history"})
	}
	// Ties on the timestamp must use message IDs in both directions. Each
	// seed at the end is invalid because the nearest turn has the same role.
	add("user", "早先怎么导出日志")
	add("assistant", "旧时间戳使用 UTC")
	add("user", "后来怎么导出日志")
	add("assistant", "新时间戳使用 UTC")
	add("user", "时间戳怎么处理")
	add("assistant", "可以直接导出")
	add("assistant", "没有相关内容")
	add("assistant", "时间戳错误的回答")
	if _, _, err := s.CommitNative(ctx, NativeFile{Key: "pairs", Stamp: "done"}, turns); err != nil {
		t.Fatal(err)
	}
	if err := s.RefreshHistoryIndex(ctx); err != nil {
		t.Fatal(err)
	}
	m, _ := historymatch.New("之前怎么导出 时间戳？", false)
	q := HistoryRequest{Matcher: m, Accept: func(_, _, _ string) bool { return true }}
	got := compareIndex(t, s, roots, q)
	if len(got) != 1 || got[0].RelatedID == 0 || !strings.Contains(got[0].Snippet, "时间戳怎么处理") {
		t.Fatalf("newest forward pair: %+v", got)
	}
	q.Session, q.Within, q.Limit, q.Offset = HistoryRef("codex", "root", "s", "/p"), true, 1, 1
	got = compareIndex(t, s, roots, q)
	if len(got) != 1 || got[0].Hits != 3 || len(got[0].Matches) != 1 || got[0].Matches[0].RelatedID == 0 ||
		!strings.Contains(got[0].Matches[0].Snippet, "后来怎么导出日志") {
		t.Fatalf("chronological related page: %+v", got)
	}
	var direct []NativeMessage
	for i := range 6 {
		m := turns[0]
		m.UID, m.MessageID, m.TS = fmt.Sprint(100+i), fmt.Sprint(100+i), 120
		m.Body = fmt.Sprintf("直接命中 %d 导出 时间戳", i)
		direct = append(direct, m)
	}
	if _, _, err := s.CommitNative(ctx, NativeFile{Key: "direct", Stamp: "done"}, direct); err != nil {
		t.Fatal(err)
	}
	if err := s.RefreshHistoryIndex(ctx); err != nil {
		t.Fatal(err)
	}
	q.Offset, q.Limit = 3, 2
	got = compareIndex(t, s, roots, q)
	if len(got) != 1 || got[0].Hits != len(direct) || len(got[0].Matches) != 2 || got[0].Matches[0].RelatedID != 0 ||
		got[0].Matches[0].Snippet != direct[3].Body || got[0].Matches[1].Snippet != direct[4].Body {
		t.Fatalf("direct results must replace earlier pairs before pagination: %+v", got)
	}
}
