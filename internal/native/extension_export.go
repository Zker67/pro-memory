package native

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Zker67/pro-memory/internal/redact"
)

// Storage formats checked against MemoDock v0.0.29 (collect_text.go, trae.go)
// and Wake v0.10.4 (qoder.rs, grok_bot.rs). Keep the existing native record
// identity and do not synthesize timestamps for undated imports.
// Only local transcripts are eligible. In particular, no Trae hook is installed,
// no protected client database is opened, and no referenced media is resolved.
func matchExportSource(host, path string) bool {
	if host != "opencode" && host != "grok_bot" && host != "qwen_work" && host != "trae_cn" {
		return false
	}
	name := strings.ToLower(filepath.Base(path))
	if host == "qwen_work" && cliSubagentDir(path) != "" {
		return qwenProject(path)
	}
	if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "agent-") {
		return false
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for _, skip := range []string{"auth", "credentials", "config", "settings", "oauth", "mcp", "secret", "token", "package", "accounts", "session-index"} {
		if strings.HasPrefix(base, skip) {
			return false
		}
	}
	dir := filepath.Dir(path)
	switch host {
	case "opencode":
		return ext == ".json" && (filepath.Base(dir) == "session" || filepath.Base(filepath.Dir(dir)) == "session")
	case "trae_cn":
		return ext == ".jsonl" || ext == ".md"
	case "grok_bot":
		if filepath.Base(dir) == "sand-client-persistence" {
			return ext == ".kblob" || ext == ".blob" && grokSession(name) != ""
		}
		return ext == ".json"
	case "qwen_work":
		if ext != ".json" && ext != ".jsonl" {
			return false
		}
		switch qwenLayout(path) {
		case "projects":
			if ext == ".jsonl" {
				return cliProjectFile(path, true)
			}
			return !strings.HasSuffix(name, ".meta.json") && name != "state.json" && name != "journal.json" && name != "memory.json"
		case "export":
			return true
		}
		return strings.HasPrefix(base, "qwen") || strings.HasPrefix(base, "session") || strings.HasPrefix(base, "chat") || strings.HasPrefix(base, "history") || strings.HasPrefix(base, "conversation")
	}
	return false
}

var errExportFormat = errors.New("invalid local conversation export")

// Prefer the nearest storage layout. A custom export folder may itself
// live under an unrelated directory called "projects".
func qwenLayout(path string) string {
	for d := filepath.Dir(path); ; d = filepath.Dir(d) {
		switch strings.ToLower(filepath.Base(d)) {
		case "projects":
			return "projects"
		case "sessions", "chats", "transcripts", "history", "conversations":
			return "export"
		case "transcript":
			if strings.EqualFold(filepath.Base(filepath.Dir(filepath.Dir(d))), "projects") {
				return "projects"
			}
			return "export"
		}
		if filepath.Dir(d) == d {
			return ""
		}
	}
}

// Qwen Work project logs use Qoder's rewindable active-leaf transcript.
func qwenProject(path string) bool {
	return qwenLayout(path) == "projects" && cliProjectFile(path, true)
}

func exportLinesFile(host, path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".jsonl") && (host == "trae_cn" || host == "qwen_work" && !qwenProject(path))
}

const maxExportSize = 64 << 20

// Open snapshots under the same grant as the scanner and never consume bytes
// beyond its checkpoint, even when the client appends during this pass.
func parseExportSource(ctx context.Context, host, path, root string, start Cursor, size int64, emit func(Record) error) (Cursor, error) {
	if err := ctx.Err(); err != nil {
		return start, err
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) || !matchExportSource(host, path) || size < 0 || start.Offset < 0 || start.Offset > size {
		return start, errExportFormat
	}
	if host == "trae_cn" && filepath.Dir(rel) != "." {
		return start, nil
	}
	if host == "qwen_work" && qwenProject(path) {
		return parseCLISource(ctx, "qoder", path, root, start, size, emit)
	}
	f, err := os.OpenInRoot(root, rel)
	if err != nil {
		return start, err
	}
	defer f.Close()
	ext := strings.ToLower(filepath.Ext(path))
	fallback := "file:" + key(host, canonical(rel))
	if ext == ".jsonl" {
		return exportLines(ctx, io.NewSectionReader(f, start.Offset, size-start.Offset), fallback, start, emit)
	}
	if size > maxExportSize {
		return start, errors.New("conversation snapshot exceeds 64 MiB")
	}
	r := io.NewSectionReader(f, 0, size)
	if ext == ".blob" || ext == ".kblob" {
		return Cursor{}, parseGrokReplica(ctx, filepath.Base(path), r, emit)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return start, err
	}
	if ext == ".md" {
		return Cursor{}, traeMarkdown(ctx, data, emit)
	}
	data = bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
	var doc map[string]any
	var rows []any
	if len(data) > 0 && data[0] == '[' {
		err = json.Unmarshal(data, &rows)
	} else {
		err = json.Unmarshal(data, &doc)
		if err == nil && doc == nil {
			return start, errExportFormat
		}
		for _, field := range []string{"messages", "history", "turns", "responses"} {
			if rows, _ = doc[field].([]any); len(rows) > 0 {
				break
			}
		}
	}
	if err != nil {
		return start, errExportFormat
	}
	if exportHidden(doc) {
		return Cursor{}, nil
	}
	st := exportState{
		Session:  extraFirst(doc, "sessionId", "id", "conversationId"),
		CWD:      extraFirst(doc, "directory", "cwd", "workspace", "projectRoot"),
		Subagent: host == "opencode" && extraFirst(doc, "parentID", "parentId") != "" && doc["taskType"] != "fork",
	}
	if host == "opencode" && len(rows) == 0 {
		if st.Session == "" {
			st.Session = openCodeFileID(path)
		}
		recordMetadata(ctx, SessionMetadata{Session: redact.Sanitize(st.Session), Title: transcriptMeta(doc, "title")})
		return Cursor{}, parseOpenCodeFiles(ctx, root, path, st, emit)
	}
	if st.Session == "" {
		st.Session = fallback
	}
	recordMetadata(ctx, SessionMetadata{Session: st.Session, Title: transcriptMeta(doc, "title"), Model: transcriptMeta(doc, "model")})
	for _, item := range rows {
		if err := ctx.Err(); err != nil {
			return start, err
		}
		row, ok := item.(map[string]any)
		if !ok {
			return start, errExportFormat
		}
		if nested, ok := row["response"].(map[string]any); ok && host == "grok_bot" {
			if exportHidden(row) {
				continue
			}
			row = nested
		}
		if rec := st.message(row); rec.Text != "" {
			if err := emit(rec); err != nil {
				return start, err
			}
		}
	}
	return Cursor{}, nil
}

