package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/historymatch"
)

// Force the fast path, so an accidental permanent fallback cannot pass parity.
func compareIndex(t *testing.T, s *Store, roots map[string]string, q HistoryRequest) []HistoryResult {
	t.Helper()
	ctx := t.Context()
	c, err := s.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	slow, n, _, err := readAgentSnapshot(ctx, c, roots, q, false)
	if err != nil {
		t.Fatal(err)
	}
	if !attachHistory(ctx, c, s.homeDir) {
		t.Fatal("cannot attach index")
	}
	defer c.ExecContext(ctx, "DETACH DATABASE hist")
	fast, count, used, err := readAgentSnapshot(ctx, c, roots, q, true)
	if err != nil || !used || n != count || !reflect.DeepEqual(slow, fast) {
		t.Fatalf("index %t %d/%d %v\nscan=%+v\nindexed=%+v", used, n, count, err, slow, fast)
	}
	return fast
}

func TestHistoryIndexParityAndLiveVisibility(t *testing.T) {
	s := historyFixture(t)
	ctx := t.Context()
	roots := map[string]string{"codex": "root", "cursor": "file", "cursor_ide": "ide"}
	mk := func(uid, host, session, dir, body string, ts int64) NativeMessage {
		return NativeMessage{UID: uid, Host: host, Root: roots[host], Session: session, CWD: dir, Role: "user", Body: body, TS: ts, Status: "history"}
	}
	save := func(name string, rows ...NativeMessage) {
		t.Helper()
		f, e := s.NativeProgress(ctx, name)
		if e != nil {
			t.Fatal(e)
		}
		f.Key, f.RelativePath, f.Stamp = name, name, "ok"
		f.SnapshotUIDs = []string{}
		for _, r := range rows {
			f.SnapshotUIDs = append(f.SnapshotUIDs, r.UID)
		}
		if _, _, e = s.CommitNative(ctx, f, rows); e != nil {
			t.Fatal(e)
		}
	}
	main := mk("m", "codex", "base", "/p", "之前怎么导出 时间戳？ item.go 🙂", 3)
	child := mk("c", "codex", "child", "/p", main.Body, 10)
	child.Subagent = true
	old := mk("o", "cursor_ide", "pair", "/p", "IDE mirror", 11)
	preferred := mk("p", "cursor", "pair", "/p", "preferred", 12)
	save("main", main, child, old, preferred)
	save("archived_sessions/other", mk("other", "codex", "base", "/other", "other folder", 22))
	save("extra", mk("empty", "codex", "head", "", "question C++ 归档", 5))
	if err := s.SaveHistoryMetadata(ctx, "codex", "root", []SessionMetadata{{Session: "base", Title: "private heading"}, {Session: "head", Title: "safe heading"}}); err != nil {
		t.Fatal(err)
	}
	refresh := func() {
		t.Helper()
		if e := s.RefreshHistoryIndex(ctx); e != nil {
			t.Fatal(e)
		}
	}
	refresh()
	query := func(text string) HistoryRequest {
		q := HistoryRequest{Limit: 10, Accept: func(h, s, d string) bool { return d != "/other" }}
		if text != "" {
			q.Matcher, _ = historymatch.New(text, false)
		}
		return q
	}
	for _, text := range []string{"", "导出", "之前怎么导出 时间戳？", "归档", "C++", "archive", "🙂", "private heading", "safe heading", "mirror", "item.go", "preferred"} {
		compareIndex(t, s, roots, query(text))
	}
	q := query("导出")
	hit := compareIndex(t, s, roots, q)
	if len(hit) != 1 || hit[0].Collapsed != 1 || hit[0].Session != "base" || hit[0].Archived {
		t.Fatal(hit)
	}
	q.IncludeDuplicates = true
	if len(compareIndex(t, s, roots, q)) != 2 {
		t.Fatal("expansion")
	}
	q = query("mirror")
	if len(compareIndex(t, s, roots, q)) != 0 {
		t.Fatal("mirror visible")
	}
	delete(roots, "cursor")
	if len(compareIndex(t, s, roots, q)) != 1 {
		t.Fatal("fallback missing after revocation")
	}
	roots["cursor"] = "file"
	q = query("")
	q.MessageID = hit[0].HitID
	if len(compareIndex(t, s, roots, q)) != 1 {
		t.Fatal("context")
	}
	oldFile := filepath.Join(s.homeDir, historyCacheName)
	info, _ := os.Stat(oldFile)
	readOnly, err := OpenReadOnly(s.homeDir, filepath.Join(s.homeDir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer readOnly.Close()
	compareIndex(t, readOnly, roots, query("导出"))
	if after, _ := os.Stat(oldFile); !info.ModTime().Equal(after.ModTime()) {
		t.Fatal("read rewrote cache")
	}
	// The previous snapshot is still on disk while delivery edits and deletes
	// become visible. In that interval the reader must query native rows.
	main.Body = "shortened"
	save("main", main, old)
	found, n, err := readOnly.AgentHistory(ctx, roots, query("shortened"))
	if err != nil || n != 1 || found[0].Count != 1 {
		t.Fatal(found, n, err)
	}
	if _, n, e := readOnly.AgentHistory(ctx, roots, query("导出")); e != nil || n != 0 {
		t.Fatal(n, e)
	}
	refresh()
	for _, text := range []string{"", "导出", "shortened", "mirror", "preferred"} {
		compareIndex(t, readOnly, roots, query(text))
	}
	save("main", main, child, old, preferred)
	if err := s.NativeFault(ctx, "main", true); err != nil {
		t.Fatal(err)
	}
	refresh()
	x := compareIndex(t, s, roots, query("shortened"))
	if len(x) != 1 || !x[0].Incomplete {
		t.Fatal("incomplete", x)
	}
	if _, err := s.db.Exec("DELETE FROM native_messages WHERE uid='m'"); err != nil {
		t.Fatal(err)
	}
	refresh()
	if len(compareIndex(t, s, roots, query("shortened"))) != 0 {
		t.Fatal("deleted turn")
	}
	ctx2, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.RefreshHistoryIndex(ctx2); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	compareIndex(t, s, roots, query(""))
}

func TestHistoryIndexRecentPagesAndBranches(t *testing.T) {
	s := historyFixture(t)
	ctx := t.Context()
	roots := map[string]string{"codex": "root"}
	turns := []NativeMessage{}
	for i, sid := range []string{"one", "two", "three", "four", "five"} {
		for j, role := range []string{"user", "assistant"} {
			m := NativeMessage{Host: "codex", Root: "root", Session: sid, UID: sid + role, MessageID: sid + role, Role: role, CWD: "/shared", Status: "history", TS: int64(i*10 + j + 1), Branch: "primary", Body: "怎么导出日志"}
			if j > 0 {
				m.Body = "时间戳请用 UTC"
				m.Parent = sid + "user"
				switch sid {
				case "two":
					m.Parent = "another"
				case "three":
					m.Branch = "other"
				case "four":
					m.Owner = "other"
				case "five":
					m.CWD = "/other"
				}
			}
			turns = append(turns, m)
		}
	}
	if _, _, e := s.CommitNative(ctx, NativeFile{Key: "one", Stamp: "ok"}, turns); e != nil {
		t.Fatal(e)
	}
	if err := s.RefreshHistoryIndex(ctx); err != nil {
		t.Fatal(err)
	}
	q := HistoryRequest{Limit: 2, Offset: 2, AllDirectories: true, Accept: func(_, _, _ string) bool { return true }}
	rows := compareIndex(t, s, roots, q)
	if len(rows) != 2 || rows[0].Session != "four" || rows[1].Session != "three" {
		t.Fatalf("page %+v", rows)
	}
	q.Offset = 7
	if len(compareIndex(t, s, roots, q)) != 0 {
		t.Fatal("beyond end")
	}
	q.Offset = 0
	q.Matcher, _ = historymatch.New("之前怎么导出 时间戳？", false)
	rows = compareIndex(t, s, roots, q)
	if len(rows) != 1 || rows[0].Session != "one" || rows[0].RelatedID == 0 {
		t.Fatal(rows)
	}
	q.Role = "assistant"
	if len(compareIndex(t, s, roots, q)) != 0 {
		t.Fatal("joined filtered roles")
	}
	q.Role = ""
	q.Matcher, _ = historymatch.New("导出 时间戳", false)
	if len(compareIndex(t, s, roots, q)) != 0 {
		t.Fatal("joined explicit terms")
	}
}

func TestHistoryIndexInheritedAndIndependentEvidence(t *testing.T) {
	s := historyFixture(t)
	ctx := t.Context()
	roots := map[string]string{"codex": "root"}
	var turns []NativeMessage
	add := func(uid, session, dir, body string, sub bool) {
		turns = append(turns, NativeMessage{UID: uid, Host: "codex", Root: "root", Session: session, CWD: dir, Role: "user", Body: body, Subagent: sub, TS: int64(len(turns) + 1), Status: "history"})
	}
	add("base", "main", "/p", "match signal", false)
	add("copy", "duplicate", "/p", "match signal", true)
	add("both", "distinct", "/p", "match signal", true)
	add("new", "distinct", "/p", "match original independent signal", true)
	add("other", "hidden", "/secret", "match signal forbidden", false)
	add("logs", "paste", "/p", strings.Repeat("transcript ", 2200)+"match signal", false)
	if _, _, e := s.CommitNative(ctx, NativeFile{Key: "doc", Stamp: "yes"}, turns); e != nil {
		t.Fatal(e)
	}
	if e := s.RefreshHistoryIndex(ctx); e != nil {
		t.Fatal(e)
	}
	m, _ := historymatch.New("match signal", false)
	q := HistoryRequest{Matcher: m, Accept: func(_, _, d string) bool { return d == "/p" }}
	rows := compareIndex(t, s, roots, q)
	if len(rows) != 3 || rows[0].Session != "main" || rows[0].Collapsed != 1 || rows[1].Session != "distinct" || !strings.Contains(rows[1].Snippet, "independent") {
		t.Fatal(rows)
	}
	q.IncludeDuplicates = true
	if len(compareIndex(t, s, roots, q)) != 4 {
		t.Fatal("duplicate not restored")
	}
	// Even a wrongly associated row in the disposable cache must not
	// authorize the native body of another directory on the read path.
	db, err := sql.Open("sqlite", filepath.Join(s.homeDir, historyCacheName))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("UPDATE turns SET part=(SELECT id FROM parts WHERE session='main') WHERE part=(SELECT id FROM parts WHERE session='hidden')"); err != nil {
		t.Fatal(err)
	}
	q.Matcher, _ = historymatch.New("forbidden", false)
	if len(compareIndex(t, s, roots, q)) != 0 {
		t.Fatal("private body via wrong cached part")
	}
}
