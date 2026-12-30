package native

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/Zker67/pro-memory/internal/redact"
)

// A fork can invalidate every earlier call. Stage only correlation data
// until the complete file and its project have been verified.
type archiveEvent struct {
	id, name string
	result   toolResult
}
type archiveBatch struct {
	events  []archiveEvent
	partial bool
}

func (a *archiveBatch) push(id, name string, result toolResult) {
	if id == "" || len(id) > 256 || len(a.events) >= 32768 {
		a.partial = true
		return
	}
	a.events = append(a.events, archiveEvent{id, name, result})
}

func (a *archiveBatch) call(id, name string) {
	if name == "" {
		a.partial = true
		return
	}
	a.push(id, name, toolUnknown)
}

func (a *archiveBatch) outcome(id string, flag any) {
	if result := toolOutcome(flag, ""); result != toolUnknown {
		a.push(id, "", result)
	}
}

func archiveToolVisible(block map[string]any, session, project string) bool {
	return toolScopeMatches(block, session, project) && block["hidden"] != true && block["isHidden"] != true &&
		block["visible"] != false && block["deleted"] != true && block["isTruncationMarker"] != true &&
		block["isSummary"] != true && block["truncationParent"] == nil
}

func (t *toolTally) archiveTools(ctx context.Context, host, session, project string, in ToolInput) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if session == "" || project == "" || in.ReadSeeker == nil || !filepath.IsAbs(in.Root) ||
		!filepath.IsLocal(in.RelativePath) || filepath.Clean(in.RelativePath) != in.RelativePath {
		return errGrant
	}
	path := filepath.Join(in.Root, in.RelativePath)
	var batch archiveBatch
	var err error
	switch host {
	case "kimi":
		if !matchCLISource(host, path) || filepath.Base(filepath.Dir(path)) != "main" ||
			redact.Sanitize(filepath.Base(kimiSessionDir(path))) != session || kimiWorkspace(ctx, in.Root, path, session) != project {
			return errGrant
		}
		err = batch.kimi(ctx, session, project, in)
	case "kilocode":
		if !matchAgentSource(host, path) || kiloSessionID(filepath.Base(filepath.Dir(path))) != session {
			return errGrant
		}
		err = batch.kilo(ctx, path, session, project, in)
	default:
		return errGrant
	}
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	for _, event := range batch.events {
		if event.name != "" {
			t.add(event.id, event.name)
		} else {
			t.resolve(event.id, event.result)
		}
	}
	t.partial = t.partial || batch.partial
	return nil
}

// Kimi CLI records loop events. Migrated and desktop wires use complete
// messages instead. Their occasional echoes share a call ID.
func (a *archiveBatch) kimi(ctx context.Context, session, project string, in ToolInput) error {
	reader := bufio.NewReaderSize(in, 64<<10)
	seen := false
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := transcriptLine(reader)
		if err == io.EOF && len(line) == 0 && seen {
			return nil
		}
		if err != nil {
			return errExtraFormat
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var row map[string]any
		if json.Unmarshal(line, &row) != nil || row == nil {
			return errExtraFormat
		}
		if row["type"] == "forked" {
			*a = archiveBatch{}
			seen = false
			continue
		}
		if !archiveToolVisible(row, session, project) || exportHidden(row) {
			continue
		}
		seen = true
		switch row["type"] {
		case "context.append_loop_event":
			event, _ := row["event"].(map[string]any)
			if exportHidden(event) || !archiveToolVisible(event, session, project) {
				continue
			}
			id := transcriptString(event, "toolCallId")
			switch event["type"] {
			case "tool.call":
				a.call(id, transcriptString(event, "name"))
			case "tool.result":
				metadata, _ := event["result"].(map[string]any)
				a.outcome(id, metadata["isError"])
			}
		case "context.append_message", "agent.message.appended":
			msg, _ := row["message"].(map[string]any)
			if row["type"] == "agent.message.appended" {
				if !archiveToolVisible(msg, session, project) {
					continue
				}
				msg, _ = msg["message"].(map[string]any)
			}
			if exportHidden(msg) || !archiveToolVisible(msg, session, project) {
				continue
			}
			switch msg["role"] {
			case "assistant":
				calls, _ := msg["toolCalls"].([]any)
				for _, raw := range calls {
					call, _ := raw.(map[string]any)
					if !archiveToolVisible(call, session, project) {
						continue
					}
					fn, ok := call["function"].(map[string]any)
					if !ok {
						fn = call
					}
					a.call(transcriptString(call, "id"), transcriptString(fn, "name"))
				}
			case "tool":
				a.outcome(transcriptString(msg, "toolCallId"), msg["isError"])
			}
		}
	}
}

func (a *archiveBatch) kilo(ctx context.Context, path, session, project string, in ToolInput) error {
	dir := filepath.Dir(path)
	root, err := os.OpenRoot(in.Root)
	if err != nil {
		return errGrant
	}
	defer root.Close()
	side := filepath.Join(filepath.Dir(in.RelativePath), "history_item.json")
	var item map[string]any
	if info, err := root.Lstat(side); !errors.Is(err, os.ErrNotExist) {
		if err != nil || !info.Mode().IsRegular() || !extraMetadata(in.Root, filepath.Join(in.Root, side), &item) {
			return errGrant
		}
	}
	if parent := transcriptMeta(item, "parentTaskId"); parent != "" && parent != filepath.Base(dir) {
		return errGrant
	}
	task := kiloTask{workspace: transcriptMeta(item, "workspace"), prompts: map[string]string{}}
	decoder := json.NewDecoder(in)
	if first, err := decoder.Token(); err != nil || first != json.Delim('[') {
		return errExtraFormat
	}
	seen := false
	for decoder.More() {
		if err := ctx.Err(); err != nil {
			return err
		}
		var row map[string]any
		if decoder.Decode(&row) != nil || row == nil {
			return errExtraFormat
		}
		role := transcriptString(row, "role")
		if !kiloVisibleEntry(row, role) || exportHidden(row) || !archiveToolVisible(row, session, project) {
			continue
		}
		if role == "user" && task.workspace == "" {
			task.message(role, row["content"])
		}
		if task.workspace != project {
			continue
		}
		seen = true
		blocks, _ := row["content"].([]any)
		for _, raw := range blocks {
			b, _ := raw.(map[string]any)
			if !archiveToolVisible(b, session, project) {
				continue
			}
			switch {
			case role == "assistant" && b["type"] == "tool_use":
				name := transcriptString(b, "name")
				if name != "attempt_completion" {
					a.call(transcriptString(b, "id"), name)
				}
			case role == "user" && b["type"] == "tool_result":
				a.outcome(transcriptString(b, "tool_use_id"), b["is_error"])
			}
		}
	}
	if end, err := decoder.Token(); err != nil || end != json.Delim(']') {
		return errExtraFormat
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errExtraFormat
	}
	if !seen || task.workspace != project {
		return errGrant
	}
	return nil
}
