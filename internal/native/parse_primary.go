package native

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/redact"
	"github.com/klauspost/compress/zstd"
)

// Keep cursor metadata independent of message bodies. This also lets a mirror
// event be recognised if the writer flushes it in a later scan.
type transcriptState struct {
	AppTurn                                            bool `json:",omitempty"`
	Session, CWD, ParentSession, Last, Mirror, Channel string
	Subagent                                           bool
	ForkTime                                           time.Time
	ForkStarted                                        bool
	Writes                                             []string
	Sequence                                           int64
	Filtered                                           int64     `json:",omitempty"`
	VisibleChannel                                     string    `json:",omitempty"`
	VisibleMirror                                      string    `json:",omitempty"`
	VolumeOrdinal                                      int64     `json:",omitempty"`
	CodexKind                                          codexKind `json:",omitempty"`
	CodexACP                                           *bool     `json:",omitempty"`
	AlmaThread                                         string    `json:",omitempty"`
	CustomTitle                                        bool      `json:",omitempty"`
}

func matchPrimary(host, path string) bool {
	name := strings.ToLower(filepath.Base(path))
	if strings.HasPrefix(name, ".") {
		return false
	}
	switch host {
	case "codex":
		return strings.HasSuffix(name, ".jsonl") || strings.HasSuffix(name, ".jsonl.zst")
	case "claude", "claude-code":
		return strings.HasSuffix(name, ".jsonl")
	}
	return false
}

func parsePrimary(ctx context.Context, host, path string, start Cursor, size int64, emit func(Record) error) (Cursor, error) {
	return parsePrimaryWithVolumes(ctx, host, path, start, size, emit, nil)
}

func parsePrimaryWithVolumes(ctx context.Context, host, path string, start Cursor, size int64, emit func(Record) error, volumes primaryVolumes) (Cursor, error) {
	if !matchPrimary(host, path) {
		return start, errors.New("unsupported native transcript")
	}
	if err := ctx.Err(); err != nil {
		return start, err
	}
	f, err := os.Open(path)
	if err != nil {
		return start, err
	}
	defer f.Close()
	packed := strings.HasSuffix(strings.ToLower(path), ".zst")
	var src io.Reader = io.NewSectionReader(f, 0, size)
	var state transcriptState
	if packed {
		dec, err := zstd.NewReader(src, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(128<<20))
		if err != nil {
			return start, err
		}
		defer dec.Close()
		src = dec
	} else {
		if start.Offset < 0 || start.Offset > size {
			return start, errors.New("invalid native offset")
		}
		if start.Offset > 0 {
			if err := json.Unmarshal([]byte(start.State), &state); err != nil {
				return start, errors.New("invalid native cursor")
			}
			// Older cursors knew only whether this was a worker. Recover the
			// original source from the header once, without replaying the body
			// or changing message ordinals, fork ownership or echo detection.
			if host == "codex" && state.Session != "" && (state.CodexKind == 0 || state.CodexACP == nil) {
				err = state.priorCodexSource(f, start.Offset)
				if err != nil {
					return start, err
				}
				if state.CodexKind == codexInternal {
					state.Writes = nil
				}
			}
		}
		src = io.NewSectionReader(f, start.Offset, size-start.Offset)
	}
	if host != "codex" && strings.Contains(strings.ToLower(filepath.ToSlash(path)), "/subagents/") {
		state.Subagent = true
	}
	next := start
	if packed {
		next = Cursor{}
	}
	var cut *volumeCut
	if host == "codex" {
		cut, err = volumes.boundary(path)
		if err != nil {
			return start, err
		}
		if cut != nil {
			// history_base offsets refer to decompressed JSONL bytes. Plain
			// snapshots can be split across several scanner transactions.
			if !packed {
				info, err := f.Stat()
				if err != nil {
					return start, err
				}
				if info.Size() < cut.Offset {
					return start, errVolumeBoundary
				}
			}
			if next.Offset >= cut.Offset {
				next.Offset = size
				return next, nil
			}
			src = io.LimitReader(src, cut.Offset-next.Offset)
		}
	}
	hasRows := false
	br := bufio.NewReaderSize(src, 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return start, err
		}
		line, err := transcriptLine(br)
		if err != nil {
			if err != io.EOF {
				return start, err
			}
			if packed && len(line) > 0 {
				return start, errors.New("partial compressed transcript record")
			}
			break
		}
		next.Offset += int64(len(line))
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var row map[string]any
		if err := json.Unmarshal(line, &row); err != nil || row == nil {
			return start, fmt.Errorf("invalid transcript JSON at byte %d", next.Offset)
		}
		hasRows = true
		var rec Record
		if host == "codex" {
			rec = state.codex(row)
			if cut != nil {
				ordinal, ok := row["ordinal"].(float64)
				if !ok || ordinal != float64(int64(ordinal)) || ordinal < 0 || int64(ordinal) >= cut.End ||
					state.Session != cut.Session || state.VolumeOrdinal != 0 && int64(ordinal) != state.VolumeOrdinal {
					return start, errVolumeBoundary
				}
				state.VolumeOrdinal = int64(ordinal) + 1
			}
		} else {
			rec = state.claude(row)
		}
		state.primaryMetadata(ctx, host, row)
		if rec.Text == "" {
			continue
		}
		if state.Session == "" {
			return start, errors.New("missing native session ID")
		}
		rec.Session = state.Session
		rec.CWD = state.CWD
		rec.Subagent = rec.Subagent || state.Subagent
		rec.ModifiedFiles = state.Writes
		state.Writes = nil
		if rec.Parent == "" {
			rec.Parent = state.Last
		}
		state.Last = rec.ID
		if err := emit(rec); err != nil {
			return start, err
		}
	}
	if hasRows && state.Session == "" {
		return start, errors.New("unrecognised transcript or missing native session ID")
	}
	if hasRows && host != "codex" && state.Subagent {
		recordClaudeParent(ctx, path, state.Session)
	}
	if cut != nil && (packed || size >= cut.Offset) {
		if next.Offset != cut.Offset || state.VolumeOrdinal != cut.End {
			return start, errVolumeBoundary
		}
		next.Offset = size
	} else if packed {
		next.Offset = size
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		return start, err
	}
	next.State = string(encoded)
	return next, nil
}

