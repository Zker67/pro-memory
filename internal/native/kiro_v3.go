package native

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Zker67/pro-memory/internal/redact"
)

// Kiro CLI v3 and the IDE write the same store. Derive both identities from
// the on-disk layout. Never resolve an ID from a payload as a file path.
type kiroV3Source struct {
	dir, session, owner string
}

// Directly granted v2 exports can sit outside .kiro. Inside the native
// sessions tree only sessions/cli/<id>.jsonl belongs to the older engine.
func matchKiroV2(path string) bool {
	name := strings.ToLower(filepath.Base(path))
	if name == "messages.jsonl" || !strings.HasSuffix(name, ".jsonl") || strings.HasPrefix(name, ".") {
		return false
	}
	parent := filepath.Dir(path)
	for dir := parent; ; dir = filepath.Dir(dir) {
		switch strings.ToLower(filepath.Base(dir)) {
		case "sub-executions", "tool-outputs", "snapshots", "fitted-images":
			return false
		case "sessions":
			return dir == filepath.Dir(parent) && strings.EqualFold(filepath.Base(parent), "cli")
		}
		if filepath.Dir(dir) == dir {
			return true
		}
	}
}

func kiroV3ID(id string) bool {
	if id == "" {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func kiroV3Location(path string) (kiroV3Source, bool) {
	dir, name := filepath.Dir(path), filepath.Base(path)
	sub := strings.EqualFold(filepath.Base(dir), "sub-executions")
	if sub {
		if !strings.EqualFold(filepath.Ext(name), ".jsonl") {
			return kiroV3Source{}, false
		}
		dir = filepath.Dir(dir)
	} else if !strings.EqualFold(name, "messages.jsonl") {
		return kiroV3Source{}, false
	}
	session := filepath.Base(dir)
	for ancestor := dir; ; ancestor = filepath.Dir(ancestor) {
		switch strings.ToLower(filepath.Base(ancestor)) {
		case "cli", "snapshots", "fitted-images", "tool-outputs", "sub-executions":
			return kiroV3Source{}, false
		}
		if strings.EqualFold(filepath.Base(ancestor), "sessions") || filepath.Dir(ancestor) == ancestor {
			break
		}
	}
	if !kiroV3ID(session) {
		return kiroV3Source{}, false
	}
	s := kiroV3Source{dir: dir, session: session}
	if sub {
		s.owner, s.session = session, strings.TrimSuffix(name, filepath.Ext(name))
		if !kiroV3ID(s.session) || s.session == s.owner {
			return kiroV3Source{}, false
		}
	}
	return s, true
}

func matchKiroV3(host, path string) bool {
	if host != "kiro" {
		return false
	}
	_, ok := kiroV3Location(path)
	return ok
}

func kiroV3MetadataPaths(root, path string) []string {
	src, ok := kiroV3Location(path)
	if !ok || !within(root, src.dir) {
		return nil
	}
	return []string{filepath.Join(src.dir, "session.json")}
}

func (src kiroV3Source) sidecar(root string) (map[string]any, error) {
	path := filepath.Join(src.dir, "session.json")
	if !within(root, path) {
		return nil, errGrant
	}
	// A session being created can lack metadata momentarily. Treat it as
	// an incomplete file, not as revocation of the entire Kiro grant.
	if _, err := os.Lstat(path); err != nil {
		return nil, err
	}
	f, size, err := openTranscriptSnapshot(root, path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if size == 0 || size > 4<<20 {
		return nil, errExtraFormat
	}
	raw, err := io.ReadAll(io.LimitReader(f, size))
	if err != nil {
		return nil, err
	}
	var side map[string]any
	if int64(len(raw)) != size || json.Unmarshal(raw, &side) != nil || side == nil {
		return nil, errExtraFormat
	}
	return side, nil
}

func kiroV3Workspace(side map[string]any) string {
	for _, field := range []string{"workspacePaths", "rootPaths"} {
		paths, _ := side[field].([]any)
		for _, item := range paths {
			value, _ := item.(string)
			if value = strings.TrimSpace(value); value != "" && len(value) <= 4096 && !strings.ContainsAny(value, "\x00\n\r") {
				return redact.Sanitize(value)
			}
		}
	}
	return ""
}

func (src kiroV3Source) header(ctx context.Context, root string) (SessionMetadata, string, Record, error) {
	side, err := src.sidecar(root)
	if err != nil {
		return SessionMetadata{}, "", Record{}, err
	}
	meta := SessionMetadata{Session: src.session, Model: transcriptMeta(side, "modelId")}
	var prompt Record
	if src.owner == "" {
		meta.Title = transcriptMeta(side, "title")
	} else {
		meta.ParentSession, meta.Relation = src.owner, "subagent"
		prompt, meta.Title, err = src.dispatch(ctx, root)
	}
	return meta, kiroV3Workspace(side), prompt, err
}

func backfillKiroV3(ctx context.Context, root, path string) error {
	src, ok := kiroV3Location(path)
	if !ok || !within(root, path) {
		return errExtraFormat
	}
	meta, _, _, err := src.header(ctx, root)
	if err == nil {
		recordMetadata(ctx, meta)
	}
	return err
}

func parseKiroV3(ctx context.Context, host, path, root string, start Cursor, size int64, emit func(Record) error) (Cursor, error) {
	if err := ctx.Err(); err != nil {
		return start, err
	}
	src, ok := kiroV3Location(path)
	if host != "kiro" || !ok || start.Offset != 0 {
		return start, errExtraFormat
	}
	f, available, err := openTranscriptSnapshot(root, path)
	if err != nil {
		return start, err
	}
	defer f.Close()
	if size > available {
		return start, io.ErrUnexpectedEOF
	}
	if size == 0 {
		// An empty main transcript has no claim on its v2 predecessor.
		return Cursor{}, nil
	}
	meta, cwd, prompt, err := src.header(ctx, root)
	if err != nil {
		return start, err
	}
	r := cliReplay{session: src.session, cwd: cwd, subagent: src.owner != ""}
	if prompt.Text != "" {
		prompt.Session, prompt.CWD, prompt.Subagent = src.session, cwd, true
		r.messages = append(r.messages, prompt)
	}
	var index *kiroDispatchIndex
	batch, _ := ctx.Value(kiroBatchKey{}).(*kiroBatch)
	if src.owner == "" && batch != nil && batch.root == root {
		index = newKiroDispatchIndex()
		index.digests["workspace"] = key(cwd, meta.Model)
	}
	err = walkSnapshotLines(ctx, f, size, func(pos int64, raw []byte) error {
		return kiroV3Event(&r, pos, raw, index)
	})
	next := Cursor{}
	if index != nil {
		info, statErr := f.Stat()
		if statErr != nil {
			return start, statErr
		}
		if info.Size() != size {
			return start, errChanged
		}
		batch.remember(path, info, index, err)
		if err == nil {
			state, encodeErr := json.Marshal(index.digests)
			if encodeErr != nil {
				return start, encodeErr
			}
			next.State = string(state)
		}
	}
	if err != nil {
		return start, err
	}
	var prev string
	err = r.publish(ctx, func(rec Record) error {
		// Separate file generations even when both engines kept the same
		// event ID. A v3 withdrawal must not alter the saved v2 claim.
		if src.owner == "" {
			rec.ID = "v3:" + rec.ID
		}
		rec.OwnerSession, rec.Parent = src.owner, prev
		prev = rec.ID
		return emit(rec)
	})
	if err == nil && prev != "" {
		recordMetadata(ctx, meta)
	}
	return next, err
}

func kiroV3Event(r *cliReplay, pos int64, raw []byte, index *kiroDispatchIndex) error {
	// A tool result can contain megabytes of output. Determine the event
	// boundary without allocating its content or decoding embedded images.
	var header struct {
		Payload struct{ Type, OperationType string }
	}
	if raw[0] != '{' || json.Unmarshal(raw, &header) != nil {
		return fmt.Errorf("invalid Kiro event at byte %d", pos)
	}
	role := header.Payload.Type
	switch role {
	case "user":
		r.flush()
	case "assistant":
		// Only public speech enters history and consolidation. Reasoning,
		// compact summaries and unrecognized operations are not user turns.
		if op := header.Payload.OperationType; op != "" && op != "Say" {
			if op == "Reasoning" && r.current.Role == "assistant" {
				var placeholder struct{ Payload struct{ Content string } }
				if json.Unmarshal(raw, &placeholder) == nil && strings.Trim(placeholder.Payload.Content, ". …\t\n\r") == "" {
					return nil
				}
			}
			r.flush()
			return nil
		}
	case "tool_call", "tool_result", "sub_agent_start", "sub_agent_complete", "turn_start", "turn_end", "agent_note":
		r.flush()
		if role == "sub_agent_start" && index != nil {
			return index.add(raw)
		}
		return nil
	default:
		return nil
	}
	var row map[string]any
	if json.Unmarshal(raw, &row) != nil {
		return errExtraFormat
	}
	p, _ := row["payload"].(map[string]any)
	if exportHidden(row) || exportHidden(p) {
		return nil
	}
	text := snapshotVisibleText(p["content"])
	if text == "" {
		return nil
	}
	if r.subagent && role == "user" && !r.explicitInput {
		r.explicitInput = true
		// Only the initial user event can duplicate a synthetic dispatch.
		// A later request with the same wording is a distinct turn.
		if len(r.messages) == 1 && r.messages[0].ID == "dispatch:"+r.session && r.messages[0].Text == text {
			return nil
		}
	}
	first := r.current.Role != role
	if !first {
		text = "\n\n" + text
	}
	if err := r.append(role, text, pos, transcriptStamp(row["timestamp"])); err != nil {
		return err
	}
	if first {
		// One assistant response can span many Say payloads. Appending more
		// paragraphs must update the existing turn instead of creating one.
		r.current.ID = transcriptMeta(row, "id")
		if r.current.ID == "" {
			r.current.ID = transcriptFallbackID(pos, row, transcriptKey(role, text))
		}
	}
	return nil
}