type exportState struct {
	Session, CWD string
	Sequence     int
	Subagent     bool
}

func exportHidden(row map[string]any) bool {
	switch row["type"] {
	case "analysis", "reasoning", "thinking", "tool", "tool_result", "tool_call", "tool_use", "function_call", "function_call_output", "system", "developer":
		return true
	}
	return row["hidden"] == true || row["isHidden"] == true || row["ignored"] == true ||
		row["synthetic"] == true || row["isMeta"] == true || row["isCompactSummary"] == true ||
		row["thought"] == true || row["isThinking"] == true || row["isPartial"] == true ||
		row["channel"] == "analysis" || row["visible"] == false || row["deleted"] == true
}

func exportText(raw any) string {
	switch v := raw.(type) {
	case string:
		return transcriptText(v)
	case []any:
		var lines []string
		for _, block := range v {
			if s := exportText(block); s != "" {
				lines = append(lines, s)
			}
		}
		return strings.Join(lines, "\n")
	case map[string]any:
		if !exportHidden(v) {
			switch v["type"] {
			case "text", "input_text", "output_text", nil:
				return transcriptText(transcriptString(v, "text"))
			}
		}
	}
	return ""
}

func (s *exportState) message(row map[string]any) Record {
	s.Sequence++
	msg, _ := row["message"].(map[string]any)
	if exportHidden(row) || exportHidden(msg) {
		return Record{}
	}
	if session := extraFirst(row, "sessionId", "sessionID", "conversationId"); session != "" {
		s.Session = session
	}
	if cwd := extraFirst(row, "cwd", "workspace", "directory"); cwd != "" {
		s.CWD = cwd
	}
	role := strings.ToLower(extraFirst(row, "role", "sender", "type"))
	if role == "" || role == "message" || role == "response" {
		role = transcriptMeta(msg, "role")
	}
	switch role {
	case "user", "assistant":
	case "human":
		role = "user"
	case "model", "qwen", "grok":
		role = "assistant"
	default:
		return Record{}
	}
	text := exportText(msg["content"])
	if text == "" {
		for _, field := range []string{"content", "parts", "text", "message"} {
			if value := row[field]; value != nil {
				text = exportText(value)
				break
			}
		}
	}
	if text == "" {
		return Record{}
	}
	id := extraFirst(row, "uuid", "id", "responseId", "messageId")
	if id == "" {
		id = transcriptMeta(msg, "id")
	}
	if id == "" {
		id = extraSnapshotID(row, s.Sequence, "")
	}
	times, _ := row["time"].(map[string]any)
	ts := transcriptStamp(times["created"])
	for _, field := range []string{"timestamp", "createdAt", "created_at", "createTime"} {
		if ts != 0 {
			break
		}
		ts = transcriptStamp(row[field])
	}
	return Record{Session: s.Session, CWD: s.CWD, ID: id, Role: role, Text: text, Timestamp: ts,
		Parent: extraFirst(row, "logicalParentUuid", "parentUuid", "parentId", "parentID", "parentResponseId"),
		Branch: extraFirst(row, "branchId", "agentId"), Subagent: s.Subagent || row["isSidechain"] == true}
}

func exportLines(ctx context.Context, r io.Reader, session string, start Cursor, emit func(Record) error) (Cursor, error) {
	state := exportState{Session: session}
	if start.Offset > 0 && (json.Unmarshal([]byte(start.State), &state) != nil || state.Session == "") {
		return start, errExportFormat
	}
	in := bufio.NewReaderSize(r, 64<<10)
	next := start
	for {
		if err := ctx.Err(); err != nil {
			return start, err
		}
		line, err := transcriptLine(in)
		if err == io.EOF {
			break
		}
		if err != nil {
			return start, err
		}
		next.Offset += int64(len(line))
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var row map[string]any
		if json.Unmarshal(line, &row) != nil || row == nil {
			return start, fmt.Errorf("%w at byte %d", errExportFormat, next.Offset)
		}
		if rec := state.message(row); rec.Text != "" {
			if err := emit(rec); err != nil {
				return start, err
			}
		}
	}
	data, err := json.Marshal(state)
	if err != nil {
		return start, err
	}
	next.State = string(data)
	return next, nil
}
