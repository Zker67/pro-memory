package history

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

type library struct {
	t          testing.TB
	home, here string
	cfg        config.Config
	s          *store.Store
}

func newLibrary(t testing.TB, agents ...string) *library {
	t.Helper()
	l := &library{t: t, home: t.TempDir(), here: testutil.TempProject(t), cfg: config.Default()}
	l.cfg.LLM.Provider = "none"
	l.cfg.Sync.AutoTrigger = false
	for _, agent := range agents {
		l.cfg.Collector.Roots[agent] = t.TempDir()
	}
	l.save()
	s, err := store.Open(l.home, config.StateDBPath(l.home))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	l.s = s
	return l
}

func (l *library) save() {
	l.t.Helper()
	if err := config.Save(l.home, l.cfg); err != nil {
		l.t.Fatal(err)
	}
}

func (l *library) reader(scope string) *Reader {
	l.t.Helper()
	r, err := New(l.home, l.here, scope)
	if err != nil {
		l.t.Fatal(err)
	}
	return r
}

func (l *library) register(dir, realm string) string {
	l.t.Helper()
	p := project.Resolve(dir)
	if _, err := l.s.UpsertProjectRecord(store.ProjectRecord{Key: p.Key, Name: p.Name, Root: p.Root, Realm: realm}); err != nil {
		l.t.Fatal(err)
	}
	return p.Key
}

func (l *library) add(agent, session, dir, path string, ts int, texts ...string) {
	l.t.Helper()
	batch := make([]store.NativeMessage, len(texts))
	for i, body := range texts {
		batch[i] = store.NativeMessage{UID: fmt.Sprintf("%s-%d", path, i), Host: agent, Root: l.cfg.Collector.Roots[agent], Session: session,
			TS: int64(ts + i), CWD: dir, Role: []string{"user", "assistant"}[i%2], Body: body, Status: "history"}
	}
	if n, _, err := l.s.CommitNative(l.t.Context(), store.NativeFile{Key: path, RelativePath: path, Stamp: "ok"}, batch); err != nil || n != len(batch) {
		l.t.Fatalf("commit %d: %v", n, err)
	}
}

func TestConflictingHistoricalProjectGrants(t *testing.T) {
	for _, conflict := range []string{"source", "destination"} {
		t.Run(conflict, func(t *testing.T) {
			l := newLibrary(t, "codex")
			peer := testutil.TempProject(t)
			l.register(l.here, "work")
			l.register(peer, "work")
			l.add("codex", "here", l.here, "local", 1, "local")
			l.add("codex", "there", peer, "remote", 2, "remote")
			ctx := t.Context()
			r := l.reader("all")
			check := func(scope string, n int) {
				t.Helper()
				page, err := r.List(ctx, ListInput{Filter: Filter{Scope: scope}})
				if err != nil || page.Total != n {
					t.Fatalf("scope %q: got %d, want %d, err %v", scope, page.Total, n, err)
				}
			}
			check("realm", 2)
			dir := peer
			if conflict == "source" {
				dir = l.here
			}
			for _, rec := range []store.ProjectRecord{
				{Key: "former", Root: dir, Realm: "personal"},
				{Key: "former", Root: dir, Realm: "work", Status: "archived"},
			} {
				if _, err := l.s.UpsertProjectRecord(rec); err != nil {
					t.Fatal(err)
				}
				check("realm", 1)
				check("project", 1)
				check("all", 2)
			}
		})
	}
}

