package native

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func matchExtra(host, path string) bool {
	name := strings.ToLower(filepath.Base(path))
	p := strings.ToLower(filepath.ToSlash(path))
	switch host {
	case "factory":
		return !strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".jsonl")
	case "cursor":
		if name == "state.vscdb" {
			return true
		}
		return strings.Contains("/"+p, "/agent-transcripts/") && strings.HasSuffix(name, ".jsonl")
	case "gemini":
		return strings.HasPrefix(name, "session-") && (strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".jsonl"))
	case "antigravity":
		return name == "transcript.jsonl" || name == "transcript_full.jsonl"
	}
	return false
}

var errExtraFormat = errors.New("unsupported native transcript format")

func parseExtra(ctx context.Context, host, path, root string, start Cursor, size int64, emit func(Record) error) (Cursor, error) {
	if !matchExtra(host, path) {
		return start, errExtraFormat
	}
	if err := ctx.Err(); err != nil {
		return start, err
	}
	if host == "factory" {
		return parseDroid(ctx, path, root, start, size, size, emit)
	}
	if host == "cursor" && strings.EqualFold(filepath.Base(path), "state.vscdb") {
		return parseCursorDB(ctx, path, root, start, emit)
	}
	f, err := os.Open(path)
	if err != nil {
		return start, err
	}
	defer f.Close()
	if host == "gemini" {
		return Cursor{}, parseGemini(ctx, io.NewSectionReader(f, 0, size), path, root, emit)
	}
	if start.Offset < 0 || start.Offset > size {
		return start, errors.New("invalid native cursor offset")
	}
	var st struct {
		transcriptState
		Recent     []string `json:",omitempty"`
		CursorTurn int64    `json:",omitempty"`
	}
	if start.Offset > 0 {
		if err := json.Unmarshal([]byte(start.State), &st); err != nil {
			return start, errors.New("invalid native cursor metadata")
		}
	} else {
		st.Session = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		if host == "antigravity" {
			dir := filepath.Dir(path)
			if filepath.Base(dir) == "logs" && filepath.Base(filepath.Dir(dir)) == ".system_generated" {
				dir = filepath.Dir(filepath.Dir(dir))
			}
			st.Session = filepath.Base(dir)
		}
		st.Subagent = strings.Contains(filepath.ToSlash(path), "/subagents/")
	}
	r := bufio.NewReaderSize(io.NewSectionReader(f, start.Offset, size-start.Offset), 64<<10)
	var full antigravityMirror
	defer full.close()
	seen := make(map[string]bool, len(st.Recent))
	for _, hash := range st.Recent {
		seen[hash] = true
	}
	next := start
	for {
		if err := ctx.Err(); err != nil {
			return start, err
		}
		line, err := transcriptLine(r)
		if err == io.EOF {
			break
		}
		if err != nil {
			return start, err
		}
		next.Offset += int64(len(line))
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var row map[string]any
		if json.Unmarshal(line, &row) != nil || row == nil {
			return start, fmt.Errorf("invalid %s JSON at byte %d", host, next.Offset)
		}
		st.Sequence++
		if host == "antigravity" {
			// The writer sometimes appends a verbatim group of steps a second
			// time. Do not let a replay change parentage or duplicate tool paths.
			// Keep a bounded tail across reads, never the event contents.
			if row["step_index"] != nil && row["created_at"] != nil && (row["type"] == "USER_INPUT" || row["type"] == "PLANNER_RESPONSE") {
				digest := fmt.Sprintf("%x", sha256.Sum256(bytes.TrimSpace(line)))
				if seen[digest] {
					continue
				}
				seen[digest] = true
				st.Recent = append(st.Recent, digest)
				if len(st.Recent) > 32 {
					st.Recent = st.Recent[len(st.Recent)-32:]
				}
			}
			if filepath.Base(path) == "transcript.jsonl" {
				if err := full.restore(ctx, root, path, st.Sequence, row); err != nil {
					return start, err
				}
			}
		}
		rec := extraRecord(host, row, &st.transcriptState)
		if host == "cursor" {
			extensionEventMetadata(ctx, host, st.Session, row)
		}
		if host == "antigravity" && extensionMetadataEnabled(ctx) {
			if model := antigravityModel(row); model != "" {
				recordMetadata(ctx, SessionMetadata{Session: st.Session, Model: model})
			}
		}
		if host == "cursor" {
			// Cursor CLI timestamps the turn, not each streamed assistant row.
			// Carry only this turn's clock across an incremental scan.
			switch {
			case row["type"] == "turn_ended":
				st.CursorTurn = 0
			case rec.Role == "user":
				st.CursorTurn = rec.Timestamp
			case rec.Role == "assistant" && rec.Timestamp == 0:
				rec.Timestamp = st.CursorTurn
			}
		}
		if rec.Text == "" {
			continue
		}
		if rec.ID == "" {
			rec.ID = transcriptFallbackID(st.Sequence, row, transcriptKey(rec.Role, rec.Text))
		}
		if rec.Parent == "" {
			rec.Parent = st.Last
		}
		rec.Session, rec.CWD, rec.Subagent = st.Session, st.CWD, st.Subagent
		rec.ModifiedFiles = st.Writes
		st.Last, st.Writes = rec.ID, nil
		if err := emit(rec); err != nil {
			return start, err
		}
	}
	if st.Sequence > 0 && st.Channel == "" {
		return start, errExtraFormat
	}
	raw, err := json.Marshal(st)
	next.State = string(raw)
	return next, err
}

