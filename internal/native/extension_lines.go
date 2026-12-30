package native

// Independent readers for formats documented by Wake v0.10.4
// (pi.rs, dsh.rs, codebuddy.rs) and MemoDock v0.0.29 (pi.go,
// dsh.go, collect_text.go). Only visible text is retained.

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/klauspost/compress/zstd"
)

func matchLineSource(host, path string) bool {
	name := strings.ToLower(filepath.Base(path))
	if strings.HasPrefix(name, ".") {
		return false
	}
	switch host {
	case "pi", "omp":
		if host == "omp" {
			name = strings.TrimSuffix(name, ".gz")
		}
		return name != "changes.jsonl" && strings.HasSuffix(name, ".jsonl")
	case "workbuddy":
		return cliProjectFile(path, false)
	case "deepseek_harness":
		_, ok := harnessGeneration(name)
		return ok
	}
	return false
}

// Keep the last visible parent separate from the most recent event. A tool or
// compaction event can start a branch, but never becomes visible text.
type lineSourceState struct {
	lineMetadataState
	Session, CWD, Last, Node, Branch string
	Number                           int64
	Subagent                         bool
	Harness                          harnessState
}

func parseLineSource(ctx context.Context, host, path, root string, start Cursor, size int64, emit func(Record) error) (Cursor, error) {
	if err := ctx.Err(); err != nil {
		return start, err
	}
	if !matchLineSource(host, path) || !within(root, path) || !realPath(path) || start.Offset < 0 || start.Offset > size {
		return start, errExtraFormat
	}
	if host == "deepseek_harness" {
		current, err := currentHarnessLog(path)
		if err != nil {
			return start, err
		}
		if !current {
			// An older generation is retained after migration. It may be
			// selected again later, so never give it an active line cursor.
			return Cursor{Offset: size, State: "superseded"}, nil
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return start, err
	}
	defer f.Close()
	var st lineSourceState
	packed := !strings.HasSuffix(strings.ToLower(path), ".jsonl")
	next := start
	if packed || start.State == "superseded" {
		next = Cursor{}
	} else if start.Offset > 0 && json.Unmarshal([]byte(start.State), &st) != nil {
		return start, errors.New("invalid session progress")
	}
	if host == "workbuddy" && next.Offset == 0 {
		st.Session = cliProjectSession(path)
		st.Subagent = cliSubagentDir(path) != ""
	}
	src := io.NewSectionReader(f, next.Offset, size-next.Offset)
	var stream io.Reader = src
	if packed {
		if host == "omp" {
			dec, err := gzip.NewReader(src)
			if err != nil {
				return start, err
			}
			defer dec.Close()
			stream = dec
		} else {
			dec, err := zstd.NewReader(src, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(128<<20))
			if err != nil {
				return start, err
			}
			defer dec.Close()
			stream = dec
		}
	}
	if err := st.consume(ctx, stream, host, f, packed, &next.Offset, emit); err != nil {
		return start, err
	}
	if packed {
		next.Offset = size
	}
	state, err := json.Marshal(st)
	if err != nil {
		return start, err
	}
	next.State = string(state)
	return next, nil
}

func (st *lineSourceState) consume(ctx context.Context, stream io.Reader, host string, file *os.File, packed bool, offset *int64, emit func(Record) error) error {
	br := bufio.NewReaderSize(stream, 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := transcriptLine(br)
		if err == io.EOF {
			if packed && len(line) > 0 {
				return errors.New("partial compressed session row")
			}
			break
		}
		if err != nil {
			return err
		}
		*offset += int64(len(line))
		if packed && *offset > 256<<20 {
			return errors.New("expanded session exceeds 256 MiB")
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var row map[string]any
		if json.Unmarshal(line, &row) != nil || row == nil {
			return fmt.Errorf("invalid %s event at byte %d", host, *offset)
		}
		st.Number++
		var rec Record
		switch host {
		case "pi", "omp":
			rec, err = st.piEvent(host, row)
		case "workbuddy":
			rec = st.buddyEvent(row)
		case "deepseek_harness":
			rec, err = st.harnessEvent(row, file.Name())
			if err == nil && st.Number == 1 && st.Harness.Seeded {
				st.Harness.Cut, err = inheritedBoundary(ctx, file, packed)
			}
		}
		if err != nil {
			return err
		}
		st.lineMetadataState.record(ctx, host, st.Session, row)
		if rec.Text == "" {
			continue
		}
		if st.Session == "" {
			return errors.New("missing session identity")
		}
		rec.Session, rec.CWD, rec.Subagent = st.Session, st.CWD, st.Subagent
		if rec.ID == "" {
			rec.ID = transcriptFallbackID(st.Number, row, transcriptKey(rec.Role, rec.Text))
		}
		if rec.Parent == "" {
			rec.Parent = st.Last
		}
		st.Last = rec.ID
		if err := emit(rec); err != nil {
			return err
		}
	}
	return nil
}

func (s *lineSourceState) piEvent(host string, row map[string]any) (Record, error) {
	kind := transcriptString(row, "type")
	if host == "omp" && s.Number == 1 && kind == "title" {
		return Record{}, nil
	}
	id := transcriptMeta(row, "id")
	if s.Session == "" {
		version, ok := row["version"].(float64)
		if kind != "session" || id == "" || row["version"] != nil && !ok || version < 0 || version > 3 || version != float64(int(version)) {
			return Record{}, errExtraFormat
		}
		s.Session, s.CWD = id, transcriptMeta(row, "cwd")
		return Record{}, nil
	}
	if kind == "session" {
		return Record{}, errors.New("unexpected second Pi session")
	}
	parent := transcriptMeta(row, "parentId")
	if _, linked := row["parentId"]; linked && s.Node != "" && s.Node != parent {
		s.Branch, s.Last = id, parent
	}
	if id != "" {
		s.Node = id
	}
	msg, _ := row["message"].(map[string]any)
	role := transcriptString(msg, "role")
	if kind != "message" || role != "user" && role != "assistant" || msg["runtimeContextCarrier"] == true {
		return Record{}, nil
	}
	ts := transcriptStamp(row["timestamp"])
	if ts == 0 {
		ts = transcriptStamp(msg["timestamp"])
	}
	return Record{ID: id, Role: role, Branch: s.Branch, Timestamp: ts, Text: transcriptContent(msg["content"])}, nil
}

// CodeBuddy and WorkBuddy use both Responses-style items and nested messages.
// Provider annotations identify injected notifications even on a user row.
func (s *lineSourceState) buddyEvent(row map[string]any) Record {
	// Mirrored sidechain rows must not replace the main session identity.
	if row["isSidechain"] == true && !s.Subagent {
		return Record{}
	}
	if sid := extraFirst(row, "sessionId", "session_id"); sid != "" && !s.Subagent {
		s.Session = sid
	}
	if cwd := transcriptMeta(row, "cwd"); cwd != "" {
		s.CWD = cwd
	}
	role := transcriptString(row, "type")
	msg, _ := row["message"].(map[string]any)
	if role == "message" {
		role, msg = transcriptString(row, "role"), row
	}
	if role != "user" && role != "assistant" || exportHidden(row) || exportHidden(msg) {
		return Record{}
	}
	origin, _ := row["origin"].(map[string]any)
	if role == "user" && ((origin["kind"] != nil && origin["kind"] != "human" && origin["kind"] != "user") ||
		(row["turnOrigin"] != nil && row["turnOrigin"] != "human" && row["turnOrigin"] != "user")) {
		return Record{}
	}
	flags, _ := row["providerData"].(map[string]any)
	for _, field := range []string{"isSummary", "isMeta", "isCompactInternal", "backgroundTaskNotification", "teammateMessage"} {
		if flags[field] != nil && flags[field] != false {
			return Record{}
		}
	}
	text := exportText(msg["content"])
	if role == "user" {
		text = buddyQuestion(text)
	}
	id := extraFirst(row, "uuid", "id")
	if id == "" {
		id = transcriptMeta(msg, "id")
	}
	return Record{Role: role, ID: id, Parent: extraFirst(row, "parentUuid", "parentId"), Timestamp: transcriptStamp(row["timestamp"]), Text: text}
}

func buddyQuestion(text string) string {
	for strings.HasPrefix(text, "<image_local_path>") {
		_, rest, ok := strings.Cut(text, "</image_local_path>")
		if !ok {
			return ""
		}
		text = strings.TrimSpace(rest)
	}
	for _, prefix := range []string{"<cb_summary>", "<conversation_history_summary>", "<teammate-message", "<local-command-", "<command-", "A session-scoped Stop hook", "Stop hook feedback:"} {
		if strings.HasPrefix(text, prefix) {
			return ""
		}
	}
	for _, tag := range []string{"user_query", "query"} {
		if strings.HasPrefix(text, "<"+tag+">") || strings.HasPrefix(text, "<"+tag+" ") {
			_, body, _ := strings.Cut(text, ">")
			q, _, ok := strings.Cut(body, "</"+tag+">")
			if !ok {
				return ""
			}
			return transcriptText(q)
		}
	}
	return text
}