func TestProjectPartitionsAndLiveRealm(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "codex")
	peer, other := testutil.TempProject(t), testutil.TempProject(t)
	l.register(l.here, "work")
	peerKey := l.register(peer, "work")
	l.register(other, "personal")
	l.add("codex", "moved", l.here, "one", 1, "public question", "public reply")
	l.add("codex", "moved", other, "archived_sessions/two", 4, "private answer")
	l.add("codex", "peer", peer, "three", 5, "peer answer")
	l.add("codex", "unknown", "", "four", 6, "unknown workspace")
	if err := l.s.SaveHistoryMetadata(ctx, "codex", l.cfg.Collector.Roots["codex"], []store.SessionMetadata{{Session: "moved", Title: "private title"}, {Session: "peer", Title: "unique title"}}); err != nil {
		t.Fatal(err)
	}
	local, realm, all := l.reader(""), l.reader("realm"), l.reader("all")
	for _, tc := range []struct {
		r     *Reader
		scope string
		count int
	}{{local, "", 1}, {realm, "", 2}, {all, "", 4}, {all, "project", 1}, {all, "realm", 2}} {
		page, err := tc.r.List(ctx, ListInput{Filter: Filter{Scope: tc.scope}})
		if err != nil || page.Total != tc.count {
			t.Fatalf("scope %q %+v %v", tc.scope, page, err)
		}
	}
	one, err := local.List(ctx, ListInput{})
	if err != nil || one.Total != 1 {
		t.Fatal(one, err)
	}
	h := one.Sessions[0]
	if h.Count != 2 || h.Archived || strings.Contains(h.Title+h.Snippet, "private") {
		t.Fatal(h)
	}
	if p, err := local.Search(ctx, SearchInput{Query: "private"}); err != nil || p.Total != 0 {
		t.Fatal(p, err)
	}
	if _, err := realm.List(ctx, ListInput{Filter: Filter{Scope: "all"}}); !errors.Is(err, errScope) {
		t.Fatal(err)
	}
	if _, err := all.Show(ctx, ShowInput{Session: "moved"}); !errors.Is(err, errAmbiguous) {
		t.Fatal(err)
	}
	if p, err := local.Show(ctx, ShowInput{Session: "moved"}); err != nil || len(p.Messages) != 2 || p.Ref != h.Ref {
		t.Fatal(p, err)
	}
	p, err := all.Search(ctx, SearchInput{Query: "private", ListInput: ListInput{Archive: "archived"}})
	if err != nil || p.Total != 1 || p.Sessions[0].Ref == h.Ref || p.Sessions[0].TitleMatch {
		t.Fatal(p, err)
	}
	id := p.Sessions[0].MessageID
	if _, err := local.Context(ctx, ContextInput{MessageID: id}); !errors.Is(err, errMissing) {
		t.Fatal(err)
	}
	if _, err := all.Context(ctx, ContextInput{MessageID: id, Session: h.Ref}); !errors.Is(err, errMissing) {
		t.Fatal(err)
	}
	p, err = realm.Search(ctx, SearchInput{Query: "unique title", ListInput: ListInput{Filter: Filter{Project: peerKey}}})
	if err != nil || p.Total != 1 || !p.Sessions[0].TitleMatch || p.Sessions[0].MessageID != 0 || p.Sessions[0].Snippet != "" {
		t.Fatal(p, err)
	}
	l.register(peer, "personal")
	if _, err := realm.Show(ctx, ShowInput{Session: p.Sessions[0].Ref}); !errors.Is(err, errMissing) {
		t.Fatal(err)
	}
}

func TestSlotPreferenceAndReplacedGrant(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "cursor", "cursor_ide", "qwen_work", "qwen_legacy")
	for agent := range l.cfg.Collector.Roots {
		l.add(agent, "same", l.here, agent, 1, "hit "+agent)
	}
	r := l.reader("all")
	p, err := r.Search(ctx, SearchInput{Query: "hit"})
	if err != nil || p.Total != 2 {
		t.Fatal(p, err)
	}
	for _, h := range p.Sessions {
		if h.Agent != "cursor" && h.Agent != "qwen_work" {
			t.Fatal(h)
		}
		c, err := r.Context(ctx, ContextInput{MessageID: h.MessageID, Session: h.Ref})
		if err != nil || len(c.Messages) != 1 || !c.Messages[0].Target || c.Agent != h.Agent {
			t.Fatal(c, err)
		}
	}
	h := p.Sessions[0]
	l.cfg.Hosts.Disabled = []string{"cursor"}
	l.save()
	if got, err := r.Show(ctx, ShowInput{Session: h.Ref}); err != nil || got.Ref != h.Ref {
		t.Fatalf("hook switch hid history: %+v %v", got, err)
	}
	if got, err := r.Search(ctx, SearchInput{Query: "hit"}); err != nil || got.Total != 2 {
		t.Fatalf("hook switch changed mirror visibility: %+v %v", got, err)
	}
	l.cfg.Collector.Roots[h.Agent] = t.TempDir()
	l.save()
	l.add(h.Agent, "same", l.here, "newfile", 4, "new workspace")
	if _, err := r.Show(ctx, ShowInput{Session: h.Ref}); !errors.Is(err, errMissing) {
		t.Fatal(err)
	}
	if c, err := r.Show(ctx, ShowInput{Session: "same", Filter: Filter{Agent: h.Agent}}); err != nil || c.Ref == h.Ref || c.Messages[0].Body != "new workspace" {
		t.Fatal(c, err)
	}
}

