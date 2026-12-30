package clients

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	_ "modernc.org/sqlite"
)

// database creates a new synthetic client store. Never open an existing
// database, even if a preview was accidentally pointed at a live profile.
func database(root, host, project, question, answer string, at int64) error {
	name := map[string]string{
		"cursor_ide": "globalStorage/state.vscdb",
		"hermes":     "state.db",
		"opencode":   "opencode.db",
		"kilo":       "kilo.db",
		"zcode":      "cli/db/db.sqlite",
		"mimo":       "mimocode.db",
		"devin":      "cli/sessions.db",
	}[host]
	if name == "" {
		return fmt.Errorf("unsupported database fixture %q", host)
	}
	path := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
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
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	exec := func(query string, args ...any) {
		if err == nil {
			_, err = tx.Exec(query, args...)
		}
	}
	id := "preview-" + strconv.FormatInt(at, 10)
	switch host {
	case "cursor_ide":
		exec("CREATE TABLE cursorDiskKV(key TEXT PRIMARY KEY, value TEXT)")
		exec(`INSERT INTO cursorDiskKV VALUES
			(?, json_object('workspaceIdentifier',json_object('uri',json_object('fsPath',?)),
				'fullConversationHeadersOnly',json('[{"bubbleId":"u","type":1},{"bubbleId":"a","type":2}]'))),
			(?, json_object('createdAt',?,'text',?)),
			(?, json_object('createdAt',?,'text',?))`,
			"composerData:"+id, project,
			"bubbleId:"+id+":u", at*1000, question,
			"bubbleId:"+id+":a", (at+1)*1000, answer)
	case "hermes":
		exec(`CREATE TABLE sessions(id TEXT PRIMARY KEY, cwd TEXT);
			CREATE TABLE messages(id INTEGER PRIMARY KEY, session_id TEXT, role TEXT, content TEXT, timestamp REAL)`)
		exec("INSERT INTO sessions VALUES(?,?)", id, project)
		exec(`INSERT INTO messages VALUES (1,?,'user',?,?), (2,?,'assistant',?,?)`,
			id, question, at, id, answer, at+1)
	case "devin":
		exec(`CREATE TABLE sessions(id TEXT PRIMARY KEY, working_directory TEXT, main_chain_id INTEGER);
			CREATE TABLE message_nodes(row_id INTEGER PRIMARY KEY, session_id TEXT, node_id INTEGER,
				parent_node_id INTEGER, created_at INTEGER, chat_message TEXT)`)
		exec("INSERT INTO sessions VALUES(?,?,2)", id, project)
		exec(`INSERT INTO message_nodes VALUES
			(1,?,1,NULL,?,json_object('role','user','content',?)),
			(2,?,2,1,?,json_object('role','assistant','content',?))`,
			id, at, question, id, at+1, answer)
	default:
		// OpenCode, Kilo CLI, ZCode and MiMo share the v1 message/part layout.
		exec(`CREATE TABLE session(id TEXT PRIMARY KEY, directory TEXT);
			CREATE TABLE message(id TEXT PRIMARY KEY, session_id TEXT, time_created INTEGER, data TEXT);
			CREATE TABLE part(id TEXT PRIMARY KEY, message_id TEXT, data TEXT)`)
		exec("INSERT INTO session VALUES(?,?)", id, project)
		exec(`INSERT INTO message VALUES
			('u',?,?,'{"role":"user"}'),
			('a',?,?,'{"role":"assistant","parentID":"u"}')`,
			id, at*1000, id, (at+1)*1000)
		exec(`INSERT INTO part VALUES
			('p1','u',json_object('type','text','text',?)),
			('p2','a',json_object('type','text','text',?))`, question, answer)
	}
	if err != nil {
		return fmt.Errorf("seed %s fixture: %w", host, err)
	}
	return tx.Commit()
}