// Scanner's default split would commit an unterminated final record. Leave
// partial writes behind the cursor; reject oversized rows rather than lose them.
func transcriptLine(br *bufio.Reader) ([]byte, error) {
	var chunks []byte
	for {
		part, err := br.ReadSlice('\n')
		if len(chunks)+len(part) > 64<<20 {
			return nil, errors.New("native transcript row exceeds 64 MiB")
		}
		if err != bufio.ErrBufferFull && len(chunks) == 0 {
			return part, err
		}
		chunks = append(chunks, part...)
		if err != bufio.ErrBufferFull {
			return chunks, err
		}
	}
}

func transcriptStamp(v any) int64 {
	var stamp int64
	switch t := v.(type) {
	case string:
		if at, err := time.Parse(time.RFC3339Nano, t); err == nil {
			return at.Unix()
		}
		stamp, _ = strconv.ParseInt(t, 10, 64)
	case float64:
		stamp = int64(t)
	}
	for stamp >= 100000000000 {
		stamp /= 1000
	}
	return stamp
}

func transcriptString(obj map[string]any, key string) string {
	s, _ := obj[key].(string)
	return s
}

func transcriptMeta(obj map[string]any, key string) string {
	s := strings.TrimSpace(transcriptString(obj, key))
	if len(s) > 4096 || strings.ContainsAny(s, "\x00\r\n") {
		return ""
	}
	return redact.Sanitize(s)
}

func transcriptText(raw string) string {
	s := strings.TrimSpace(redact.Sanitize(raw))
	if before, _, ok := strings.Cut(s, redact.InjectOpenTag); ok {
		s = strings.TrimSpace(before)
	}
	if strings.HasPrefix(s, "# AGENTS.md instructions") {
		_, tail, ok := strings.Cut(s, "</INSTRUCTIONS>")
		if !ok {
			return ""
		}
		s = strings.TrimSpace(tail)
	}
	if strings.HasPrefix(s, "# Files mentioned by the user:") || strings.HasPrefix(s, "# Context from my IDE setup:") {
		if _, request, ok := strings.Cut(s, "# My request for Codex:"); ok {
			s = strings.TrimSpace(request)
		}
	}
	for strings.HasPrefix(s, "<") {
		tag, _, ok := strings.Cut(s[1:], ">")
		if !ok {
			break
		}
		tag, _, _ = strings.Cut(tag, " ")
		switch tag {
		case "environment_context", "permissions", "user_instructions", "INSTRUCTIONS",
			"system-reminder", "ide_opened_file", "ide_selection", "subagent_notification",
			"task-notification", "local-command-stdout", "turn_aborted", "skills_instructions",
			"collaboration_mode", "in-app-browser-context", "pro-memory-context", "image",
			"user_action", "external_codex_apps_open_page":
			_, tail, closed := strings.Cut(s, "</"+tag+">")
			if !closed {
				return ""
			}
			s = strings.TrimSpace(tail)
		default:
			return s
		}
	}
	return s
}

func transcriptContent(v any) string {
	if s, ok := v.(string); ok {
		return transcriptText(s)
	}
	return strings.Join(transcriptBlocks(v, transcriptText), "\n")
}

