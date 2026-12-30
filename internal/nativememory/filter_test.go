package nativememory

import (
	"strings"
	"testing"
	"time"
)

func TestNativeMixedSectionFiltersAndPositions(t *testing.T) {
	g, db := databaseFixture(t)
	if _, err := db.Exec("INSERT INTO stage1_outputs VALUES('pure','Beta','摘要',NULL,?)", time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	summary := "摘要🌏\nC:\\private\\secret\n\n## 原生记忆\n\n重复标题\n" + strings.Repeat("正文", 1000) + "共同词"
	if _, err := db.Exec("UPDATE stage1_outputs SET rollout_summary=?, raw_memory=? WHERE thread_id='thread-a'", summary, "原文🫐 共同词"); err != nil {
		t.Fatal(err)
	}
	list := func(q Query) Page {
		t.Helper()
		p, err := List(t.Context(), g, q)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := list(Query{Kind: "memory", Sort: "oldest", Limit: 1})
	if p.Total != 2 || p.NextOffset != 1 || len(p.Items) != 1 || p.Counts["all"] != 3 || p.Counts["memory"] != 2 || p.Counts["summary"] != 2 || p.AgentCounts["codex"] != 2 {
		t.Fatal(p)
	}
	item := p.Items[0]
	if item.Kind != "summary" || !item.HasMemory || item.Snippet != "" || item.MemoryOffset != 0 || item.Version != "" {
		t.Fatal("inventory must preserve both categories without preloading the thread", item)
	}
	d, err := Read(t.Context(), g, item.Ref, 0, 1)
	if err != nil || d.MemoryOffset < 1800 {
		t.Fatal(d, err)
	}
	m, err := Read(t.Context(), g, item.Ref, d.MemoryOffset, 100)
	if err != nil || m.Body != "## 原生记忆\n\n原文🫐 共同词" {
		t.Fatal(m, err)
	}
	for _, kind := range []string{"summary", "memory"} {
		p := list(Query{Kind: kind, Query: "共同词"})
		if p.Total != 1 || p.Counts["memory"] != 1 || p.Counts["summary"] != 1 || p.Counts["all"] != 1 {
			t.Fatal(kind, p)
		}
		i := p.Items[0]
		hit, err := Read(t.Context(), g, i.Ref, i.CharOffset, 180)
		if err != nil || !strings.HasPrefix(hit.Body, i.Snippet) || !strings.Contains(i.Snippet, "共同词") || (kind == "memory") != (i.CharOffset > d.MemoryOffset) {
			t.Fatal(i, hit, err)
		}
	}
	if p := list(Query{Kind: "memory", Query: "重复标题"}); p.Total != 0 || p.Counts["summary"] != 1 {
		t.Fatal("summary leaked to memory filter", p)
	}
	if p := list(Query{Kind: "summary", Query: "原文🫐"}); p.Total != 0 || p.Counts["memory"] != 1 {
		t.Fatal("memory leaked to summary filter", p)
	}
	if p := list(Query{Days: 1}); p.Total != 1 || p.Items[0].Title != "Beta" || p.Counts["all"] != 1 {
		t.Fatal(p)
	}
}

func TestNativeFilterLimitsAndStablePage(t *testing.T) {
	g, _ := databaseFixture(t)
	for _, q := range []Query{{Kind: "invalid"}, {Sort: "private"}, {Days: -1}, {Days: MaxDays + 1}} {
		if _, err := List(t.Context(), g, q); err == nil {
			t.Fatal("invalid filter accepted", q)
		}
	}
	p := Page{Items: []Item{{Ref: "2", Title: "BeTa", Agent: "test", Kind: "document"}, {Ref: "1", Title: "beta", Agent: "test", Kind: "document"}, {Ref: "3", Title: "alpha", Agent: "a", Kind: "instruction"}}}
	p.Filter(Query{Sort: "title"})
	if err := p.Paginate(0, 1, "1"); err != nil || p.StartOffset != 1 {
		t.Fatal(p, err)
	}
	if p.Total != 3 || p.NextOffset != 2 || len(p.Items) != 1 || p.Items[0].Ref != "1" || p.AgentCounts["test"] != 2 || p.AgentCounts["a"] != 1 {
		t.Fatal(p)
	}
}

func TestNativeSectionCacheFollowsTrustedBoundary(t *testing.T) {
	g, db := databaseFixture(t)
	prefix := strings.Repeat("样例", 160)
	for i, tc := range []struct{ summary, memory, kind string }{
		{prefix, "目标" + memoryHeading + "尾段", "memory"},
		{prefix + memoryHeading + "目标", "尾段", "summary"},
	} {
		if _, err := db.Exec("UPDATE stage1_outputs SET rollout_summary=?, raw_memory=? WHERE thread_id='thread-a'", tc.summary, tc.memory); err != nil {
			t.Fatal(err)
		}
		for n := 0; n < 2; n++ {
			got, err := List(t.Context(), g, Query{Query: "目标", Kind: tc.kind})
			if err != nil || got.Total != 1 || got.Counts["summary"] != i || got.Counts["memory"] != 1-i || !strings.Contains(got.Items[0].Snippet, "目标") {
				t.Fatal("wrong section despite equal combined body", got, err)
			}
		}
	}
}
