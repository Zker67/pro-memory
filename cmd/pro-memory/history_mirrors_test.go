package main

import (
	"reflect"
	"strconv"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/history"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

func TestHistoryMirrorCLIAndMCP(t *testing.T) {
	home, repo := t.TempDir(), testutil.TempProject(t)
	t.Setenv(config.EnvHome, home)
	t.Chdir(repo)
	cfg := config.Default()
	cfg.Collector.Roots = map[string]string{"cursor": t.TempDir(), "cursor_ide": t.TempDir()}
	cfg.LLM.Provider = "none"
	cfg.Sync.AutoTrigger = false
	if err := config.Save(home, cfg); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	const unique = "备用端独有内容"
	for host, root := range cfg.Collector.Roots {
		body := "主会话"
		if host == "cursor_ide" {
			body = unique
		}
		turn := store.NativeMessage{Host: host, Root: root, UID: host, CWD: repo, Role: "user", Body: body, Session: "shared", Status: "history", TS: 10}
		if _, _, err := st.CommitNative(t.Context(), store.NativeFile{Key: host, Stamp: "ok"}, []store.NativeMessage{turn}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.RefreshHistoryIndex(t.Context()); err != nil {
		t.Fatal(err)
	}
	cs := mcpClient(t, home, repo, "")
	const flag = "--include-duplicates"
	var clients history.ClientPage
	callHistory(t, cs, "history_clients", toolArgs{"include_duplicates": true}, &clients)
	if clients.Total != 2 || readHistoryJSON[history.ClientPage](t, "clients").Total != 1 || !reflect.DeepEqual(clients, readHistoryJSON[history.ClientPage](t, "clients", flag)) {
		t.Fatalf("mirror client counts: %+v", clients)
	}
	var ordinary history.Results
	callHistory(t, cs, "history_search", toolArgs{"query": unique}, &ordinary)
	if ordinary.Total != 0 || readHistoryJSON[history.Results](t, "list").Total != 1 {
		t.Fatal("default mirror policy changed")
	}
	var listed, found history.Results
	callHistory(t, cs, "history_list", toolArgs{"include_duplicates": true}, &listed)
	callHistory(t, cs, "history_search", toolArgs{"query": unique, "include_duplicates": true}, &found)
	if listed.Total != 2 || len(found.Sessions) != 1 || found.Sessions[0].Agent != "cursor_ide" ||
		!reflect.DeepEqual(listed, readHistoryJSON[history.Results](t, "list", flag)) ||
		!reflect.DeepEqual(found, readHistoryJSON[history.Results](t, "search", unique, flag)) {
		t.Fatalf("mirror visibility %v %v", listed, found)
	}
	hit := found.Sessions[0]
	callHistory(t, cs, "history_show", toolArgs{"session": hit.Ref}, nil)
	callHistory(t, cs, "history_context", toolArgs{"message_id": hit.MessageID}, nil)
	var page, contextPage history.Page
	callHistory(t, cs, "history_show", toolArgs{"session": hit.Ref, "include_duplicates": true}, &page)
	callHistory(t, cs, "history_context", toolArgs{"session": hit.Ref, "message_id": hit.MessageID, "include_duplicates": true}, &contextPage)
	if len(page.Messages) != 1 || page.Messages[0].Body != unique || len(contextPage.Messages) != 1 || !contextPage.Messages[0].Target ||
		!reflect.DeepEqual(page, readHistoryJSON[history.Page](t, "show", hit.Ref, flag)) ||
		!reflect.DeepEqual(contextPage, readHistoryJSON[history.Page](t, "context", strconv.FormatInt(hit.MessageID, 10), "--session", hit.Ref, flag)) {
		t.Fatal("mirror transcript or context mismatch")
	}
	var inspection history.Inspection
	callHistory(t, cs, "history_inspect", toolArgs{"session": hit.Ref, "include_duplicates": true}, &inspection)
	if inspection.Info == nil || inspection.Info.Agent != "cursor_ide" || !reflect.DeepEqual(inspection, readHistoryJSON[history.Inspection](t, "inspect", hit.Ref, flag)) {
		t.Fatal("mirror inspection")
	}
	cfg.Hosts.Disabled = []string{"cursor"}
	if err := config.Save(home, cfg); err != nil {
		t.Fatal(err)
	}
	var after history.Page
	callHistory(t, cs, "history_show", toolArgs{"session": hit.Ref, "include_duplicates": true}, &after)
	if !reflect.DeepEqual(after, page) || !reflect.DeepEqual(after, readHistoryJSON[history.Page](t, "show", hit.Ref, flag)) {
		t.Fatal("disabling the Cursor Hook changed Cursor IDE history")
	}
	delete(cfg.Collector.Roots, "cursor_ide")
	if err := config.Save(home, cfg); err != nil {
		t.Fatal(err)
	}
	callHistory(t, cs, "history_show", toolArgs{"session": hit.Ref, "include_duplicates": true}, nil)
}
