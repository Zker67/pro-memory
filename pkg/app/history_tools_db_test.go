package app

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
)

func TestHistoryToolsDatabase(t *testing.T) {
	for _, host := range []string{"opencode", "kilo"} {
		t.Run(host, func(t *testing.T) {
			svc, base := openTest(t)
			root := filepath.Join(base, "sessions")
			folder := filepath.Join(root, "profile")
			if err := os.MkdirAll(folder, 0700); err != nil {
				t.Fatal(err)
			}
			cfg := svc.Config()
			cfg.Collector.Roots = map[string]string{host: root}
			if err := config.Save(svc.Home(), cfg); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(folder, host+".db")
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			run := func(q string, args ...any) {
				t.Helper()
				if _, err := db.Exec(q, args...); err != nil {
					t.Fatal(err)
				}
			}
			run("PRAGMA journal_mode=WAL")
			run(`CREATE TABLE session(id TEXT PRIMARY KEY,directory TEXT);
                 CREATE TABLE message(id TEXT PRIMARY KEY,session_id TEXT,data TEXT);
                 CREATE TABLE part(id TEXT PRIMARY KEY,session_id TEXT,message_id TEXT,data TEXT);`)
			run("INSERT INTO session VALUES('s',?)", base)
			run(`INSERT INTO message VALUES ('u','s','{"role":"user"}'),('a','s','{"role":"assistant"}');
                INSERT INTO part VALUES ('q','s','u','{"type":"text","text":"question"}'),
                    ('p','s','a','{"type":"tool","callID":"c","tool":"mcp__PRIVATE__read","state":{"status":"error","input":"PRIVATE"}}'),
                    ('f','other','a','{"type":"tool","callID":"foreign","tool":"Read","state":{"status":"completed"}}');`)
			if host == "opencode" {
				run(`CREATE TABLE session_message(id TEXT,session_id TEXT,type TEXT,seq INTEGER,data TEXT);
                     CREATE TABLE session_part(message_id TEXT,session_id TEXT,type TEXT,ordinal INTEGER,data TEXT);
                     INSERT INTO session_message VALUES('u','s','user',0,'{"text":"next question"}'),
                         ('a','s','assistant',1,'{"content":[{"type":"tool","id":"m","name":"update_plan","state":{"status":"completed"}}]}');
                     INSERT INTO session_part VALUES ('a','s','tool',0,'{"id":"s","name":"Read","state":{"status":"error","output":"PRIVATE"}}'),
                         ('a','other','tool',1,'{"id":"foreign","name":"Bash"}');`)
			}
			if err := svc.RescanSource(t.Context(), host); err != nil {
				t.Fatal(err)
			}
			page, err := svc.History(t.Context(), HistoryFilter{Project: base})
			if err != nil || len(page.Threads) != 1 {
				t.Fatal(page, err)
			}
			selected := page.Threads[0]
			got, err := svc.HistoryTools(t.Context(), selected)
			if err != nil || got.Partial || got.Unknown != 0 {
				t.Fatal(got, err)
			}
			if host == "opencode" {
				if got.Calls != 2 || len(got.Groups) != 2 || got.Groups[0].Succeeded != 1 || got.Groups[1].Failed != 1 {
					t.Fatal(got)
				}
			} else if got.Calls != 1 || got.Groups[0].Failed != 1 || got.Groups[0].Label != "MCP 工具" {
				t.Fatal(got)
			}
			run("UPDATE session SET directory=? WHERE id='s'", filepath.Join(base, "changed"))
			if got, err = svc.HistoryTools(t.Context(), selected); !errors.Is(err, ErrHistoryUnavailable) || got.Calls != 0 {
				t.Fatal("accepted changed WAL", got, err)
			}
		})
	}
}

func TestHistoryToolsHermes(t *testing.T) {
	svc, base := openTest(t)
	root := filepath.Join(base, "hermes")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := svc.Config()
	cfg.Collector.Roots = map[string]string{"hermes": root}
	if err := config.Save(svc.Home(), cfg); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE sessions(id TEXT PRIMARY KEY,cwd TEXT,hidden INTEGER);
    CREATE TABLE messages(id INTEGER PRIMARY KEY,session_id TEXT,role TEXT,content TEXT,timestamp INTEGER,display_order INTEGER,display_kind TEXT,tool_calls TEXT);
    INSERT INTO sessions VALUES ('s',?,0);
    INSERT INTO messages VALUES(1,'s','user','question',1,1,'',NULL),
        (2,'s','assistant','replaced',2,2,'','[{"id":"old","name":"Bash"}]'),
        (3,'s','assistant','hidden',3,2,'hidden','[{"id":"hidden","name":"Bash"}]'),
        (4,'s','assistant','answer',4,3,'','[{"id":"a","function":{"name":"Read","arguments":"PRIVATE"}},{"name":"Bash","arguments":"PRIVATE"}]');`, base)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.RescanSource(t.Context(), "hermes"); err != nil {
		t.Fatal(err)
	}
	page, err := svc.History(t.Context(), HistoryFilter{Project: base})
	if err != nil || len(page.Threads) != 1 {
		t.Fatal(page, err)
	}
	got, err := svc.HistoryTools(t.Context(), page.Threads[0])
	if err != nil || got.Calls != 2 || got.Unknown != 2 || got.Partial || len(got.Groups) != 2 {
		t.Fatal(got, err)
	}
}
