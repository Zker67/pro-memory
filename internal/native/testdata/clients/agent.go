package clients

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	_ "modernc.org/sqlite"
)

// agent writes a conversation under a new fixture directory. The ID depends
// only on the synthetic clock, so a replay recreates the same native turns.
func agent(root, host, project, question, answer string, at int64) error {
	id := "preview-" + strconv.FormatInt(at, 10)
	stamp := time.Unix(at, 0).UTC()
	type object = map[string]any
	write := func(name string, body []byte) error {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		if _, err := f.Write(body); err != nil {
			f.Close()
			return err
		}
		return f.Close()
	}
	rows := func(name string, entries ...any) error {
		var data bytes.Buffer
		enc := json.NewEncoder(&data)
		for _, entry := range entries {
			if err := enc.Encode(entry); err != nil {
				return err
			}
		}
		return write(name, data.Bytes())
	}
	switch host {
	case "copilot":
		const name = "session-store.db"
		if err := write(name, nil); err != nil {
			return err
		}
		db, err := sql.Open("sqlite", filepath.Join(root, name))
		if err != nil {
			return err
		}
		defer db.Close()
		if _, err := db.Exec(`CREATE TABLE sessions(id TEXT PRIMARY KEY,cwd TEXT);
   CREATE TABLE turns(session_id TEXT,turn_index INTEGER,user_message TEXT,assistant_response TEXT,timestamp TEXT)`); err != nil {
			return err
		}
		if _, err := db.Exec("INSERT INTO sessions VALUES(?,?)", id, project); err != nil {
			return err
		}
		_, err = db.Exec("INSERT INTO turns VALUES(?,0,?,?,?)", id, question, answer, stamp.Format(time.DateTime))
		return err
	case "openclaw":
		return rows(filepath.Join("main", "sessions", id+".jsonl"),
			object{"type": "session", "id": id, "cwd": project},
			object{"type": "message", "id": "u", "message": object{"role": "user", "content": question, "timestamp": at * 1000}},
			object{"type": "message", "id": "a", "parentId": "u", "message": object{"role": "assistant", "content": answer, "timestamp": (at + 1) * 1000}})
	case "kilocode":
		if err := rows(filepath.Join(id, "history_item.json"), object{"workspace": project, "id": id}); err != nil {
			return err
		}
		return rows(filepath.Join(id, "api_conversation_history.json"), []object{
			{"role": "user", "ts": at * 1000, "content": "<task>" + question + "</task>"},
			{"role": "assistant", "ts": (at + 1) * 1000, "content": []object{{"type": "tool_use", "name": "attempt_completion", "input": object{"result": answer}}}},
		})
	case "craft":
		return rows(filepath.Join("team", "sessions", id, "session.jsonl"),
			object{"workingDirectory": project},
			object{"type": "user", "id": "u", "timestamp": at * 1000, "content": question},
			object{"type": "assistant", "id": "a", "timestamp": (at + 1) * 1000, "content": answer})
	case "doubao":
		// Local task trajectories do not contain a project path. The initial
		// assignment and response share the time that the task was assigned.
		dir := filepath.Join(id, "agents", "m_demo", "system")
		assignment := "- Role: main\n## [" + stamp.Format(time.RFC3339) + "] 需求\n" + question + "\n"
		if err := write(filepath.Join(dir, "assignment.md"), []byte(assignment)); err != nil {
			return err
		}
		return rows(filepath.Join(dir, "trajectory.jsonl"), object{"role": "assistant", "content": answer})
	case "grok_bot":
		return rows(id+".json", object{"conversationId": id, "cwd": project, "responses": []object{
			{"responseId": "u", "sender": "human", "message": question, "timestamp": at * 1000},
			{"responseId": "a", "parentResponseId": "u", "sender": "grok", "message": answer, "timestamp": (at + 1) * 1000},
		}})
	case "trae_cn":
		return rows(id+".jsonl",
			object{"sessionId": id, "id": "u", "role": "user", "cwd": project, "content": question, "timestamp": at * 1000},
			object{"sessionId": id, "id": "a", "parentId": "u", "role": "assistant", "content": answer, "timestamp": (at + 1) * 1000})
	default:
		return fmt.Errorf("unsupported fixture host %q", host)
	}
}