func extraFirst(row map[string]any, keys ...string) string {
	for _, key := range keys {
		if v := transcriptMeta(row, key); v != "" {
			return v
		}
	}
	return ""
}

// Snapshot edits can reuse a position after a rewind. Use the original
// creation time (including fractions) and ancestry when available, never
// the mutable text or last-updated timestamp of a streaming reply.
func extraSnapshotID(row map[string]any, position int, previous string) string {
	id := "position:" + strconv.Itoa(position)
	parent := extraFirst(row, "parentId", "parentUuid", "parentMessageId", "parentBubbleId")
	if parent == "" {
		parent = previous
	}
	var created string
	for _, name := range []string{"createdAt", "timestamp", "created_at"} {
		switch v := row[name].(type) {
		case string:
			created = v
		case float64:
			created = strconv.FormatFloat(v, 'f', -1, 64)
		}
		if created != "" {
			break
		}
	}
	if created != "" || parent != "" {
		id += ":" + transcriptKey(created, parent)
	}
	return id
}

func extraTag(text, tag string) string {
	_, tail, found := strings.Cut(text, "<"+tag+">")
	if !found {
		return text
	}
	v, _, ok := strings.Cut(tail, "</"+tag+">")
	if !ok {
		return ""
	}
	return transcriptText(v)
}

// Antigravity may inline environment, hook, and transient system messages
// inside user input. An incomplete tag is not safe to treat as visible text.
func antigravityInput(text string) string {
	for _, tag := range []string{"ADDITIONAL_METADATA", "EPHEMERAL_MESSAGE", "HOOK_OUTPUT", "SYSTEM_MESSAGE", "USER_SETTINGS_CHANGE"} {
		for {
			before, tail, found := strings.Cut(text, "<"+tag+">")
			if !found {
				break
			}
			_, after, closed := strings.Cut(tail, "</"+tag+">")
			if !closed {
				return ""
			}
			text = before + after
		}
	}
	return extraTag(strings.TrimSpace(text), "USER_REQUEST")
}

func antigravityWorkspace(row map[string]any, previous string) string {
	dirs, _ := row["workspacePaths"].([]any)
	if len(dirs) > 1 {
		return ""
	}
	if len(dirs) == 1 {
		return transcriptMeta(map[string]any{"cwd": dirs[0]}, "cwd")
	}
	// Only the SDK's system entry is trusted to supply project metadata.
	var candidate string
	for line := range strings.SplitSeq(transcriptString(row, "content"), "\n") {
		key, raw, ok := strings.Cut(strings.Replace(line, "：", ":", 1), ":")
		if !ok {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "workspace path", "workspace root", "active workspace", "项目根路径":
			dir := strings.Trim(strings.TrimSpace(raw), "`\"")
			if !filepath.IsAbs(dir) && !strings.HasPrefix(dir, "/") {
				continue
			}
			if candidate != "" && candidate != dir {
				return ""
			}
			candidate = transcriptMeta(map[string]any{"cwd": dir}, "cwd")
		}
	}
	if candidate != "" {
		return candidate
	}
	return previous
}

