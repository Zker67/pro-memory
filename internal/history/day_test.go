package history

import (
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

func TestHistoryMessageDayDST(t *testing.T) {
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for day, hours := range map[string]int64{"2026-03-08": 23, "2026-11-01": 25} {
		start, end, err := messageDay(day, zone)
		if err != nil || end-start != hours*3600 || time.Unix(start, 0).In(zone).Hour() != 0 || time.Unix(end, 0).In(zone).Hour() != 0 {
			t.Fatalf("unexpected boundaries for %s: %d..%d %v", day, start, end, err)
		}
	}
}

func TestHistoryMessageDay(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "codex")
	r := l.reader("project")
	const day = "2024-02-29"
	start := time.Date(2024, 2, 29, 0, 0, 0, 0, time.Local)
	end := start.AddDate(0, 0, 1)
	l.add("codex", "spanning", l.here, "one", int(start.Unix()-1), "昨天导出", "零点导出")
	l.add("codex", "spanning", l.here, "two", int(end.Unix()-1), "晚上导出", "次日导出")
	l.add("codex", "outside", testutil.TempProject(t), "other", int(start.Unix()), "跨项目导出")
	if err := l.s.SaveHistoryMetadata(ctx, "codex", l.cfg.Collector.Roots["codex"], []store.SessionMetadata{{Session: "spanning", Title: "标题专用词"}}); err != nil {
		t.Fatal(err)
	}
	for _, indexed := range []bool{false, true} {
		if indexed {
			if err := l.s.RefreshHistoryIndex(ctx); err != nil {
				t.Fatal(err)
			}
		}
		res, err := r.Search(ctx, SearchInput{Query: "导出", On: day})
		if err != nil || res.Total != 1 || len(res.Sessions) != 1 || res.Sessions[0].MessageCount != 2 || res.Sessions[0].Count != 4 {
			t.Fatalf("indexed=%t unexpected day hits: %+v %v", indexed, res, err)
		}
		ref := res.Sessions[0].Ref
		within, err := r.Search(ctx, SearchInput{Query: "导出", On: day, Session: ref})
		if err != nil || within.Total != 2 || len(within.Matches) != 2 || within.Matches[0].Snippet != "零点导出" || within.Matches[1].Snippet != "晚上导出" {
			t.Fatalf("indexed=%t unexpected message boundaries: %+v %v", indexed, within, err)
		}
		for _, q := range []string{"昨天导出", "次日导出", "标题专用词"} {
			none, err := r.Search(ctx, SearchInput{Query: q, On: day})
			if err != nil || none.Total != 0 {
				t.Fatalf("indexed=%t unexpected day hit for %q: %+v %v", indexed, q, none, err)
			}
		}
		empty, err := r.Search(ctx, SearchInput{Query: "导出", On: "2024-02-27", Session: ref})
		if err != nil || empty.Conversation == nil || empty.Conversation.Ref != ref || empty.Total != 0 || len(empty.Matches) != 0 {
			t.Fatalf("indexed=%t missing conversation on empty day: %+v %v", indexed, empty, err)
		}
		since, err := r.Search(ctx, SearchInput{Query: "昨天导出", ListInput: ListInput{Since: day}})
		if err != nil || since.Total != 1 {
			t.Fatalf("indexed=%t since must still filter session activity: %+v %v", indexed, since, err)
		}
	}
}

func TestHistoryMessageDayErrors(t *testing.T) {
	r := newLibrary(t, "codex").reader("project")
	for _, day := range []LocalDate{" ", "PRIVATE", "0000-01-01", "2025-02-29", "2026-01-32", "2026-1-2", "7d", "2026-01-02T00:00:00Z"} {
		if _, err := r.Search(t.Context(), SearchInput{Query: "导出", On: day}); err == nil || strings.Contains(err.Error(), "PRIVATE") {
			t.Fatalf("invalid date accepted or echoed: %q %v", day, err)
		}
	}
	if _, err := r.Search(t.Context(), SearchInput{Query: "导出", On: "2024-02-29", ListInput: ListInput{Since: "7d"}}); err == nil {
		t.Fatal("accepted both on and since")
	}
}

func TestHistoryMessageDayMissingMidnight(t *testing.T) {
	loc, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		t.Fatal(err)
	}
	a, b, err := messageDay("2018-11-03", loc)
	if err != nil || b-a != 86400 {
		t.Fatal(a, b, err)
	}
	c, d, err := messageDay("2018-11-04", loc)
	if err != nil || c != b || d-c != 23*3600 || time.Unix(c, 0).In(loc).Hour() != 1 {
		t.Fatal(b, c, d, err)
	}
	skipped, err := time.LoadLocation("Pacific/Apia")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := messageDay("2011-12-30", skipped); err == nil {
		t.Fatal("nonexistent day")
	}
}
