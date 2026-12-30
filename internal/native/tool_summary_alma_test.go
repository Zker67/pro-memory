package native

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/store"
)

func TestAlmaToolsScopedBranchAndBudget(t *testing.T) {
	db, path := dbFixture(t, almaDB, `PRAGMA journal_mode=WAL;
	CREATE TABLE chat_threads(id TEXT PRIMARY KEY,metadata TEXT,parent_thread_id TEXT,is_incognito INT,workspace_id TEXT);
	CREATE TABLE workspaces(id TEXT PRIMARY KEY,path TEXT,is_temporary INT);
	CREATE TABLE chat_messages(id TEXT PRIMARY KEY,thread_id TEXT,message TEXT,metadata TEXT,parent_tool_call_id TEXT);
	INSERT INTO chat_threads VALUES
	('s','{"activePath":["old-copy","bad","s--tool","call","child","foreign","user"]}','parent',0,'w'),
	('hidden','{}',NULL,1,NULL),('run','{"personalRun":{"kind":"dispatch"}}',NULL,0,NULL),('other','{}',NULL,0,NULL);
	INSERT INTO chat_messages VALUES
	('s--old-copy','s','{"role":"assistant","parts":[{"type":"tool-Bash","toolCallId":"parent"}]}','{"slotId":"parent--x"}',NULL),
	('s--bad','s','{"role":"assistant","parts":[{"type":"tool-Bash","toolCallId":"bad"}]}','{"isDeleted":true}',NULL),
	('s--tool','s','{"role":"assistant","parts":[{"type":"tool-raw","toolName":"Bash","toolCallId":"a","state":"input-available","input":{"private":"SECRET"}},{"type":"tool-raw","toolName":"Bash","toolCallId":"a","state":"output-error","errorText":"SECRET"},{"type":"tool-Read","toolCallId":"b","state":"output-available","output":"SECRET"},{"type":"dynamic-tool","toolName":"SECRET","toolCallId":"c","state":"input-streaming"},{"type":"tool-Bash","toolCallId":"bad","hidden":true}]}',NULL,NULL),
	('s--call','s','{"role":"assistant","parts":[{"type":"dynamic-tool","toolName":"mcp__secret","toolCallId":"d","state":"output-available"}]}',NULL,NULL),
	('s--child','s','{"role":"assistant","parts":[{"type":"tool-Bash","toolCallId":"child"}]}',NULL,'sub'),
	('s--inactive','s','{"role":"assistant","parts":[{"type":"tool-Bash","toolCallId":"inactive"}]}',NULL,NULL),
	('s--user','s','{"role":"user","parts":[{"type":"tool-Bash","toolCallId":"user"}]}',NULL,NULL),
	('s--foreign','s','{"threadId":"other","role":"assistant","parts":[{"type":"tool-Bash","toolCallId":"foreign"}]}',NULL,NULL),
	('outside','other','malformed',NULL,NULL);`)
	root := filepath.Dir(path)
	project := t.TempDir()
	if _, err := db.Exec("INSERT INTO workspaces VALUES('w',?,0)", project); err != nil {
		t.Fatal(err)
	}
	read := func(session, project string) (toolTally, error) {
		tally := toolTally{calls: make(map[string]toolCall)}
		err := withNativeDB(t.Context(), path, func(tx *sql.Tx) error { return tally.almaTools(t.Context(), tx, session, project, root) })
		return tally, err
	}
	got, err := read("s", project)
	if err != nil || got.partial || got.dbRows != 6 || len(got.calls) != 4 || len(got.groups) != 4 || got.calls["a"].result != toolFailure || got.calls["b"].result != toolSuccess || got.calls["c"].result != toolUnknown || got.calls["d"].result != toolSuccess {
		t.Fatalf("tally %+v %v", got, err)
	}
	raw, _ := json.Marshal(got.groups)
	if strings.Contains(strings.ToLower(string(raw)), "secret") {
		t.Fatal("raw content in summary")
	}
	for _, tc := range [][2]string{{"missing", project}, {"s", t.TempDir()}, {"s", store.HistoryUnassigned}, {"hidden", store.HistoryUnassigned}, {"run", store.HistoryUnassigned}} {
		if got, err := read(tc[0], tc[1]); err == nil || len(got.calls) != 0 {
			t.Fatal("another scope accepted", tc[0])
		}
	}
	if _, err := db.Exec("UPDATE workspaces SET is_temporary=1;UPDATE chat_messages SET message=zeroblob(2097153) WHERE id='s--tool'"); err != nil {
		t.Fatal(err)
	}
	if _, err = read("s", project); err == nil {
		t.Fatal("old workspace accepted")
	}
	got, err = read("s", store.HistoryUnassigned)
	if err != nil || !got.partial || len(got.calls) != 1 {
		t.Fatalf("oversized row %+v %v", got, err)
	}
}
