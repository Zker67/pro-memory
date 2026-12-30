package store

import (
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/historymatch"
)

func TestShortHistoryPrefersTheTopicAndReturnsOriginalPositions(t *testing.T) {
	s := historyFixture(t)
	ctx := t.Context()
	roots := map[string]string{"codex": "root"}
	var all []NativeMessage
	add := func(id, session, role, text string, ts int64) {
		all = append(all, NativeMessage{Host: "codex", Root: "root", Session: session, UID: id, CWD: "/p", Role: role, Body: text, Status: "history", TS: ts})
	}
	add("whole", "whole", "user", "缓存", 110)
	add("q", "topic", "user", "清理缓存怎么做", 100)
	add("u", "topic", "user", "保留缓存吧", 105)
	add("noise", "logs", "user", "帮忙排查日志", 199)
	for i, id := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		add(id, "logs", "assistant", "日志中的缓存记录", int64(200+i))
	}
	add("t", "title", "user", "没有提到标题内容", 170)
	add("l", "late", "user", strings.Repeat("前例", 100)+"缓存位置", 120)
	if _, _, err := s.CommitNative(ctx, NativeFile{Key: "file", Stamp: "yes"}, all); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveHistoryMetadata(ctx, "codex", "root", []SessionMetadata{{Session: "topic", Title: "缓存策略"}, {Session: "title", Title: "缓存"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.RefreshHistoryIndex(ctx); err != nil {
		t.Fatal(err)
	}
	word, _ := historymatch.New("缓存", false)
	q := HistoryRequest{Matcher: word, Limit: 8, Accept: func(_, _, _ string) bool { return true }}
	rows := compareIndex(t, s, roots, q)
	if len(rows) != 5 || rows[0].Session != "whole" || rows[1].Session != "topic" {
		t.Fatalf("rank %+v", rows)
	}
	for _, r := range rows {
		switch r.Session {
		case "late":
			if !strings.Contains(r.Snippet, "缓存位置") || r.MatchOffset != 168 {
				t.Fatal(r)
			}
		case "title":
			if !r.TitleMatch || r.HitID != 0 {
				t.Fatal(r)
			}
		}
	}
	q.Offset = 1
	q.Limit = 1
	if r := compareIndex(t, s, roots, q); len(r) != 1 || r[0].Snippet != rows[1].Snippet || r[0].HitID != rows[1].HitID {
		t.Fatal(r)
	}
	q.Offset = 0
	q.Limit = 8
	q.Role = "assistant"
	if r := compareIndex(t, s, roots, q); len(r) != 1 || r[0].Session != "logs" || r[0].Hits != 7 {
		t.Fatal(r)
	}
	q.Role = ""
	q.FromTS = 105
	q.BeforeTS = 200
	rows = compareIndex(t, s, roots, q)
	if len(rows) != 3 {
		t.Fatalf("unexpected day matches %+v", rows)
	}
	for _, r := range rows {
		if r.TitleMatch || r.Hits != 1 || r.Session == "logs" || r.Session == "topic" && r.Snippet != "保留缓存吧" {
			t.Fatal(r)
		}
	}
	q.Within = true
	q.Session = HistoryRef("codex", "root", "topic", "/p")
	q.Accept = func(_, id, _ string) bool { return id == "topic" }
	if r := compareIndex(t, s, roots, q); len(r) != 1 || len(r[0].Matches) != 1 || r[0].Matches[0].Snippet != "保留缓存吧" {
		t.Fatal(r)
	}
	q.FromTS = 150
	if r := compareIndex(t, s, roots, q); len(r) != 1 || r[0].Hits != 0 {
		t.Fatal(r)
	}
}

func TestDayFilterRejectsPairsCrossingMidnight(t *testing.T) {
	s := historyFixture(t)
	ctx := t.Context()
	roots := map[string]string{"codex": "r"}
	var turns []NativeMessage
	for i, body := range []string{"怎么导出日志", "时间戳请用 UTC"} {
		role := []string{"user", "assistant"}[i]
		turns = append(turns, NativeMessage{Host: "codex", Root: "r", Session: "same", UID: role, Role: role, CWD: "/shared", Status: "history", TS: 100 + int64(i), Body: body})
	}
	if _, _, err := s.CommitNative(ctx, NativeFile{Key: "doc", Stamp: "ok"}, turns); err != nil {
		t.Fatal(err)
	}
	if err := s.RefreshHistoryIndex(ctx); err != nil {
		t.Fatal(err)
	}
	m, _ := historymatch.New("之前怎么导出 时间戳？", false)
	q := HistoryRequest{Matcher: m, FromTS: 100, BeforeTS: 102, Accept: func(_, _, _ string) bool { return true }}
	if r := compareIndex(t, s, roots, q); len(r) != 1 || r[0].RelatedID == 0 {
		t.Fatal(r)
	}
	q.BeforeTS = 101
	if r := compareIndex(t, s, roots, q); len(r) != 0 {
		t.Fatal(r)
	}
	q.FromTS, q.BeforeTS = 101, 102
	if r := compareIndex(t, s, roots, q); len(r) != 0 {
		t.Fatal(r)
	}
}

func TestShortTermMirrorVotesAndSinceEvidence(t *testing.T) {
	r := historySummary{}
	turn := searchTurn{ts: 123, role: "user", body: "怎么使用缓存？"}
	single := r.shortBonus(turn, 1020, 12, 0)
	for range 8 {
		r.shortBonus(turn, 1020, 12, 0)
	}
	if r.userHits != 1 || single <= 0 {
		t.Fatal(r.userHits, single)
	}
	if r.shortBonus(turn, 1020, 12, 124) >= single {
		t.Fatal("older anchor not discounted")
	}
	turn.ts++
	r.shortBonus(turn, 1020, 12, 0)
	if r.userHits != 2 {
		t.Fatal("independent occurrence lost")
	}
	turn.body = "<recommended_plugins>缓存</recommended_plugins>"
	if r.shortBonus(turn, 1020, 20, 0) >= 0 {
		t.Fatal("plugin injection promoted")
	}
}

func TestHistoryTopicRanksDirectDiscussionAboveIncidentalMentions(t *testing.T) {
	s, ctx := historyFixture(t), t.Context()
	roots := map[string]string{"claude": "root"}
	var messages []NativeMessage
	add := func(id, session, role, body string) {
		messages = append(messages, NativeMessage{UID: id, Host: "claude", Root: "root", Session: session, CWD: "/p", Status: "history", Role: role, Body: body, TS: int64(len(messages) + 1)})
	}
	const prompt = "请检查 SQLite"
	add("ask", "discussion", "user", prompt)
	add("response", "discussion", "assistant", "SQLite 的配置项如下。")
	add("other", "one-off", "user", prompt)
	add("unrelated", "one-off", "assistant", "已完成其他任务。")
	add("log", "log", "user", "请检查 SQLite\n网络怎么设置？")
	add("metadata", "log", "user", "<system-reminder>SQLite</system-reminder>")
	add("notification", "log", "user", "<recommended_plugins>SQLite</recommended_plugins>")
	add("delegate", "log", "user", "使用 SQLite")
	messages[len(messages)-1].Subagent = true
	add("partial", "partial", "user", "SQLiteDriver 怎么设置？")
	if _, _, err := s.CommitNative(ctx, NativeFile{Key: "topics", Stamp: "ok"}, messages); err != nil {
		t.Fatal(err)
	}
	if err := s.RefreshHistoryIndex(ctx); err != nil {
		t.Fatal(err)
	}
	m, _ := historymatch.New("SQLite", false)
	q := HistoryRequest{Matcher: m, Accept: func(_, _, _ string) bool { return true }}
	rows := compareIndex(t, s, roots, q)
	if len(rows) != 4 || rows[0].Session != "discussion" || rows[0].Snippet != prompt || rows[0].Hits != 2 || rows[3].Session != "partial" {
		t.Fatalf("unexpected topic order %+v", rows)
	}
	q.Role = "user"
	rows = compareIndex(t, s, roots, q)
	if len(rows) != 4 || rows[0].Session != "one-off" || rows[1].Session != "discussion" || rows[2].Hits != 4 {
		t.Fatalf("assistant, delegated or injected evidence changed user ranking: %+v", rows)
	}
	q.Role = ""
	q.Matcher, _ = historymatch.New("SQLite", true)
	rows = compareIndex(t, s, roots, q)
	if len(rows) != 4 || rows[0].Session != "discussion" || rows[1].Session != "log" || rows[1].Hits != 4 ||
		rows[2].Session != "one-off" || rows[3].Session != "partial" {
		t.Fatalf("exact ranking or coverage changed: %+v", rows)
	}
}

func TestShortQuestionUsesMatchingLineAndIndependentSpeakers(t *testing.T) {
	s, ctx := historyFixture(t), t.Context()
	roots := map[string]string{"claude": "root"}
	var turns []NativeMessage
	add := func(id, session, role, text string) {
		turns = append(turns, NativeMessage{UID: id, Host: "claude", Root: "root", Session: session, Role: role,
			Status: "history", CWD: "/p", TS: int64(len(turns) + 1), Body: text})
	}
	add("direct", "topic", "user", "查看缓存")
	add("response", "topic", "assistant", "缓存已清理")
	add("other", "other", "user", "查看缓存")
	add("question", "unrelated", "user", "查看缓存\n怎么换头像？")
	add("reminder", "unrelated", "user", "<system-reminder>缓存</system-reminder>")
	add("delegate", "unrelated", "user", "查看缓存")
	turns[len(turns)-1].Subagent = true
	if _, _, err := s.CommitNative(ctx, NativeFile{Key: "claude", Stamp: "ok"}, turns); err != nil {
		t.Fatal(err)
	}
	if err := s.RefreshHistoryIndex(ctx); err != nil {
		t.Fatal(err)
	}
	m, _ := historymatch.New("缓存", false)
	q := HistoryRequest{Matcher: m, Accept: func(_, _, _ string) bool { return true }}
	rows := compareIndex(t, s, roots, q)
	if len(rows) != 3 || rows[0].Session != "topic" || rows[1].Session != "other" || rows[2].Hits != 3 {
		t.Fatalf("unrelated question or copied prompt displaced direct discussion: %+v", rows)
	}
	q.Role = "user"
	rows = compareIndex(t, s, roots, q)
	if len(rows) != 3 || rows[0].Session != "other" || rows[1].Session != "topic" || rows[2].Session != "unrelated" {
		t.Fatalf("excluded response affected user-only ranking: %+v", rows)
	}
}

func TestTechnicalWordKeepsEvidenceFromPartialTitle(t *testing.T) {
	s, ctx := historyFixture(t), t.Context()
	roots := map[string]string{"claude": "root"}
	var turns []NativeMessage
	for i, id := range []string{"subject", "incidental", "standalone"} {
		body := "请检查 SQLiteDriver"
		if id == "standalone" {
			body = "请检查 SQLite"
		}
		turns = append(turns, NativeMessage{UID: id, Host: "claude", Root: "root", Session: id, Role: "user", Status: "history", CWD: "/p", TS: int64(i + 1), Body: body})
	}
	if _, _, err := s.CommitNative(ctx, NativeFile{Key: "title", Stamp: "ok"}, turns); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveHistoryMetadata(ctx, "claude", "root", []SessionMetadata{{Session: "subject", Title: "SQLiteDriver 文档"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.RefreshHistoryIndex(ctx); err != nil {
		t.Fatal(err)
	}
	m, _ := historymatch.New("SQLite", false)
	rows := compareIndex(t, s, roots, HistoryRequest{Matcher: m, Accept: func(_, _, _ string) bool { return true }})
	if len(rows) != 3 || rows[0].Session != "standalone" || rows[1].Session != "subject" || !rows[1].TitleMatch || rows[2].Session != "incidental" {
		t.Fatalf("standalone term and supporting partial title not balanced: %+v", rows)
	}
}

func TestShortTermKeepIndependentTurnWithInheritedMatch(t *testing.T) {
	s := historyFixture(t)
	ctx := t.Context()
	roots := map[string]string{"claude": "root"}
	var msgs []NativeMessage
	add := func(id, session, body string, child bool) {
		msgs = append(msgs, NativeMessage{UID: id, Host: "claude", Root: "root", Session: session, Role: "user", CWD: "/p", Body: body, TS: int64(len(msgs) + 1), Subagent: child, Status: "history"})
	}
	add("1", "main", "缓存", false)
	add("2", "a", "缓存", true)
	add("3", "a", "怎么清理缓存？", false)
	add("4", "b", "缓存何时过期？", false)
	add("5", "b", "缓存", true)
	add("6", "copy", "缓存", true)
	add("7", "self", "标签", false)
	add("8", "self", "标签", true)
	if _, _, err := s.CommitNative(ctx, NativeFile{Key: "doc", Stamp: "ok"}, msgs); err != nil {
		t.Fatal(err)
	}
	if err := s.RefreshHistoryIndex(ctx); err != nil {
		t.Fatal(err)
	}
	m, _ := historymatch.New("缓存", false)
	q := HistoryRequest{Matcher: m, Accept: func(_, _, _ string) bool { return true }}
	rows := compareIndex(t, s, roots, q)
	want := map[string]string{"main": "缓存", "a": "怎么清理缓存？", "b": "缓存何时过期？"}
	if len(rows) != len(want) {
		t.Fatal(rows)
	}
	for _, r := range rows {
		if r.Snippet != want[r.Session] || r.Session == "main" && r.Collapsed != 1 {
			t.Fatal(r)
		}
		delete(want, r.Session)
	}
	q.IncludeDuplicates = true
	if all := compareIndex(t, s, roots, q); len(all) != 4 {
		t.Fatal(all)
	}
	q.IncludeDuplicates = false
	q.Matcher, _ = historymatch.New("标签", false)
	if self := compareIndex(t, s, roots, q); len(self) != 1 || self[0].Collapsed != 0 {
		t.Fatal(self)
	}
}