func TestContextEdgesAndCharacterContinuation(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "claude")
	body := strings.Repeat("原文🙂", 6700) + "关键词"
	l.add("claude", "long", l.here, "a", 1, "first", body, "third", "last")
	r := l.reader("project")
	p, err := r.Search(ctx, SearchInput{Query: "关键词"})
	if err != nil || p.Total != 1 {
		t.Fatal(p, err)
	}
	h := p.Sessions[0]
	if h.CharOffset <= 0 || !strings.Contains(h.Snippet, "关键词") {
		t.Fatal(h)
	}
	c, err := r.Context(ctx, ContextInput{MessageID: h.MessageID, CharOffset: h.CharOffset})
	if err != nil || len(c.Messages) != 1 || !c.Messages[0].Target || !strings.Contains(c.Messages[0].Body, "关键词") {
		t.Fatal(c, err)
	}
	c, err = r.Show(ctx, ShowInput{Session: h.Ref})
	if err != nil || len(c.Messages) != 4 {
		t.Fatal(c, err)
	}
	one, zero := 1, 0
	for _, i := range []int{0, 3} {
		x, err := r.Context(ctx, ContextInput{MessageID: c.Messages[i].MessageID, Before: &one, After: &one})
		if err != nil || len(x.Messages) != 2 || x.Offset != max(0, i-1) || !x.Messages[i-x.Offset].Target {
			t.Fatal(x, err)
		}
	}
	var got strings.Builder
	for offset := 0; ; {
		x, err := r.Context(ctx, ContextInput{MessageID: h.MessageID, Before: &zero, After: &zero, CharOffset: offset})
		if err != nil || len(x.Messages) != 1 {
			t.Fatal(x, err)
		}
		m := x.Messages[0]
		if !utf8.ValidString(m.Body) || m.CharOffset != offset || utf8.RuneCountInString(m.Body) > 1000 {
			t.Fatal("bad character window")
		}
		got.WriteString(m.Body)
		if m.NextChar == 0 {
			break
		}
		if m.NextChar <= offset {
			t.Fatal("stalled continuation")
		}
		offset = m.NextChar
	}
	if got.String() != body {
		t.Fatal("lost characters")
	}
	if _, err := r.Context(ctx, ContextInput{MessageID: h.MessageID, CharOffset: 99999}); !errors.Is(err, errOffset) {
		t.Fatal(err)
	}
	if _, err := r.List(ctx, ListInput{Filter: Filter{Agent: " "}}); err == nil {
		t.Fatal("blank filter widened search")
	}
}