func transcriptBlocks(v any, clean func(string) string) []string {
	blocks, _ := v.([]any)
	var texts []string
	for _, b := range blocks {
		part, _ := b.(map[string]any)
		switch part["type"] {
		case "text", "input_text", "output_text":
			if text := clean(transcriptString(part, "text")); text != "" {
				texts = append(texts, text)
			}
		}
	}
	return texts
}

func (s *transcriptState) writes(row map[string]any) {
	s.Writes = collector.AppendModifiedPaths(s.Writes, row, s.CWD)
}

func transcriptKey(role, text string) string {
	sum := sha256.Sum256([]byte(role + "\x00" + text))
	return hex.EncodeToString(sum[:16])
}

func transcriptFallbackID(sequence int64, row map[string]any, key string) string {
	// A rotated file can restart at sequence one with the same short reply.
	// Retain subsecond precision where the client supplies it.
	switch stamp := row["timestamp"].(type) {
	case string:
		key = transcriptKey(stamp, key)
	case float64:
		key = transcriptKey(strconv.FormatFloat(stamp, 'f', -1, 64), key)
	}
	return fmt.Sprintf("seq:%d:%s", sequence, key)
}

func (s *transcriptState) claude(row map[string]any) Record {
	if id := transcriptMeta(row, "sessionId"); id != "" {
		s.Session = id
	}
	role := transcriptString(row, "type")
	if role != "user" && role != "assistant" || row["isMeta"] == true || row["isCompactSummary"] == true {
		return Record{}
	}
	if cwd := transcriptMeta(row, "cwd"); cwd != "" {
		s.CWD = cwd
	}
	msg, _ := row["message"].(map[string]any)
	if role == "assistant" {
		s.writes(row)
	}
	original, text := s.primaryContent(msg["content"], role, false)
	if original == "" {
		return Record{}
	}
	if role == "user" {
		if !claudeHuman(row) {
			s.Filtered++
			return Record{}
		}
		if strings.Contains(text, `<wake reason="`) {
			text = claudeProjectContent(msg["content"])
		}
	}
	if text == "" {
		s.Filtered++
		return Record{}
	}
	s.Sequence++
	r := Record{Role: role, Text: text, Timestamp: transcriptStamp(row["timestamp"]), ID: transcriptMeta(row, "uuid"), Parent: transcriptMeta(row, "parentUuid")}
	if r.ID == "" {
		r.ID = transcriptMeta(msg, "id")
	}
	if r.ID == "" {
		r.ID = transcriptFallbackID(s.Sequence+s.Filtered, row, transcriptKey(role, original))
	}
	r.Subagent = row["isSidechain"] == true
	r.Branch = transcriptMeta(row, "agentId")
	return r
}

type codexKind uint8

const (
	codexVisible codexKind = iota + 1
	codexInternal
)

// Only classify by session provenance. A user typing /review in a normal
// thread, and a worker explicitly spawned from it, are both real history.
func codexThreadKind(p map[string]any) codexKind {
	source, _ := p["source"].(map[string]any)
	worker, _ := source["subagent"].(map[string]any)
	if worker["thread_spawn"] != nil {
		return codexVisible
	}
	if source["internal"] != nil {
		return codexInternal
	}
	for _, kind := range []string{"review", "compact", "memory_consolidation", "guardian", "guardian_review", "other"} {
		if source["subagent"] == kind || worker[kind] != nil {
			return codexInternal
		}
	}
	if worker["parent_thread_id"] != nil {
		return codexVisible
	}
	switch p["thread_source"] {
	case "guardian_review", "memory_consolidation", "subagent":
		return codexInternal
	}
	return codexVisible
}

func (s *transcriptState) setCodexSource(p map[string]any) {
	s.CodexKind = codexThreadKind(p)
	origin := transcriptString(p, "originator")
	acp := origin == "codex-acp" || strings.HasSuffix(origin, "/codex-acp")
	s.CodexACP = &acp
}

