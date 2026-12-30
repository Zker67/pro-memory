package native

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"slices"
	"strings"
)

// Gemini CLI writes mutable history as JSON or a journal of messages, patches
// and rewinds. Keep only visible text and ordering until the last complete row.
type geminiHistory struct {
	session, cwd string
	title, model string
	order        []string
	messages     map[string]Record
	tools        *geminiTools // non-nil only when the user requests a tool summary
}

func geminiText(value any) string {
	parts, ok := value.([]any)
	if !ok {
		return transcriptContent(value)
	}
	var texts []string
	for _, raw := range parts {
		part, _ := raw.(map[string]any)
		if part["thought"] == true || (part["type"] != nil && part["type"] != "text") {
			continue
		}
		if txt := transcriptText(transcriptString(part, "text")); txt != "" {
			texts = append(texts, txt)
		}
	}
	return strings.Join(texts, "\n")
}

func (g *geminiHistory) put(msg map[string]any) error {
	role := extraFirst(msg, "type", "role")
	if role == "" {
		return errExtraFormat
	}
	id := extraFirst(msg, "id", "messageId")
	var body string
	switch role {
	case "gemini", "model", "assistant":
		role = "assistant"
		if model := extraFirst(msg, "model", "modelId"); model != "" {
			g.model = model
		}
		body = geminiText(msg["content"])
	case "user":
		body = geminiText(msg["content"])
	default:
		// Even non-visible entries can be rewind targets.
		role = ""
	}
	if id == "" {
		var previous string
		if len(g.order) > 0 {
			previous = g.order[len(g.order)-1]
		}
		id = extraSnapshotID(msg, len(g.order), previous)
	}
	if _, exists := g.messages[id]; !exists {
		g.order = append(g.order, id)
	}
	if g.tools != nil {
		g.messages[id] = Record{Role: role}
		return g.tools.replace(id, role, msg)
	}
	rec := Record{ID: id, Role: role, Text: body, Timestamp: transcriptStamp(msg["timestamp"])}
	if calls, ok := msg["toolCalls"].([]any); ok && role == "assistant" {
		state := transcriptState{CWD: g.cwd}
		state.writes(map[string]any{"tool_calls": calls})
		rec.ModifiedFiles = state.Writes
	}
	g.messages[id] = rec
	return nil
}

func (g *geminiHistory) patch(patch map[string]any) error {
	if patch == nil {
		return errExtraFormat
	}
	updates, _ := patch["updates"].([]any)
	for _, raw := range append(updates, patch) {
		change, _ := raw.(map[string]any)
		id := transcriptMeta(change, "id")
		msg, ok := g.messages[id]
		if _, patched := change["toolCalls"]; patched && ok && g.tools != nil {
			if err := g.tools.replace(id, msg.Role, change); err != nil {
				return err
			}
		}
		if body, present := change["content"]; present && ok && msg.Role != "" {
			msg.Text = geminiText(body)
			g.messages[id] = msg
		}
	}
	removed, _ := patch["removeIds"].([]any)
	for _, raw := range removed {
		if id, ok := raw.(string); ok {
			delete(g.messages, id)
		}
	}
	order, _ := patch["orderIds"].([]any)
	if len(removed) == 0 && len(order) == 0 {
		return nil
	}
	sorted := make([]string, 0, len(g.messages))
	seen := make(map[string]bool, len(g.messages))
	add := func(id string) {
		if _, ok := g.messages[id]; ok && !seen[id] {
			sorted = append(sorted, id)
			seen[id] = true
		}
	}
	for _, raw := range order {
		if id, ok := raw.(string); ok {
			add(id)
		}
	}
	for _, id := range g.order {
		add(id)
	}
	g.order = sorted
	return nil
}

func (g *geminiHistory) read(row map[string]any) error {
	if row == nil {
		return errExtraFormat
	}
	if target, ok := row["$rewindTo"]; ok {
		id, ok := target.(string)
		if !ok {
			return errExtraFormat
		}
		i := max(0, slices.Index(g.order, id))
		for _, key := range g.order[i:] {
			delete(g.messages, key)
		}
		g.order = g.order[:i]
		return nil
	}
	if patch, ok := row["$patch"]; ok {
		obj, _ := patch.(map[string]any)
		return g.patch(obj)
	}
	if set, ok := row["$set"]; ok {
		row, _ = set.(map[string]any)
		if row == nil {
			return errExtraFormat
		}
	} else if row["messages"] == nil && row["id"] != nil && row["type"] != nil {
		return g.put(row)
	}
	if sid := extraFirst(row, "sessionId", "id"); sid != "" {
		g.session = sid
	}
	if title := extraFirst(row, "title", "summary", "name"); title != "" {
		g.title = title
	}
	if cwd := extraFirst(row, "cwd", "projectRoot", "workspace"); cwd != "" {
		g.cwd = cwd
	}
	if value, ok := row["messages"]; ok {
		list, ok := value.([]any)
		if !ok {
			return errExtraFormat
		}
		clear(g.messages)
		g.order = nil
		for _, raw := range list {
			msg, _ := raw.(map[string]any)
			if err := g.put(msg); err != nil {
				return err
			}
		}
	} else if row["sessionId"] == nil && row["id"] == nil && row["lastUpdated"] == nil {
		for key := range row {
			if strings.HasPrefix(key, "$") {
				return errExtraFormat
			}
		}
	}
	return nil
}

func parseGemini(ctx context.Context, r io.Reader, path, root string, emit func(Record) error) error {
	g := geminiHistory{messages: make(map[string]Record), cwd: geminiCWD(root, path)}
	if err := g.decode(ctx, r, path); err != nil {
		return err
	}
	return g.deliver(ctx, emit)
}

func (g *geminiHistory) decode(ctx context.Context, r io.Reader, path string) error {
	if strings.HasSuffix(strings.ToLower(path), ".jsonl") {
		br := bufio.NewReaderSize(r, 64<<10)
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			line, err := transcriptLine(br)
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
			if len(bytes.TrimSpace(line)) == 0 {
				continue
			}
			var row map[string]any
			if json.Unmarshal(line, &row) != nil {
				return errExtraFormat
			}
			if err := g.read(row); err != nil {
				return err
			}
		}
	} else {
		var row map[string]any
		dec := json.NewDecoder(io.LimitReader(r, (64<<20)+1))
		if dec.Decode(&row) != nil || dec.InputOffset() > 64<<20 || dec.Decode(new(any)) != io.EOF || row["messages"] == nil {
			return errExtraFormat
		}
		if err := g.read(row); err != nil {
			return err
		}
	}
	if g.session == "" {
		return errExtraFormat
	}
	return nil
}

func (g *geminiHistory) deliver(ctx context.Context, emit func(Record) error) error {
	recordMetadata(ctx, SessionMetadata{Session: g.session, Title: g.title, Model: g.model})
	var pending []string
	var prev string
	for _, id := range g.order {
		if err := ctx.Err(); err != nil {
			return err
		}
		msg := g.messages[id]
		pending = append(pending, msg.ModifiedFiles...)
		if msg.Text == "" {
			continue
		}
		msg.ModifiedFiles, pending = pending, nil
		msg.Session, msg.Parent, msg.CWD = g.session, prev, g.cwd
		if err := emit(msg); err != nil {
			return err
		}
		prev = id
	}
	return nil
}
