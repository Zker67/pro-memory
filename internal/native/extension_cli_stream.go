package native

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/Zker67/pro-memory/internal/redact"
)

func kimiSessionDir(path string) string { return filepath.Dir(filepath.Dir(filepath.Dir(path))) }

// The index belongs to the Kimi home, not to a selected sessions subtree.
// Cache one verified index, so importing N wires doesn't parse it N times.
var kimiIndex struct {
	sync.Mutex
	path string
	info os.FileInfo
	dirs map[string]string
}

func kimiWorkspace(ctx context.Context, root, path, session string) string {
	files := cliMetadataPaths("kimi", root, path)
	if len(files) == 0 || filepath.Base(files[0]) != "session_index.jsonl" || !realPath(files[0]) {
		return ""
	}
	rel, err := filepath.Rel(root, files[0])
	if err != nil {
		return ""
	}
	f, err := os.OpenInRoot(root, rel)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 32<<20 {
		return ""
	}
	kimiIndex.Lock()
	defer kimiIndex.Unlock()
	old := kimiIndex.info
	if old != nil && kimiIndex.path == files[0] && os.SameFile(info, old) && info.Size() == old.Size() && info.ModTime() == old.ModTime() {
		return kimiIndex.dirs[session]
	}
	dirs := make(map[string]string)
	scanner := bufio.NewScanner(io.LimitReader(f, info.Size()))
	scanner.Buffer(nil, 1<<20)
	for scanner.Scan() {
		if ctx.Err() != nil {
			return ""
		}
		var data map[string]any
		if json.Unmarshal(scanner.Bytes(), &data) == nil {
			if id := transcriptMeta(data, "sessionId"); id != "" {
				dirs[id] = transcriptMeta(data, "workDir")
			}
		}
	}
	if scanner.Err() != nil {
		return ""
	}
	kimiIndex.info, kimiIndex.path, kimiIndex.dirs = info, files[0], dirs
	return dirs[session]
}

func grokCWDMarker(root, path string) string {
	bucket := filepath.Dir(filepath.Dir(path))
	marker := filepath.Join(bucket, ".cwd")
	if !within(root, marker) {
		return ""
	}
	return marker
}

// The bucket's .cwd is explicit. Only fall back to a fully encoded,
// absolute path, never interpreting an arbitrary bucket slug as a project.
func grokWorkspace(root, path string) string {
	marker := grokCWDMarker(root, path)
	if marker == "" {
		return ""
	}
	var cwd string
	if realPath(marker) {
		rel, err := filepath.Rel(root, marker)
		if err != nil {
			return ""
		}
		f, err := os.OpenInRoot(root, rel)
		if err != nil {
			return ""
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
			return ""
		}
		raw, err := io.ReadAll(io.LimitReader(f, 4097))
		if err != nil || len(raw) > 4096 {
			return ""
		}
		cwd = strings.TrimSpace(string(raw))
	} else {
		if _, err := os.Lstat(marker); !os.IsNotExist(err) {
			return ""
		}
		bucket := filepath.Base(filepath.Dir(marker))
		if !strings.Contains(bucket, "%") {
			return ""
		}
		decoded, err := url.PathUnescape(bucket)
		if err != nil {
			return ""
		}
		cwd = decoded
	}
	if !filepath.IsAbs(cwd) || strings.HasPrefix(filepath.ToSlash(cwd), "//") || strings.ContainsAny(cwd, "\x00\r\n") {
		return ""
	}
	return redact.Sanitize(filepath.Clean(cwd))
}

// These clients stream a single reply across events. A turn's identity uses
// its first chunk, never its growing body. No raw chunks enter progress data.
type cliReplay struct {
	session, cwd            string
	subagent, explicitInput bool
	body                    strings.Builder
	current                 Record
	messages                []Record
	visibleBytes            int
}

func (r *cliReplay) flush() {
	if r.body.Len() > 0 {
		r.current.Text = transcriptText(r.body.String())
		if r.current.Text != "" {
			r.messages = append(r.messages, r.current)
		}
	}
	r.body.Reset()
	r.current = Record{}
}

func (r *cliReplay) append(role, text string, pos, ts int64) error {
	if text == "" {
		return nil
	}
	if r.current.Role != role {
		r.flush()
		r.current = Record{Session: r.session, CWD: r.cwd, Subagent: r.subagent, Timestamp: ts, Role: role, ID: "event:" + strconv.FormatInt(pos, 10) + ":" + strconv.FormatInt(ts, 10)}
	}
	r.visibleBytes += len(text)
	if r.visibleBytes > 32<<20 || len(r.messages) >= 100000 {
		return errCLISize
	}
	r.body.WriteString(text)
	return nil
}

