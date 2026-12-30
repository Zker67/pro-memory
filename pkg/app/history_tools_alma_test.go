package app

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
)

func TestHistoryToolsAlma(t *testing.T) {
	svc, base := openTest(t)
	root := filepath.Join(base, "alma")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := svc.Config()
	cfg.Collector.Roots = map[string]string{"alma": root}
	if err := config.Save(svc.Home(), cfg); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "chat_threads.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`PRAGMA journal_mode=WAL;
	CREATE TABLE chat_threads(id TEXT PRIMARY KEY,workspace_id TEXT,metadata TEXT,is_incognito INT);
	CREATE TABLE chat_messages(id TEXT PRIMARY KEY,thread_id TEXT,message TEXT,timestamp INTEGER);
	CREATE TABLE workspaces(id TEXT PRIMARY KEY,path TEXT);
	INSERT INTO workspaces VALUES('app',?);
	INSERT INTO chat_threads VALUES ('s','app','{"activePath":["q","a"]}',0),('local',NULL,NULL,0);
	INSERT INTO chat_messages VALUES
	('s--q','s','{"role":"user","content":"task"}',1),
	('s--bad','s','{"role":"assistant","parts":[{"type":"tool-Read","toolCallId":"off-branch"}]}',2),
	('s--a','s','{"role":"assistant","parts":[{"type":"text","text":"answer"},{"type":"tool-SECRET","toolName":"Bash","toolCallId":"x","state":"output-error","input":"SECRET","errorText":"SECRET"}]}',3),
	('local--a','local','{"role":"assistant","parts":[{"type":"text","text":"local answer"},{"type":"tool-Read","toolCallId":"y","state":"output-available","output":"SECRET"}]}',4);`, base); err != nil {
		t.Fatal(err)
	}
	if err := svc.RescanSource(t.Context(), "alma"); err != nil {
		t.Fatal(err)
	}
	for _, project := range []string{base, HistoryUnassigned} {
		page, err := svc.History(t.Context(), HistoryFilter{Project: project, Host: "alma"})
		if err != nil || len(page.Threads) != 1 {
			t.Fatal(page, err)
		}
		thread := page.Threads[0]
		got, err := svc.HistoryTools(t.Context(), thread)
		if err != nil || got.Calls != 1 || got.Partial || len(got.Groups) != 1 || got.Unknown != 0 {
			t.Fatalf("summary %s: %+v %v", project, got, err)
		}
		group := got.Groups[0]
		if project == base && (group.Label != "执行命令" || group.Failed != 1) || project == HistoryUnassigned && (group.Label != "读取文件" || group.Succeeded != 1) {
			t.Fatal(group)
		}
		encoded, _ := json.Marshal(got)
		if strings.Contains(string(encoded), "SECRET") {
			t.Fatal("raw payload in tool summary")
		}
		changed := thread
		changed.Project = t.TempDir()
		if got, err := svc.HistoryTools(t.Context(), changed); !errors.Is(err, ErrHistoryUnavailable) || got.Calls != 0 {
			t.Fatalf("project mismatch %+v %v", got, err)
		}
	}
	page, err := svc.History(t.Context(), HistoryFilter{Host: "alma", Project: base})
	if err != nil || len(page.Threads) != 1 {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE chat_threads SET is_incognito=1 WHERE id='s'"); err != nil {
		t.Fatal(err)
	}
	if got, err := svc.HistoryTools(t.Context(), page.Threads[0]); !errors.Is(err, ErrHistoryUnavailable) || got.Calls != 0 {
		t.Fatalf("stale snapshot %+v %v", got, err)
	}
}
