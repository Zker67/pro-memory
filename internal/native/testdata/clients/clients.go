// Package clients generates small, synthetic client stores in isolated test
// directories. Every preview exercises the real file readers and the database.
package clients

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Write creates a new, empty source root. Never append to an existing client.
func Write(root, host, project, question, answer string, at int64) error {
	if err := os.Mkdir(root, 0700); err != nil {
		return err
	}
	switch host {
	case "alma":
		return alma(root, project, question, answer, at)
	case "finch":
		return finch(root, project, question, answer, at)
	case "cursor_ide", "hermes", "opencode", "kilo", "zcode", "mimo", "devin":
		return database(root, host, project, question, answer, at)
	case "copilot", "openclaw", "kilocode", "craft", "doubao", "grok_bot", "trae_cn":
		return agent(root, host, project, question, answer, at)
	case "pi", "omp", "kimi", "deepseek_harness", "workbuddy", "codebuddy", "kiro", "qoder", "qwen_work", "qwen_legacy", "grok":
		return lines(root, host, project, question, answer, at)
	}
	type row = map[string]any
	sid := "sample-" + host
	path := filepath.Join(root, sid+".jsonl")
	var records []row
	timestamp := func(n int64) string { return time.Unix(at+n, 0).UTC().Format(time.RFC3339) }
	switch host {
	case "codex":
		path = filepath.Join(root, "sessions", sid+".jsonl")
		records = []row{
			{"type": "session_meta", "payload": row{"id": sid, "cwd": project}},
			{"type": "event_msg", "timestamp": timestamp(0), "payload": row{"type": "user_message", "message": question}},
			{"type": "event_msg", "timestamp": timestamp(1), "payload": row{"type": "agent_message", "message": answer}},
		}
	case "antigravity":
		path = filepath.Join(root, "brain", sid, ".system_generated", "logs", "transcript.jsonl")
		records = []row{
			{"type": "SYSTEM_MESSAGE", "source": "SYSTEM_SDK", "workspacePaths": []string{project}},
			{"type": "USER_INPUT", "step_index": 1, "created_at": at, "content": "<USER_REQUEST>" + question + "</USER_REQUEST>"},
			{"type": "PLANNER_RESPONSE", "step_index": 2, "created_at": at + 1, "content": answer},
		}
	case "gemini":
		path = filepath.Join(root, "session-sample.json")
		records = []row{{"sessionId": sid, "cwd": project, "messages": []row{
			{"id": "u", "type": "user", "timestamp": timestamp(0), "content": question},
			{"id": "a", "type": "gemini", "timestamp": timestamp(1), "content": answer},
		}}}
	case "claude", "factory", "cursor":
		if host == "cursor" {
			path = filepath.Join(root, "agent-transcripts", sid, sid+".jsonl")
		}
		for i, role := range []string{"user", "assistant"} {
			records = append(records, row{"id": role, "uuid": role, "type": role, "sessionId": sid, "cwd": project, "timestamp": timestamp(int64(i)), "message": row{"role": role, "content": []string{question, answer}[i]}})
		}
	default:
		return fmt.Errorf("source %q has no fixture", host)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(file)
	for _, r := range records {
		if err = enc.Encode(r); err != nil {
			file.Close()
			return err
		}
	}
	return file.Close()
}
