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
)

// Forks and /btw are independent conversations. Only a verified prefix of
// copied message IDs belongs to another conversation. No parent path is ever
// constructed from transcript data, and a missing parent cannot lose text.
type droidState struct {
	transcriptState
	Header        bool   `json:",omitempty"`
	Automated     bool   `json:",omitempty"`
	PendingCut    string `json:",omitempty"`
	CutEnd        int64  `json:",omitempty"`
	LinkParent    string `json:",omitempty"`
	Relation      string `json:",omitempty"`
	Surface       string `json:",omitempty"`
	SettingsStamp string `json:",omitempty"`
}

// Older headers put the session fields inside "session". Prefer a manual
// rename or lastCwd in either layout over the corresponding initial value.
func droidField(row map[string]any, fields ...string) string {
	nested, _ := row["session"].(map[string]any)
	for _, k := range fields {
		if s := transcriptMeta(row, k); s != "" {
			return s
		}
		if s := transcriptMeta(nested, k); s != "" {
			return s
		}
	}
	return ""
}

func (s *droidState) header(row map[string]any) {
	s.Header, s.Channel = true, "factory"
	if id := droidField(row, "id", "sessionId", "session_id"); id != "" {
		s.Session = id
	}
	s.CWD = droidField(row, "lastCwd", "cwd", "projectRoot")
	caller := droidField(row, "callingSessionId")
	switch {
	case caller != "" && caller != s.Session:
		s.Subagent, s.ParentSession = true, caller
		// The dispatch is the first turn's parent unless the child specifies
		// a more precise one. It never changes the child's own message IDs.
		s.Last = droidField(row, "callingToolUseId")
	case droidField(row, "decompSessionType") == "worker":
		s.Subagent, s.ParentSession = true, droidField(row, "decompMissionId")
	case !s.Subagent:
		parent, cut := droidField(row, "parent"), droidField(row, "forkedAtMessageId")
		if parent != "" && parent != s.Session {
			// /btw can link to its source without copying a single message.
			// Only an independently verified cut can transfer turn ownership.
			s.LinkParent, s.Relation = parent, "fork"
			if cut != "" {
				s.ParentSession, s.PendingCut = parent, cut
			}
		}
	}
	if s.ParentSession == s.Session {
		s.ParentSession = ""
	}
	if s.Subagent && s.ParentSession != "" {
		s.LinkParent, s.Relation = s.ParentSession, "subagent"
	}
}

// A fork can span several scanner transactions. Locate its actual final
// copied row in the bounded snapshot before attributing the first section.
// Reading only identifiers here avoids buffering the conversation or loading
// any other session. Hidden tool-result messages can be the cut point too.
func droidCut(ctx context.Context, f *os.File, start, end int64, id string) (int64, error) {
	r := bufio.NewReaderSize(io.NewSectionReader(f, start, end-start), 64<<10)
	for pos := start; ; {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		line, err := transcriptLine(r)
		if err == io.EOF {
			return 0, nil
		}
		if err != nil {
			return 0, err
		}
		pos += int64(len(line))
		var row struct {
			Type, ID string
			Message  struct{ Role string }
		}
		if json.Unmarshal(line, &row) == nil && row.Type == "message" && row.ID == id &&
			(row.Message.Role == "user" || row.Message.Role == "assistant") {
			return pos, nil
		}
	}
}

// A client may still be copying the prefix during the first sweep. Revisit
// the committed sections only when the missing boundary actually arrives.
func droidRestart(ctx context.Context, path, root, state string, start, end int64) (bool, error) {
	var s struct{ PendingCut string }
	if state == "" || !strings.Contains(state, `"PendingCut"`) {
		return false, nil
	}
	if err := json.Unmarshal([]byte(state), &s); err != nil {
		return false, errors.New("invalid droid cursor metadata")
	}
	if s.PendingCut == "" {
		return false, nil
	}
	f, available, err := openTranscriptSnapshot(root, path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	if start < 0 || start > end || end > available {
		return false, errChanged
	}
	cut, err := droidCut(ctx, f, start, end, s.PendingCut)
	return cut > 0, err
}

func parseDroid(ctx context.Context, path, root string, start Cursor, end, snapshot int64, emit func(Record) error) (Cursor, error) {
	if err := ctx.Err(); err != nil {
		return start, err
	}
	if !matchExtra("factory", path) {
		return start, errExtraFormat
	}
	if start.Offset < 0 || start.Offset > end || end > snapshot {
		return start, errors.New("invalid droid transcript boundary")
	}
	f, available, err := openTranscriptSnapshot(root, path)
	if err != nil {
		return start, err
	}
	defer f.Close()
	if snapshot > available {
		return start, errChanged
	}
	var state droidState
	if start.Offset > 0 {
		if json.Unmarshal([]byte(start.State), &state) != nil {
			return start, errors.New("invalid droid cursor metadata")
		}
	} else {
		state.Session = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		rel, _ := filepath.Rel(root, path) // validated by openTranscriptSnapshot
		state.Subagent = strings.Contains("/"+strings.ToLower(filepath.ToSlash(rel)), "/subagents/")
	}
	r := bufio.NewReaderSize(io.NewSectionReader(f, start.Offset, end-start.Offset), 64<<10)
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
			return start, fmt.Errorf("invalid factory JSON at byte %d", next.Offset)
		}
		state.Sequence++
		if row["type"] == "session_start" && state.Sequence == 1 {
			state.header(row)
			if state.PendingCut != "" {
				state.CutEnd, err = droidCut(ctx, f, next.Offset, snapshot, state.PendingCut)
				if err != nil {
					return start, err
				}
				if state.CutEnd > 0 {
					state.PendingCut = ""
				}
			}
			extensionEventMetadata(ctx, "factory", state.Session, row)
			continue
		}
		rec := state.message(ctx, row, next.Offset <= state.CutEnd)
		if next.Offset == state.CutEnd {
			state.Writes, state.ParentSession = nil, ""
		}
		if rec.Text != "" {
			if err := emit(rec); err != nil {
				return start, err
			}
		}
	}
	if state.Sequence > 0 && state.Channel == "" {
		return start, errExtraFormat
	}
	if end == snapshot && extensionMetadataEnabled(ctx) {
		metadata := SessionMetadata{Session: state.Session, ParentSession: state.LinkParent, Relation: state.Relation, Source: state.Surface}
		state.SettingsStamp = droidReadSettings(root, strings.TrimSuffix(path, filepath.Ext(path))+".settings.json", &metadata)
		recordMetadata(ctx, metadata)
	}
	raw, err := json.Marshal(state)
	next.State = string(raw)
	return next, err
}