func (s *transcriptState) priorCodexSource(f *os.File, end int64) error {
	r := bufio.NewReaderSize(io.NewSectionReader(f, 0, end), 64<<10)
	for {
		line, err := transcriptLine(r)
		if err != nil {
			return err
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var head struct {
			Type    string
			Payload map[string]any
		}
		if json.Unmarshal(line, &head) != nil {
			return errors.New("invalid Codex transcript header")
		}
		if head.Type != "session_meta" {
			head.Payload = nil
		}
		s.setCodexSource(head.Payload)
		return nil
	}
}

func (s *transcriptState) codex(row map[string]any) Record {
	if s.CodexKind == codexInternal {
		return Record{}
	}
	p, _ := row["payload"].(map[string]any)
	channel := transcriptString(row, "type")
	var role, original, text string
	switch channel {
	case "session_meta":
		// A fork can carry its parent's complete header and timeline. Keep the
		// first header's identity and compare original event times to the cut.
		if s.Session != "" {
			return Record{}
		}
		s.Session = transcriptMeta(p, "session_id")
		if s.Session == "" {
			s.Session = transcriptMeta(p, "id")
		}
		s.setCodexSource(p)
		if s.CodexKind == codexInternal {
			return Record{}
		}
		s.CWD = transcriptMeta(p, "cwd")
		s.ParentSession = transcriptMeta(p, "forked_from_id")
		if s.ParentSession != "" {
			s.ForkTime = forkMoment(row)
			if s.ForkTime.IsZero() {
				s.ForkTime = forkMoment(p)
			}
		}
		origin, _ := p["source"].(map[string]any)
		s.Subagent = origin["subagent"] != nil || p["source"] == "subagent" || p["agent_nickname"] != nil
		if id := transcriptMeta(p, "id"); s.Subagent && id != "" {
			// A worker can share session_id with its parent. Its own thread
			// must never replace or suppress messages from the main session.
			s.Session = id
		}
		return Record{}
	case "turn_context":
		if cwd := transcriptMeta(p, "cwd"); cwd != "" && !s.inherited(row) {
			s.CWD = cwd
		}
		return Record{}
	case "response_item":
		if p["type"] == "function_call" || p["type"] == "custom_tool_call" {
			if !s.inherited(row) {
				s.writes(row)
			}
			return Record{}
		}
		if p["type"] != "message" {
			return Record{}
		}
		role = transcriptString(p, "role")
		if role != "user" && role != "assistant" {
			return Record{}
		}
		original, text = s.primaryContent(p["content"], role, true)
	case "event_msg":
		switch p["type"] {
		case "user_message":
			role = "user"
		case "agent_message":
			role = "assistant"
		case "task_started", "task_complete", "turn_aborted":
			s.AppTurn = false
			s.Channel, s.Mirror = "", ""
			s.VisibleChannel, s.VisibleMirror = "", ""
			return Record{}
		default:
			return Record{}
		}
		original, text = s.primaryContent(transcriptString(p, "message"), role, true)
	default:
		return Record{}
	}
	if original == "" {
		return Record{}
	}
	// Preserve the original ID stream across upgrades. Messages previously
	// counted as visible must keep their ordinal even when now filtered.
	key := transcriptKey(role, original)
	if s.Channel != "" && s.Channel != channel && s.Mirror == key {
		s.Channel, s.Mirror = "", ""
		s.VisibleChannel, s.VisibleMirror = "", ""
		return Record{}
	}
	s.Channel, s.Mirror = channel, key
	if text == "" {
		s.Filtered++
		return Record{}
	}
	// event_msg may echo just the human request, without the context
	// supplied in a separate response_item block.
	visible := key
	if text != original {
		visible = transcriptKey(role, text)
	}
	if s.VisibleChannel != "" && s.VisibleChannel != channel && s.VisibleMirror == visible {
		s.VisibleChannel, s.VisibleMirror = "", ""
		s.Filtered++
		return Record{}
	}
	s.VisibleChannel, s.VisibleMirror = channel, visible
	s.Sequence++
	r := Record{Role: role, Text: text, Timestamp: transcriptStamp(row["timestamp"]), ID: transcriptMeta(p, "id")}
	if s.ParentSession != "" {
		r.Branch = s.Session
		if s.inherited(row) {
			r.OwnerSession = s.ParentSession
		}
	} else if !s.Subagent && s.AlmaThread != "" {
		r.OwnerSession = "alma:" + s.AlmaThread
	}
	if r.ID == "" {
		r.ID = transcriptMeta(row, "id")
	}
	if r.ID == "" {
		// Ordinals span physical volumes. The text hash distinguishes rewritten
		// branches occupying the same ordinal, without putting text in the cursor.
		if n, ok := row["ordinal"].(float64); ok {
			r.ID = fmt.Sprintf("ord:%d:%s", int64(n), key)
		} else {
			r.ID = transcriptFallbackID(s.Sequence+s.Filtered, row, key)
		}
	}
	return r
}

func forkMoment(row map[string]any) time.Time {
	at, err := time.Parse(time.RFC3339Nano, transcriptString(row, "timestamp"))
	if err == nil {
		return at
	}
	if stamp := transcriptStamp(row["timestamp"]); stamp > 0 {
		return time.Unix(stamp, 0).UTC()
	}
	return time.Time{}
}

func (s *transcriptState) inherited(row map[string]any) bool {
	if s.ParentSession == "" {
		return false
	}
	at := forkMoment(row)
	// Unattributed prefixes remain available in history. Never re-submit
	// them for consolidation simply because an old log omitted timestamps.
	if at.IsZero() || s.ForkTime.IsZero() {
		return !s.ForkStarted
	}
	if at.Before(s.ForkTime) {
		return true
	}
	s.ForkStarted = true
	return false
}
