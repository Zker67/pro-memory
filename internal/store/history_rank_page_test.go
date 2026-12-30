package store

import (
	"slices"
	"sort"
	"testing"

	"github.com/Zker67/pro-memory/internal/historymatch"
)

func rankPageFixture(n int) []historySummary {
	rows := make([]historySummary, n)
	for i := range rows {
		rows[i].rank = (i * 71) % 113
		rows[i].LastTS = int64(i % 7)
		rows[i].latest = int64(i + 1)
	}
	return rows
}

func TestHistoryResultPageKeepsAllTiesAndOffsets(t *testing.T) {
	m, _ := historymatch.New("部署", false)
	for _, n := range []int{0, 4, 65, 2048} {
		original := rankPageFixture(n)
		want := slices.DeleteFunc(slices.Clone(original), func(r historySummary) bool { return r.rank == 0 })
		sort.Slice(want, func(i, j int) bool {
			x, y := &want[i], &want[j]
			if x.rank != y.rank {
				return x.rank > y.rank
			}
			if x.LastTS != y.LastTS {
				return x.LastTS > y.LastTS
			}
			return x.latest > y.latest
		})
		for _, offset := range []int{0, 1, 40, n / 2, max(0, len(want)-4), len(want), n + 5} {
			page, total := historyResultPage(slices.Clone(original), HistoryRequest{Matcher: m, Offset: offset, Limit: 13})
			start := min(len(want), offset)
			if total != len(want) || !slices.Equal(page, want[start:min(start+13, len(want))]) {
				t.Fatalf("size=%d offset=%d got %d of %d", n, offset, len(page), total)
			}
		}
	}
}

func BenchmarkHistoryResultPage(b *testing.B) {
	m, _ := historymatch.New("部署", false)
	q := HistoryRequest{Matcher: m, Limit: 5}
	base := rankPageFixture(4096)
	work := make([]historySummary, len(base))
	b.ReportAllocs()
	for b.Loop() {
		copy(work, base)
		page, total := historyResultPage(work, q)
		if len(page) != 5 || total != 4059 {
			b.Fatal(len(page), total)
		}
	}
}