func TestBoundedOnDemandReads(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "claude")
	r := l.reader("project")
	for i := 0; i < 7; i++ {
		id := fmt.Sprint(i)
		body := strings.Repeat("字🙂", 36) + "词组" + strings.Repeat("隐", 1100) + "不应返回"
		l.add("claude", id, l.here, id, 100*i+1, body, body, body, body, body)
	}
	list, err := r.List(ctx, ListInput{})
	if err != nil || len(list.Sessions) != 5 || list.NextOffset != 5 {
		t.Fatal(list.Total, err)
	}
	for _, h := range list.Sessions {
		if h.Snippet != "" || utf8.RuneCountInString(h.Title) > 80 {
			t.Fatal("list exposed message text")
		}
	}
	hits, err := r.Search(ctx, SearchInput{Query: "词组"})
	if err != nil || len(hits.Sessions) != 5 || hits.NextOffset != 5 {
		t.Fatal(hits.Total, err)
	}
	h := hits.Sessions[0]
	if h.MessageCount != 5 || utf8.RuneCountInString(h.Snippet) > 120 || !strings.Contains(h.Snippet, "词组") {
		t.Fatal(h)
	}
	seen := map[int64]bool{}
	for _, start := range []int{0, 2, 4} {
		turns, err := r.Search(ctx, SearchInput{Session: h.Ref, Query: "词组", ListInput: ListInput{Offset: start, Limit: 2}})
		if err != nil || turns.Conversation == nil || turns.Conversation.Ref != h.Ref || turns.Total != 5 || len(turns.Matches) != min(2, 5-start) || len(turns.Sessions) != 0 || turns.NextOffset != map[int]int{0: 2, 2: 4, 4: 0}[start] {
			t.Fatal(turns, err)
		}
		for _, item := range turns.Matches {
			if seen[item.MessageID] || item.CharOffset == 0 || !strings.Contains(item.Snippet, "词组") {
				t.Fatal(item)
			}
			seen[item.MessageID] = true
		}
	}
	page, err := r.Show(ctx, ShowInput{Session: h.Ref})
	if err != nil || len(page.Messages) != 4 || page.NextOffset != 4 {
		t.Fatal("unexpected page", err)
	}
	n := 0
	for _, m := range page.Messages {
		n += utf8.RuneCountInString(m.Body)
		if m.NextChar <= 0 {
			t.Fatal("missing continuation")
		}
	}
	if n != 2000 {
		t.Fatal(n)
	}
	maxSide := 12
	c, err := r.Context(ctx, ContextInput{Session: h.Ref, MessageID: h.MessageID, CharOffset: h.CharOffset, Before: &maxSide, After: &maxSide, ReadBudget: ReadBudget{MaxChars: 200, MessageChars: 100}})
	if err != nil || len(c.Messages) != 5 || !strings.Contains(c.Messages[0].Body, "词组") {
		t.Fatal("lost hit with tight budget", err)
	}
	n = 0
	for _, m := range c.Messages {
		n += utf8.RuneCountInString(m.Body)
	}
	if n > 200 {
		t.Fatal(n)
	}
	for _, since := range []string{"1w", "24h", "2020-02-02", "2020-02-02T01:00:00Z"} {
		result, err := r.List(ctx, ListInput{Since: since})
		if err != nil || result.Total != 0 {
			t.Fatal("bad since", since, err)
		}
	}
	for _, since := range []string{"-1m", "0w", "1a", "x", "2026-02-29", "999999999w"} {
		if _, err := r.List(ctx, ListInput{Since: since}); err == nil {
			t.Fatal("accepted", since)
		}
	}
}

func TestHistorySearchRoleIgnoresTitleOnlyHits(t *testing.T) {
	l := newLibrary(t, "codex")
	l.add("codex", "first", l.here, "source", 1, "导出时用什么时区？", "保存为 UTC 时间。")
	ctx := t.Context()
	if err := l.s.SaveHistoryMetadata(ctx, "codex", l.cfg.Collector.Roots["codex"],
		[]store.SessionMetadata{{Session: "first", Title: "日志格式"}}); err != nil {
		t.Fatal(err)
	}
	r := l.reader("project")
	for _, tc := range []struct {
		query, role string
		total       int
	}{
		{"日志格式", "", 1},
		{"日志格式", "user", 0},
		{"日志格式", "assistant", 0},
		{"时区", "user", 1},
		{"时区", "assistant", 0},
		{"UTC", "user", 0},
		{"UTC", "assistant", 1},
	} {
		p, err := r.Search(ctx, SearchInput{Query: tc.query, Role: tc.role})
		if err != nil || p.Total != tc.total || len(p.Sessions) != tc.total || p.Hint != "" {
			t.Fatalf("%+v: %+v, %v", tc, p, err)
		}
		if tc.total != 0 && p.Sessions[0].MatchRole != tc.role {
			t.Fatalf("match role is not the role of the evidence: %+v", p)
		}
	}
}

