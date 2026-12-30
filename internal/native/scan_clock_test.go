package native

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/store"
)

func TestLegacyClockPreservesSameSecondChanges(t *testing.T) {
	for _, state := range []string{"unrelated notification", "rounded preview", "old sweep", "no health"} {
		t.Run(state, func(t *testing.T) {
			st, err := store.Open(t.TempDir(), ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			root := t.TempDir()
			const host = "codex"
			checked := time.Now().Unix() - 60
			if err := st.SetWatermark("native_cutover", "123"); err != nil {
				t.Fatal(err)
			}
			if state != "no health" {
				if err := st.SetWatermark(sourceHealthKey(host, root), fmt.Sprintf(`{"CheckedAt":%d}`, checked)); err != nil {
					t.Fatal(err)
				}
			}
			switch state {
			case "rounded preview":
				if err := st.SetWatermark("native_clock_v1_"+key(host, canonical(root)), strconv.FormatInt((checked+1)*1e9-1, 10)); err != nil {
					t.Fatal(err)
				}
			case "unrelated notification":
				event := scanner{ctx: t.Context(), st: st, report: Report{Files: 1}}
				if err := event.saveSourceHealth(host, root, Report{}, false, false); err != nil {
					t.Fatal(err)
				}
			}
			sweep := scanner{ctx: t.Context(), st: st}
			const prior = "10:20"
			before := checked*1e9 - 1
			during := checked*1e9 + 42
			for _, stamp := range []string{fmt.Sprintf("10:20|ct=%x", during), fmt.Sprintf("10:20|ct=%x:%x", before, during)} {
				if sweep.sameStamp(host, root, prior, stamp) {
					t.Fatal("skipped a same-second change to a log or WAL", stamp)
				}
			}
			if dormant := sweep.sameStamp(host, root, prior, fmt.Sprintf("10:20|ct=%x", before)); dormant != (state != "no health") {
				t.Fatalf("wrong eligibility for dormant stamp: %v", dormant)
			}
			if cut, err := st.GetWatermark("native_cutover"); err != nil || cut != "123" {
				t.Fatalf("changed extraction boundary %q: %v", cut, err)
			}
		})
	}
}
