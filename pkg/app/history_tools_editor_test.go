package app

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
)

func TestHistoryToolsEditors(t *testing.T) {
	svc, base := openTest(t)
	cwd := filepath.Join(base, "workspace", "one-project")
	registerProject(t, svc, cwd)
	cfg := svc.Config()
	roots := map[string]string{"cursor": filepath.Join(base, "projects"), "cursor_ide": filepath.Join(base, "User"), "antigravity": filepath.Join(base, ".gemini")}
	cfg.Collector.Roots = roots
	if err := config.Save(svc.Home(), cfg); err != nil {
		t.Fatal(err)
	}
	prepare := func(host, rel string) string {
		path := filepath.Join(roots[host], rel)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	database := func(host, rel string) *sql.DB {
		db, err := sql.Open("sqlite", prepare(host, rel))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	slug := strings.NewReplacer(":/", "-", "/", "-", " ", "-", "_", "-").Replace(strings.TrimLeft(filepath.ToSlash(cwd), "/"))
	cli := prepare("cursor", slug+"/agent-transcripts/c1/c1.jsonl")
	if err := os.WriteFile(cli, []byte(`{"role":"user","message":{"content":[{"type":"text","text":"question"}]}}
{"role":"assistant","message":{"content":[{"type":"tool_use","name":"run_terminal_cmd","input":"PRIVATE"}]}}
`), 0600); err != nil {
		t.Fatal(err)
	}
	uri := url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(cwd), "/")}
	workspace := prepare("cursor_ide", "workspaceStorage/id/workspace.json")
	if err := os.WriteFile(workspace, []byte(fmt.Sprintf(`{"folder":%q}`, uri.String())), 0600); err != nil {
		t.Fatal(err)
	}
	ide := database("cursor_ide", "globalStorage/state.vscdb")
	_, err := ide.Exec(`CREATE TABLE composerHeaders(composerId TEXT,workspaceId TEXT);
        INSERT INTO composerHeaders VALUES('c2','id');
        CREATE TABLE cursorDiskKV(key TEXT PRIMARY KEY,value TEXT);
        INSERT INTO cursorDiskKV VALUES('composerData:c2',?),
            ('composerConvHeaders:c2:000000','[{"bubbleId":"u","type":1},{"bubbleId":"a","type":2}]'),
            ('bubbleId:c2:u','{"type":1,"text":"question"}'),
            ('bubbleId:c2:a','{"type":2,"toolFormerData":{"toolCallId":"call","name":"run_terminal_command_v2","status":"error","rawArgs":"PRIVATE"}}'),
            ('bubbleId:c2:orphan','{"type":2,"toolFormerData":{"toolCallId":"other","name":"Read"}}');`,
		`{"headerLog":{"count":2,"chunkCount":1}}`)
	if err != nil {
		t.Fatal(err)
	}
	ag := database("antigravity", "antigravity-cli/conversation_summaries.db")
	uris, _ := json.Marshal([]string{uri.String()})
	_, err = ag.Exec(`CREATE TABLE conversation_summaries(conversation_id TEXT,workspace_uris TEXT,app_data_dir TEXT);
        INSERT INTO conversation_summaries VALUES ('c3',?,'antigravity-ide');`, string(uris))
	if err != nil {
		t.Fatal(err)
	}
	log := prepare("antigravity", "antigravity-ide/brain/c3/.system_generated/logs/transcript.jsonl")
	if err := os.WriteFile(log, []byte(`{"type":"USER_INPUT","source":"USER_EXPLICIT","step_index":1,"content":"question"}
{"type":"PLANNER_RESPONSE","source":"MODEL","step_index":2,"tool_calls":[{"name":"run_command","args":"PRIVATE"}]}
{"type":"RUN_COMMAND","status":"ERROR","content":"PRIVATE"}
`), 0600); err != nil {
		t.Fatal(err)
	}
	for host := range roots {
		if err := svc.RescanSource(t.Context(), host); err != nil {
			t.Fatal(host, err)
		}
	}
	page, err := svc.History(t.Context(), HistoryFilter{Project: cwd})
	if err != nil || len(page.Threads) != 3 {
		t.Fatalf("missing source %+v %v", page, err)
	}
	for _, thread := range page.Threads {
		got, err := svc.HistoryTools(t.Context(), thread)
		if err != nil || got.Calls != 1 || got.Partial || got.Groups[0].Label != "执行命令" {
			t.Fatalf("%s %+v %v", thread.Host, got, err)
		}
		if thread.Host == "cursor" {
			if got.Unknown != 1 {
				t.Fatal(got)
			}
		} else if got.Groups[0].Failed != 1 {
			t.Fatal(got)
		}
		if thread.Host == "cursor_ide" {
			if err := os.WriteFile(workspace, []byte(`{"folder":"file:///different"}`), 0600); err != nil {
				t.Fatal(err)
			}
			if got, err = svc.HistoryTools(t.Context(), thread); !errors.Is(err, ErrHistoryUnavailable) || got.Calls != 0 {
				t.Fatal("stale workspace", got, err)
			}
		}
		if thread.Host == "antigravity" {
			if _, err := ag.Exec("UPDATE conversation_summaries SET workspace_uris='[]'"); err != nil {
				t.Fatal(err)
			}
			if got, err = svc.HistoryTools(t.Context(), thread); !errors.Is(err, ErrHistoryUnavailable) || got.Calls != 0 {
				t.Fatal("stale project", got, err)
			}
		}
	}
}