func extraRecord(host string, row map[string]any, st *transcriptState) Record {
	kind := transcriptString(row, "type")
	rec := Record{ID: extraFirst(row, "id", "uuid", "messageId"), Parent: extraFirst(row, "parentId", "parentUuid"), Timestamp: transcriptStamp(row["timestamp"])}
	if cwd := extraFirst(row, "cwd", "projectRoot"); cwd != "" {
		st.CWD = cwd
	}
	if sid := extraFirst(row, "sessionId", "session_id"); sid != "" {
		st.Session = sid
	}
	if row["isSidechain"] == true {
		st.Subagent = true
	}
	switch host {
	case "cursor":
		// Failed or cancelled Cursor turns may contain only this terminal
		// event. Its status and error payload are not conversation content.
		if host == "cursor" && kind == "turn_ended" && row["status"] != nil {
			st.Channel = host
			return Record{}
		}
		msg, _ := row["message"].(map[string]any)
		if msg == nil {
			msg = row
		}
		rec.Role = transcriptString(msg, "role")
		if rec.Role == "" {
			rec.Role = transcriptString(row, "role")
		}
		if rec.Role != "user" && rec.Role != "assistant" {
			return Record{}
		}
		st.Channel = host
		if row["isMeta"] == true || row["isCompactSummary"] == true {
			return Record{}
		}
		if rec.Role == "assistant" {
			st.writes(row)
		}
		rec.Text = transcriptContent(msg["content"])
		if rec.Role == "user" && host == "cursor" {
			stamp, marker := cursorTurnTime(rec.Text)
			if rec.Timestamp == 0 {
				rec.Timestamp = stamp
			}
			if marker {
				rec.Text = ""
			} else {
				rec.Text = extraTag(rec.Text, "user_query")
			}
		}
	case "antigravity":
		source := transcriptString(row, "source")
		switch kind {
		case "SYSTEM_MESSAGE":
			st.Channel = host
			if source == "SYSTEM_SDK" {
				st.CWD = antigravityWorkspace(row, st.CWD)
			}
			return Record{}
		case "USER_INPUT":
			if source != "" && source != "USER_EXPLICIT" {
				return Record{}
			}
			rec.Role = "user"
			rec.Text = antigravityInput(transcriptContent(row["content"]))
		case "PLANNER_RESPONSE":
			if source != "" && source != "MODEL" {
				return Record{}
			}
			st.writes(row)
			rec.Role = "assistant"
			rec.Text = transcriptContent(row["content"])
		default:
			return Record{}
		}
		st.Channel = host
		rec.Timestamp = transcriptStamp(row["created_at"])
		if step, ok := row["step_index"].(float64); ok {
			rec.ID = "step:" + strconv.FormatFloat(step, 'f', -1, 64)
		} else if step := transcriptMeta(row, "step_index"); step != "" {
			rec.ID = "step:" + step
		}
		// A rewind can reuse a step index for a different input.
		if strings.HasPrefix(rec.ID, "step:") && rec.Timestamp != 0 {
			rec.ID += ":" + strconv.FormatInt(rec.Timestamp, 10)
		}
	}
	return rec
}

// Read only bounded metadata beneath the explicitly authorized root. In
// particular, selecting a chats directory never grants access to its parents.
func extraMetadata(root, path string, dst any) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return false
	}
	f, err := os.OpenInRoot(root, rel)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4<<20 {
		return false
	}
	return json.NewDecoder(io.LimitReader(f, 4<<20)).Decode(dst) == nil
}

func extraMetadataPaths(host, root, path string) []string {
	var paths []string
	add := func(candidate string) {
		rel, err := filepath.Rel(root, candidate)
		if err == nil && filepath.IsLocal(rel) {
			paths = append(paths, candidate)
		}
	}
	dir := filepath.Dir(path)
	switch host {
	case "gemini":
		slug := filepath.Dir(dir)
		add(filepath.Join(slug, ".project_root"))
		add(filepath.Join(filepath.Dir(filepath.Dir(slug)), "projects.json"))
	case "cursor":
		if !strings.EqualFold(filepath.Base(path), "state.vscdb") {
			return nil
		}
		add(filepath.Join(dir, "workspace.json"))
		if strings.EqualFold(filepath.Base(dir), "globalStorage") {
			base := filepath.Join(filepath.Dir(dir), "workspaceStorage")
			rel, err := filepath.Rel(root, base)
			if err == nil && filepath.IsLocal(rel) && realPath(base) {
				entries, _ := os.ReadDir(base)
				for _, entry := range entries {
					if entry.IsDir() && entry.Type()&os.ModeSymlink == 0 {
						add(filepath.Join(base, entry.Name(), "workspace.json"))
					}
				}
			}
		}
	}
	return paths
}

func geminiCWD(root, path string) string {
	slugDir := filepath.Dir(filepath.Dir(path))
	// Recent Gemini CLI versions put the project marker beside chats.
	// This also works when only the tmp subtree has been authorized.
	marker := filepath.Join(slugDir, ".project_root")
	if rel, err := filepath.Rel(root, marker); err == nil && filepath.IsLocal(rel) {
		if info, err := os.Lstat(marker); err == nil && info.Mode().IsRegular() && info.Size() <= 4096 {
			if f, err := os.OpenInRoot(root, rel); err == nil {
				defer f.Close()
				b, err := io.ReadAll(io.LimitReader(f, 4097))
				dir := transcriptMeta(map[string]any{"cwd": string(b)}, "cwd")
				if err == nil && filepath.IsAbs(dir) {
					return dir
				}
			}
		}
	}
	var registry struct{ Projects map[string]string }
	if !extraMetadata(root, filepath.Join(filepath.Dir(filepath.Dir(slugDir)), "projects.json"), &registry) {
		return ""
	}
	var cwd string
	for dir, name := range registry.Projects {
		if name == filepath.Base(slugDir) && filepath.IsAbs(dir) {
			if cwd != "" {
				return ""
			}
			cwd = dir
		}
	}
	return cwd
}
