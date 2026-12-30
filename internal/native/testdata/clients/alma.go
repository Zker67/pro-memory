package clients

import (
	"database/sql"
	"os"
	"path/filepath"
	"strconv"
)

func alma(root, project, question, answer string, at int64) error {
	path := filepath.Join(root, "chat_threads.db")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TABLE workspaces(id TEXT PRIMARY KEY,path TEXT);
		CREATE TABLE chat_threads(id TEXT PRIMARY KEY,title TEXT,model TEXT,metadata TEXT,workspace_id TEXT,is_incognito INTEGER);
		CREATE TABLE chat_messages(id TEXT PRIMARY KEY,thread_id TEXT,timestamp INTEGER,message TEXT,parent_tool_call_id TEXT,metadata TEXT);
        CREATE TABLE memories(id TEXT PRIMARY KEY,content TEXT NOT NULL,metadata TEXT NOT NULL,thread_id TEXT,message_id TEXT,created_at TEXT NOT NULL,updated_at TEXT NOT NULL,user_id TEXT);
        CREATE TABLE thread_trash(thread_id TEXT);
        CREATE TABLE memory_archive(original_id TEXT);
        INSERT INTO memories VALUES('demo','每周五检查离线副本。','{}',NULL,NULL,'1','2',NULL);`); err != nil {
		return err
	}
	if _, err = db.Exec("INSERT INTO workspaces VALUES('w',?)", project); err != nil {
		return err
	}
	sid := "preview-" + strconv.FormatInt(at, 10)
	if _, err = db.Exec(`INSERT INTO chat_threads VALUES(?, 'Preview', 'local:preview',json_object('activePath',json_array(?,?)), 'w', 0)`, sid, sid+"--q", sid+"--a"); err != nil {
		return err
	}
	for i, item := range []struct{ id, role, text string }{{"q", "user", question}, {"old", "assistant", "obsolete"}, {"a", "assistant", answer}} {
		if _, err = db.Exec(`INSERT INTO chat_messages VALUES(?,?,?,json_object('role',?,'parts',json_array(json_object('type','text','text',?))),NULL,'{}')`, sid+"--"+item.id, sid, at+int64(i), item.role, item.text); err != nil {
			return err
		}
	}
	return nil
}
