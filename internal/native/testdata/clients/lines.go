package clients

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

// Use distinct file stems even when Qwen Work and its legacy client share
// the synthetic clock. The collector deliberately merges migrated stems.
func lines(root, host, project, question, answer string, at int64) error {
	type object = map[string]any
	id := "session_" + host + "_" + strconv.FormatInt(at, 10)
	write := func(name string, rows ...object) error {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(f)
		for _, row := range rows {
			if err := enc.Encode(row); err != nil {
				f.Close()
				return err
			}
		}
		return f.Close()
	}
	block := func(kind, text string) object { return object{"type": kind, "text": text} }
	qtime, atime := at*1000, (at+1)*1000
	switch host {
	case "pi", "omp":
		return write("agent/sessions/project/"+id+".jsonl",
			object{"type": "session", "version": 3, "id": id, "cwd": project},
			object{"type": "message", "id": "u", "parentId": nil, "message": object{"role": "user", "timestamp": qtime, "content": question}},
			object{"type": "message", "id": "a", "parentId": "u", "message": object{"role": "assistant", "timestamp": atime, "content": []object{block("text", answer)}}})
	case "kimi":
		if err := write("session_index.jsonl", object{"sessionId": id, "workDir": project}); err != nil {
			return err
		}
		return write("sessions/wd_project/"+id+"/agents/main/wire.jsonl",
			object{"type": "turn.prompt", "time": qtime, "origin": object{"kind": "user"}, "input": []object{block("text", question)}},
			object{"type": "context.append_loop_event", "time": atime, "event": object{"type": "content.part", "part": block("text", answer)}})
	case "deepseek_harness":
		return write("sessions/"+id+"/session.v4.jsonl",
			object{"type": "session", "version": 4, "id": id, "cwd": project, "delegationDepth": 0},
			object{"type": "user/message", "seq": 0, "surfaceOp": "append", "time": qtime, "data": object{"id": "u", "source": object{"kind": "user"}, "content": question}},
			object{"type": "assistant/message", "seq": 1, "time": atime, "data": object{"message": object{"id": "a", "content": []object{block("text", answer)}}}})
	case "workbuddy", "codebuddy":
		return write("projects/demo/"+id+".jsonl",
			object{"type": "message", "role": "user", "id": "u", "sessionId": id, "cwd": project, "timestamp": qtime, "content": []object{block("input_text", question)}},
			object{"type": "message", "role": "assistant", "id": "a", "parentId": "u", "timestamp": atime, "content": []object{block("output_text", answer)}})
	case "kiro":
		stem := "sessions/cli/" + id
		if err := write(stem+".json", object{"cwd": project}); err != nil {
			return err
		}
		turn := func(kind, body string, ts int64) object {
			return object{"kind": kind, "data": object{"meta": object{"timestamp": ts}, "content": []object{{"kind": "text", "data": body}}}}
		}
		return write(stem+".jsonl", turn("Prompt", question, qtime), turn("AssistantMessage", answer, atime))
	case "qoder", "qwen_work", "qwen_legacy":
		return write("projects/demo/"+id+".jsonl",
			object{"type": "user", "uuid": "u", "sessionId": id, "cwd": project, "timestamp": qtime, "message": object{"role": "user", "content": question}},
			object{"type": "assistant", "uuid": "a", "parentUuid": "u", "timestamp": atime, "message": object{"role": "assistant", "content": []object{block("text", answer)}}},
			object{"type": "active-leaf", "leafUuid": "a"})
	case "grok":
		dir := "sessions/project/" + id + "/"
		if err := write(dir+"summary.json", object{"info": object{"cwd": project}}); err != nil {
			return err
		}
		event := func(kind, body string, ts int64) object {
			update := object{"sessionUpdate": kind}
			if body != "" {
				update["content"] = block("text", body)
			}
			return object{"timestamp": ts, "params": object{"update": update}}
		}
		return write(dir+"updates.jsonl", event("user_message_chunk", question, qtime), event("agent_message_chunk", answer, atime), event("turn_completed", "", atime))
	default:
		return fmt.Errorf("unsupported line fixture source %q", host)
	}
}
