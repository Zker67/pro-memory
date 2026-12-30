package app

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestNativeThreadLinkIdentityAndRevocation(t *testing.T) {
	svc, root := openTest(t)
	ctx := t.Context()
	work := registerProject(t, svc, filepath.Join(root, "ws", "alpha"))
	client := filepath.Join(root, "user", ".codex")
	source := filepath.Join(client, "sessions")
	if err := os.MkdirAll(source, 0700); err != nil {
		t.Fatal(err)
	}
	save := func(dir string) {
		t.Helper()
		cfg := svc.Config()
		cfg.Collector.Roots = map[string]string{"codex": dir}
		if err := config.Save(svc.Home(), cfg); err != nil {
			t.Fatal(err)
		}
	}
	save(source)
	commit := func(uid, id, dir, proj string) {
		t.Helper()
		if _, _, err := svc.st.CommitNative(ctx, store.NativeFile{Key: uid, Stamp: "ok"}, []store.NativeMessage{
			{UID: uid, Host: "codex", Root: dir, Session: id, CWD: proj, Role: "user", Body: "同一个标题", TS: 100, Status: "history"},
		}); err != nil {
			t.Fatal(err)
		}
	}
	commit("one", "exact-id", source, work.Root)
	commit("two", "similar", source, work.Root)
	api, err := svc.Shared(work.Root)
	if err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(client, "memories_1.sqlite")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE stage1_outputs(thread_id TEXT PRIMARY KEY,rollout_slug TEXT,rollout_summary TEXT,raw_memory TEXT,generated_at);
		INSERT INTO stage1_outputs VALUES ('exact-id','同一个标题','摘要','原生记忆',123)`); err != nil {
		t.Fatal(err)
	}
	g, err := api.Grant(ctx, "codex", dbPath, "global")
	if err != nil {
		t.Fatal(err)
	}
	ref := store.HistoryRef("codex", source, "exact-id", work.Root)
	item, err := api.HistoryNativeItem(ctx, ref, "exact-id")
	if err != nil || item.Agent != "codex" || item.Grant != g.ID || item.Version == "" {
		t.Fatalf("cannot open matching native item: %+v %v", item, err)
	}
	if got, err := api.NativeHistoryRef(ctx, item); err != nil || got != ref {
		t.Fatal("failed to return to the original transcript", got, err)
	}
	if _, err := api.HistoryNativeItem(ctx, ref, "similar"); err == nil {
		t.Fatal("matched a different session with the same title")
	}
	if err := svc.st.RefreshHistoryIndex(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := api.NativeHistoryRef(ctx, item); err != nil || got != ref {
		t.Fatal("indexed path lost the exact thread", got, err)
	}
	summaryDir := filepath.Join(client, "memories", "rollout_summaries")
	if err := os.MkdirAll(summaryDir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"different-slug.md": "thread_id: exact-id\r\n\n# same title\n",
		"exact-id.md":       "# same title\n\nthread_id: exact-id\n",
	} {
		if err := os.WriteFile(filepath.Join(summaryDir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	summary, err := api.Grant(ctx, "codex", summaryDir, "global")
	if err != nil {
		t.Fatal(err)
	}
	files, err := api.NativeList(ctx, SharedNativeInput{Grant: summary.ID})
	if err != nil || len(files.Items) != 2 {
		t.Fatal("missing rollout summaries", files, err)
	}
	for _, file := range files.Items {
		d, err := api.NativeRead(ctx, SharedReadInput{Grant: summary.ID, Ref: file.Ref, CharOffset: 5})
		if err != nil {
			t.Fatal(err)
		}
		got, err := api.NativeHistoryRef(ctx, d.Item)
		if file.Title == "different-slug.md" {
			if got != ref || err != nil {
				t.Fatal("failed to verify a structured summary header", got, err)
			}
		} else if got != "" || err == nil {
			t.Fatal("matched by filename or a quoted thread id in the body")
		}
	}
	if err := api.Revoke(ctx, summary.ID); err != nil {
		t.Fatal(err)
	}
	if otherProject, err := svc.Shared(root); err != nil {
		t.Fatal(err)
	} else if _, err := otherProject.NativeHistoryRef(ctx, item); err == nil {
		t.Fatal("opened another project's transcript under a global native grant")
	}
	other := filepath.Join(root, "other", "sessions")
	commit("copy", "exact-id", other, work.Root)
	save(other)
	if _, err := api.NativeHistoryRef(ctx, item); err == nil {
		t.Fatal("joined identical session IDs across different accounts")
	}
	save(source)
	if _, err := db.Exec("UPDATE stage1_outputs SET raw_memory='已改变'"); err != nil {
		t.Fatal(err)
	}
	if _, err := api.NativeHistoryRef(ctx, item); err == nil {
		t.Fatal("stale memory was followed")
	}
	next, err := api.HistoryNativeItem(ctx, ref, "exact-id")
	if err != nil || next.Version == item.Version {
		t.Fatal("new evidence could not be opened", err)
	}
	if err := api.Revoke(ctx, g.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := api.NativeHistoryRef(ctx, next); err == nil {
		t.Fatal("revoked source was followed")
	}
	if _, err := api.Grant(ctx, "codex", dbPath, "global"); err != nil {
		t.Fatal(err)
	}
	fresh, err := api.HistoryNativeItem(ctx, ref, "exact-id")
	if err != nil {
		t.Fatal(err)
	}
	commit("split", "exact-id", source, filepath.Join(root, "ws", "beta"))
	if _, err := api.NativeHistoryRef(ctx, fresh); err == nil {
		t.Fatal("a multi-workspace thread was treated as unambiguous")
	}
}
