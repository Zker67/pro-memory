package main

import (
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

func TestAlmaJobChecksEverySourceBeforePreviewAndDispatch(t *testing.T) {
	for _, mode := range []string{"withdraw-first", "edit-first", "move-project", "unassigned", "revoked", "timestamp-only", "legacy-single", "legacy-merged-withdrawn", "legacy-changed"} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			home, cfg, st := syncFixture(t, func(w http.ResponseWriter, r *http.Request) {
				data, err := io.ReadAll(r.Body)
				if err != nil || strings.Contains(string(data), "native_rows") || strings.Contains(string(data), "origin_root") {
					t.Error("storage provenance leaked to model", err)
				}
				calls.Add(1)
				respondOK(w)
			})
			root, dir := t.TempDir(), testutil.TempProject(t)
			cfg.Collector.Roots = map[string]string{"alma": root}
			if err := config.Save(home, cfg); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(home)
			if err != nil {
				t.Fatal(err)
			}
			roots := cfg.Collector.ActiveRoots()
			file := store.NativeFile{Key: "db", RelativePath: "chat_threads.db", AlmaRoot: root, AlmaSessions: []string{"thread"}, Stamp: "complete"}
			commit := func(rows ...store.NativeMessage) {
				t.Helper()
				file.SnapshotUIDs = []string{}
				for _, r := range rows {
					file.SnapshotUIDs = append(file.SnapshotUIDs, r.UID)
				}
				if _, _, err := st.CommitNative(t.Context(), file, rows); err != nil {
					t.Fatal(err)
				}
				file.Revision++
			}
			a := store.NativeMessage{UID: "a", MessageID: "a", Host: "alma", Root: root, Session: "thread", Role: "user", Status: "pending", CWD: dir, TS: time.Now().Unix() - 120, Body: "PrivateFirst instruction for the original workspace."}
			b := a
			b.UID, b.MessageID, b.TS, b.Body = "b", "b", a.TS+2, "PrivateSecond follow-up statement for original workspace."
			single := mode == "legacy-single" || mode == "legacy-changed"
			if single {
				commit(a)
			} else {
				commit(a, b)
			}
			in := syncInputs{st: st, cfg: cfg, limit: 20}
			msgs, rows, err := in.fetch()
			if err != nil || len(msgs) != 1 || len(msgs[0].NativeRows) != len(rows) || (!single && len(rows) != 2) {
				t.Fatal("missing sources before staging", err)
			}
			if strings.HasPrefix(mode, "legacy-") {
				msgs[0].NativeRows = nil
			}
			jobs, err := projectJobs(msgs)
			if err != nil || len(jobs) != 1 {
				t.Fatal("expected one job", err)
			}
			if err := st.StageNativeJobs(jobs, rows); err != nil {
				t.Fatal(err)
			}
			preview := func(hidden bool) {
				t.Helper()
				list, err := st.ListSyncJobsFor(roots, 5)
				if err != nil || len(list) != 1 || list[0].Hidden != hidden {
					t.Fatalf("unexpected preview visibility want hidden=%v: %+v %v", hidden, list, err)
				}
				if strings.Contains(list[0].Preview, "PrivateFirst") == hidden || hidden && len(list[0].Projects) != 0 {
					t.Fatal("stale preview content")
				}
			}
			if mode != "legacy-merged-withdrawn" {
				preview(false)
			}
			switch mode {
			case "revoked":
				cfg.Collector.Roots = map[string]string{"claude": t.TempDir()}
				if err := config.Save(home, cfg); err != nil {
					t.Fatal(err)
				}
				roots = cfg.Collector.ActiveRoots()
			case "withdraw-first", "legacy-merged-withdrawn":
				commit(b)
			case "edit-first":
				a.Body = "Replaced entirely."
				commit(a, b)
			case "move-project":
				a.CWD = testutil.TempProject(t)
				b.CWD = a.CWD
				commit(a, b)
			case "unassigned":
				a.CWD, b.CWD = "", ""
				a.Status, b.Status = "unassigned", "unassigned"
				commit(a, b)
			case "timestamp-only":
				a.TS++
				commit(a, b)
			case "legacy-changed":
				a.CWD = testutil.TempProject(t)
				commit(a)
			}
			blocked := mode != "timestamp-only" && mode != "legacy-single"
			preview(blocked)
			if err := cmdSync(home, cfg, []string{"--no-scan"}); err != nil {
				t.Fatal(err)
			}
			if blocked {
				preview(true)
				if err := cmdSync(home, cfg, []string{"--retry-failed"}); err != nil {
					t.Fatal(err)
				}
				preview(true)
				if calls.Load() != 0 {
					t.Fatal("stale message reached provider")
				}
				for _, args := range [][]string{{"--list-paused"}, {"--drop-paused", strconv.FormatInt(jobs[0].ID, 10)}} {
					out, err := captureStdout(t, func() error { return cmdSync(home, cfg, args) })
					if err != nil || !strings.Contains(out, "内容已隐藏") || strings.Contains(out, "PrivateFirst") ||
						strings.Contains(out, "PrivateSecond") || strings.Contains(out, "cursor_id") {
						t.Fatalf("unsafe %s output: %q %v", args[0], out, err)
					}
				}
			} else if calls.Load() != 1 {
				t.Fatalf("unchanged job did not dispatch once: %d", calls.Load())
			}
			if n, err := st.NativePendingFor(roots); err != nil || n != 0 {
				t.Fatal("consumed messages became eligible again", n, err)
			}
		})
	}
}