func (r *cliReplay) publish(ctx context.Context, emit func(Record) error) error {
	r.flush()
	for _, msg := range r.messages {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := emit(msg); err != nil {
			return err
		}
	}
	return ctx.Err()
}

// A Grok log can contain megabytes of tool payloads between two turns.
// Checkpoint only completed turns and replay the unfinished tail on append.
// The display ID remains the first event offset throughout streaming.
func (r *cliReplay) grok(ctx context.Context, f *os.File, reader *bufio.Reader, start Cursor, size int64, emit func(Record) error) (Cursor, error) {
	info, err := f.Stat()
	if err != nil {
		return start, err
	}
	pos, checkpoint, closed := start.Offset, start.Offset, 0
	for {
		if err := ctx.Err(); err != nil {
			return start, err
		}
		line, err := transcriptLine(reader)
		if err == io.EOF {
			break
		}
		if err != nil {
			return start, err
		}
		at := pos
		pos += int64(len(line))
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var row struct {
			Timestamp any
			Params    struct {
				Update struct {
					SessionUpdate string
					Content       json.RawMessage
				}
			}
		}
		if json.Unmarshal(line, &row) != nil {
			return start, errExtraFormat
		}
		update := row.Params.Update
		var role string
		switch update.SessionUpdate {
		case "user_message_chunk":
			role = "user"
		case "agent_message_chunk":
			role = "assistant"
		case "agent_thought_chunk", "tool_call":
			if r.current.Role == "user" {
				r.flush()
			}
			continue
		case "turn_completed":
			r.flush()
			checkpoint, closed = pos, len(r.messages)
			continue
		default:
			continue
		}
		var content struct{ Type, Text string }
		if json.Unmarshal(update.Content, &content) != nil || content.Type != "text" {
			continue
		}
		if err := r.append(role, content.Text, at, transcriptStamp(row.Timestamp)); err != nil {
			return start, err
		}
	}
	if size < info.Size() {
		// An internal scan section isn't an actual stream end. Don't publish
		// partial turns at this artificial boundary.
		r.body.Reset()
		r.messages = r.messages[:closed]
	}
	if err := r.publish(ctx, emit); err != nil {
		return start, err
	}
	return Cursor{Offset: checkpoint}, nil
}

func visibleKimiInput(origin any) bool {
	if origin == nil {
		return true
	}
	src, _ := origin.(map[string]any)
	switch src["kind"] {
	case "user":
		return true
	case "skill_activation", "plugin_command":
		return src["trigger"] == "user-slash"
	case "shell_command":
		return src["phase"] == "input"
	}
	return false
}

func (r *cliReplay) kimi(row map[string]any, pos int64) error {
	ts := transcriptStamp(row["time"])
	typ := transcriptString(row, "type")
	switch typ {
	case "forked":
		// A child wire starts with a byte-for-byte copy of its ancestor.
		// Reset before publishing so a copied prefix is never claimed again.
		*r = cliReplay{session: r.session, cwd: r.cwd, subagent: r.subagent}
	case "turn.prompt", "turn.steer":
		r.flush()
		r.explicitInput = true
		origin, _ := row["origin"].(map[string]any)
		agentTask := r.subagent && origin["kind"] == "system_trigger" && origin["name"] == "subagent"
		if visibleKimiInput(row["origin"]) || agentTask {
			return r.append("user", exportText(row["input"]), pos, ts)
		}
	case "context.append_message", "agent.message.appended":
		msg, _ := row["message"].(map[string]any)
		if typ == "agent.message.appended" {
			msg, _ = msg["message"].(map[string]any)
		}
		switch msg["role"] {
		case "user":
			// Migrated sessions have no turn records. Once those exist, user
			// context entries are echoes, including echoes of injected turns.
			if typ == "context.append_message" && !r.explicitInput && visibleKimiInput(msg["origin"]) {
				r.flush()
				return r.append("user", exportText(msg["content"]), pos, ts)
			}
		case "assistant":
			text := exportText(msg["content"])
			if text != "" && r.current.Role == "assistant" {
				text = "\n" + text
			}
			return r.append("assistant", text, pos, ts)
		}
	case "context.append_loop_event":
		event, _ := row["event"].(map[string]any)
		part, _ := event["part"].(map[string]any)
		if event["type"] == "content.part" && part["type"] == "text" && !exportHidden(part) {
			return r.append("assistant", transcriptString(part, "text"), pos, ts)
		}
	case "context.apply_compaction":
		r.flush()
	}
	return nil
}
