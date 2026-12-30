package store

import (
	"testing"

	"github.com/Zker67/pro-memory/internal/historymatch"
)

func TestHistoryPromptSearchIndexParity(t *testing.T) {
	ctx := t.Context()
	s := historyFixture(t)
	roots := map[string]string{"codex": "root"}
	rows := []NativeMessage{
		{UID: "fork", Owner: "other", Role: "user", Body: "查找 继承"},
		{UID: "task", Subagent: true, Role: "user", Body: "查找 派发"},
		{UID: "acp", Owner: "alma:other", Role: "user", Body: "查找 转发"},
		{UID: "mine", Owner: "s", Role: "user", Body: "查找 我的内容"},
		{UID: "agent", Role: "assistant", Body: "查找 回答"},
		{UID: "new", Role: "user", Body: "查找 当前分支", Branch: "side"},
		{UID: "q", Role: "user", Body: "怎么导出日志"},
		{UID: "a", Role: "assistant", Body: "时间戳请用 UTC", Parent: "q"},
	}
	for i := range rows {
		m := &rows[i]
		m.Host, m.Session, m.Root, m.MessageID = "codex", "s", "root", m.UID
		m.CWD, m.TS, m.Status = "/work", int64(10+i), "history"
	}
	if _, _, err := s.CommitNative(ctx, NativeFile{Key: "fixture", Stamp: "ok"}, rows); err != nil {
		t.Fatal(err)
	}
	if err := s.RefreshHistoryIndex(ctx); err != nil {
		t.Fatal(err)
	}
	q := HistoryRequest{PromptsOnly: true, IncludeDuplicates: true, Accept: func(_, _, _ string) bool { return true }}
	q.Matcher, _ = historymatch.New("查找", false)
	hits := compareIndex(t, s, roots, q)
	if len(hits) != 1 || hits[0].Hits != 2 || hits[0].MatchRole != "user" || hits[0].Title != "查找 我的内容" {
		t.Fatalf("expected only the two direct turns: %+v", hits)
	}
	q.Role, q.FromTS, q.BeforeTS = "user", 15, 16
	hits = compareIndex(t, s, roots, q)
	if len(hits) != 1 || hits[0].Hits != 1 || hits[0].Snippet != "查找 当前分支" {
		t.Fatalf("time and direct prompts must intersect: %+v", hits)
	}
	q.Role, q.FromTS, q.BeforeTS = "", 0, 0
	q.Matcher, _ = historymatch.New("之前怎么导出 时间戳？", false)
	if got := compareIndex(t, s, roots, q); len(got) != 0 {
		t.Fatalf("paired an assistant reply with a prompt: %+v", got)
	}
	q.PromptsOnly = false
	if got := compareIndex(t, s, roots, q); len(got) != 1 || got[0].RelatedID == 0 {
		t.Fatalf("unfiltered question should retain its adjacent answer: %+v", got)
	}
	q.PromptsOnly, q.Within, q.Session = true, true, HistoryRef("codex", "root", "s", "/work")
	if got := compareIndex(t, s, roots, q); len(got) != 1 || len(got[0].Matches) != 0 {
		t.Fatalf("within-session fallback used an assistant: %+v", got)
	}
}