func TestHistorySearchNarrowingHint(t *testing.T) {
	l := newLibrary(t, "codex")
	ctx := t.Context()
	batch := make([]store.NativeMessage, 51)
	for i := range batch {
		id := fmt.Sprint(i)
		batch[i] = store.NativeMessage{UID: id, Session: id, Host: "codex", Root: l.cfg.Collector.Roots["codex"],
			TS: int64(i + 1), CWD: l.here, Role: "user", Body: "要点 " + id, Status: "history"}
	}
	if _, _, err := l.s.CommitNative(ctx, store.NativeFile{Key: "source", Stamp: "ok"}, batch); err != nil {
		t.Fatal(err)
	}
	r := l.reader("project")
	first, err := r.Search(ctx, SearchInput{Query: "要点"})
	if err != nil || first.Hint == "" || first.Total != len(batch) || first.NextOffset != 5 {
		t.Fatalf("broad search missing hint: %+v %v", first, err)
	}
	for _, field := range []string{"--on YYYY-MM-DD", "--role user", "--project-key", "on、role、project"} {
		if !strings.Contains(first.Hint, field) {
			t.Fatalf("missing guidance for %q in %q", field, first.Hint)
		}
	}
	next, err := r.Search(ctx, SearchInput{Query: "要点", ListInput: ListInput{Offset: first.NextOffset}})
	if err != nil || next.Hint != "" || next.Total != first.Total {
		t.Fatalf("second page repeated hint or lost results: %+v %v", next, err)
	}
	list, err := r.List(ctx, ListInput{})
	if err != nil || list.Hint != "" || list.Total != first.Total {
		t.Fatalf("unfiltered list should not suggest search refinements: %+v %v", list, err)
	}
}

func BenchmarkAgentHistory(b *testing.B) {
	l := newLibrary(b, "codex", "claude")
	var projects [20]string
	for i := range projects {
		projects[i] = testutil.ProjectDir(b, filepath.Join(l.here, fmt.Sprint(i)))
	}
	for i := range 500 {
		texts := make([]string, 40)
		for j := range texts {
			texts[j] = strings.Repeat("合成消息 myproject/feature.go 原文与技术说明，保留过滤条件。", 6)
		}
		if i%5 == 0 {
			texts[20] += "索引"
		}
		id := fmt.Sprint(i)
		l.add([]string{"codex", "claude"}[i%2], id, projects[i%len(projects)], id, i*100, texts...)
	}
	r := l.reader("all")
	// Keep the original fallback baseline and exercise the actual read path
	// used after collection. No index building is charged to a timed read.
	b.Run("fallback", func(b *testing.B) { benchmarkAgentQueries(b, r) })
	if err := l.s.RefreshHistoryIndex(b.Context()); err != nil {
		b.Fatal(err)
	}
	b.Run("indexed", func(b *testing.B) { benchmarkAgentQueries(b, r) })
}

func benchmarkAgentQueries(b *testing.B, r *Reader) {
	for _, tc := range []struct {
		name, q string
		total   int
	}{{"recent", "", 500}, {"short_CJK", "索引", 100}, {"filename", "Feature.go", 500}, {"multi", "索引 feature.go", 100}} {
		b.Run(tc.name, func(b *testing.B) {
			var out Results
			var err error
			for b.Loop() {
				if tc.q == "" {
					out, err = r.List(b.Context(), ListInput{})
				} else {
					out, err = r.Search(b.Context(), SearchInput{Query: tc.q})
				}
				if err != nil || out.Total != tc.total {
					b.Fatalf("search: %d %v", out.Total, err)
				}
			}
		})
	}
}

func TestNoMatchHintStaysWithinExplicitSelection(t *testing.T) {
	l := newLibrary(t, "codex", "claude")
	l.add("claude", "other", l.here, "source", 1, "只有另外一个客户端提到了导出", "已经完成")
	r := l.reader("project")
	in := SearchInput{ListInput: ListInput{Filter: Filter{Agent: "codex"}}, Query: "导出"}
	p, err := r.Search(t.Context(), in)
	if err != nil || p.Total != 0 || len(p.Sessions) != 0 || !strings.Contains(p.Hint, "当前筛选") || strings.Contains(p.Hint, "claude") {
		t.Fatalf("unexpected scope %+v %v", p, err)
	}
	in.Agent = ""
	p, err = r.Search(t.Context(), in)
	if err != nil || p.Total != 1 || p.Hint != "" {
		t.Fatalf("unfiltered %+v %v", p, err)
	}
}