func droidHidden(row map[string]any) bool {
	return exportHidden(row) || row["systemNotice"] == true || row["hookEventName"] != nil ||
		row["sessionRename"] != nil || row["hiddenFromUserViews"] == true || row["isUserVisible"] == false ||
		row["visibility"] == "llm_only" || row["visibility"] == "user_only" || row["runtimeContextCarrier"] == true
}

func droidContent(content any) string {
	switch v := content.(type) {
	case []any:
		var text []string
		for _, item := range v {
			switch item.(type) {
			case string, map[string]any:
				if part := droidContent(item); part != "" {
					text = append(text, part)
				}
			}
		}
		return strings.Join(text, "\n")
	case map[string]any:
		if !droidHidden(v) {
			kind := transcriptString(v, "type")
			if kind == "" {
				kind = transcriptString(v, "kind")
			}
			switch kind {
			case "text", "input_text", "output_text", "":
				text, ok := v["text"].(string)
				if !ok && kind != "" {
					text = transcriptString(v, "data")
				}
				return droidContent(text)
			}
		}
	case string:
		// Text-only exports can put image placeholders before injected
		// context. Preserve literal examples elsewhere in the conversation.
		rest := strings.TrimSpace(v)
		for strings.HasPrefix(rest, "[image]") {
			rest = strings.TrimSpace(rest[len("[image]"):])
		}
		if strings.HasPrefix(rest, "<system-reminder>") || strings.HasPrefix(rest, "<system-reminder ") {
			v = rest
		}
		return transcriptText(v)
	}
	return ""
}

func (s *droidState) message(ctx context.Context, row map[string]any, copied bool) Record {
	switch transcriptString(row, "type") {
	case "session_metadata":
		extensionEventMetadata(ctx, "factory", s.Session, row)
		return Record{}
	case "message", "user", "assistant", "":
	default:
		return Record{}
	}
	msg, _ := row["message"].(map[string]any)
	if msg == nil {
		msg = row
	}
	role := transcriptString(msg, "role")
	if role == "" {
		role = transcriptString(row, "role")
	}
	if role != "user" && role != "assistant" {
		return Record{}
	}
	s.Channel = "factory"
	if droidHidden(row) || droidHidden(msg) {
		return Record{}
	}
	// Legacy flat logs have no header. In a fork the copied messages may
	// still carry the original session ID and must not rebind the new turns.
	if id := extraFirst(row, "sessionId", "session_id"); !s.Header && id != "" {
		s.Session = id
	}
	cwd := extraFirst(row, "cwd", "projectRoot")
	if cwd == "" {
		cwd = s.CWD
	} else if !copied {
		s.CWD = cwd
	}
	if !copied {
		extensionEventMetadata(ctx, "factory", s.Session, row)
		if row["isSidechain"] == true {
			s.Subagent = true
		}
	}
	if role == "assistant" {
		s.writes(row)
	}
	text := droidContent(msg["content"])
	if text == "" {
		return Record{}
	}
	if role == "user" && !copied {
		// A person can resume an automated session. Tool results must not
		// clear attribution before its assistant reply arrives.
		source := transcriptMeta(msg, "userMessageSource")
		if s.Surface == "" {
			s.Surface = droidSurface(source)
		}
		switch source {
		case "automation", "readiness-remediation", "readiness-evaluation", "wiki-generation", "wiki-ci-setup":
			s.Automated = true
		default:
			s.Automated = false
		}
	}
	rec := Record{
		ID: extraFirst(row, "id", "uuid", "messageId"), Parent: extraFirst(row, "parentId", "parentUuid"),
		Role: role, Text: text, Session: s.Session, CWD: cwd, Subagent: s.Subagent || s.Automated,
		Timestamp: transcriptStamp(row["timestamp"]), ModifiedFiles: s.Writes,
	}
	if rec.Timestamp == 0 {
		rec.Timestamp = transcriptStamp(msg["timestamp"])
	}
	if s.Subagent && s.PendingCut == "" || copied && rec.ID != "" {
		rec.OwnerSession = s.ParentSession
	}
	if rec.ID == "" {
		rec.ID = transcriptFallbackID(s.Sequence, row, transcriptKey(rec.Role, rec.Text))
	}
	if rec.Parent == "" {
		rec.Parent = s.Last
	}
	s.Last, s.Writes = rec.ID, nil
	return rec
}
