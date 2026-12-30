package native

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"

	"github.com/Zker67/pro-memory/internal/store"
)

var errChatToolScope = errors.New("unverified chat tool session")

func (t *toolTally) chatTools(ctx context.Context, host, session, project string, in ToolInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Neither replica cache nor local trajectory supplies a project. Never
	// infer one from the cache directory, user text, or a tool argument.
	if in.ReadSeeker == nil || !filepath.IsLocal(in.RelativePath) || project != store.HistoryUnassigned {
		return errChatToolScope
	}
	path := filepath.Join(in.Root, in.RelativePath)
	switch host {
	case "grok_bot":
		if filepath.Base(filepath.Dir(path)) != "sand-client-persistence" || !matchExportSource(host, path) {
			return errChatToolScope
		}
		return t.grokBotTools(ctx, session, filepath.Base(path), in)
	case "doubao":
		if !matchDesktopSource(host, path) {
			return errChatToolScope
		}
		return t.doubaoTools(ctx, session, path, in)
	}
	return errChatToolScope
}

func (t *toolTally) grokBotTools(ctx context.Context, session, name string, in ToolInput) error {
	id, reader, err := grokReplicaInput(name, in)
	if err != nil || id == "" || id != session {
		return errChatToolScope
	}
	var doc struct {
		SchemaVersion int
		Value         struct {
			PrecedingTimestampMs json.RawMessage
			Entries              []json.RawMessage
		}
	}
	d := json.NewDecoder(reader)
	if d.Decode(&doc) != nil || d.Decode(new(json.RawMessage)) != io.EOF || doc.SchemaVersion != 1 || doc.Value.Entries == nil {
		return errChatToolScope
	}
	// A rolling cache may contain only the recent suffix. Do not attempt
	// to reconstruct earlier calls from roster previews or notices.
	if len(doc.Value.PrecedingTimestampMs) > 0 {
		t.partial = true
	}
	for i, raw := range doc.Value.Entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		var entry struct {
			Kind string
			Seq  float64
		}
		if json.Unmarshal(raw, &entry) != nil {
			return errChatToolScope
		}
		if i == 0 && entry.Seq > 1 {
			t.partial = true
		}
		if entry.Kind != "tool-call" {
			continue
		}
		var row map[string]any
		if json.Unmarshal(raw, &row) != nil || row == nil {
			return errChatToolScope
		}
		if row["kind"] != "tool-call" || !grokVisible(row) || row["isStreaming"] == true {
			continue
		}
		call := transcriptString(row, "id")
		t.add(call, transcriptString(row, "name"))
		t.resolve(call, toolOutcome(nil, transcriptString(row, "status")))
	}
	return ctx.Err()
}

// Trajectories contain OpenAI-shaped calls. Ignore arguments, output,
// attachment references and assignment text when determining the outcome.
func (t *toolTally) doubaoTools(ctx context.Context, session, path string, in ToolInput) error {
	var role string
	if in.Metadata != nil {
		data, err := io.ReadAll(io.LimitReader(in.Metadata, (4<<20)+1))
		if err != nil || len(data) > 4<<20 {
			return errChatToolScope
		}
		_, role = parseDoubaoAssignments(data, true)
	}
	if id, child := doubaoSession(path, role); child || id != session {
		return errChatToolScope
	}
	r := bufio.NewReaderSize(in, 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := transcriptLine(r)
		if err == io.EOF && len(line) == 0 {
			return nil
		}
		if err != nil {
			return errChatToolScope
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var row struct {
			Role, ParentToolUseID, Status  string
			Hidden, IsStreaming, IsPartial bool
			ToolCallID                     string `json:"tool_call_id"`
			IsError                        *bool  `json:"is_error"`
			Calls                          []struct {
				ID, Name, Status               string
				Hidden, IsStreaming, IsPartial bool
				Function                       *struct{ Name string }
			} `json:"tool_calls"`
		}
		if json.Unmarshal(line, &row) != nil || row.Role == "" {
			return errChatToolScope
		}
		if row.Hidden || row.IsStreaming || row.IsPartial || row.ParentToolUseID != "" {
			continue
		}
		switch row.Role {
		case "assistant":
			for _, call := range row.Calls {
				if call.Hidden || call.IsStreaming || call.IsPartial {
					continue
				}
				name := call.Name
				if call.Function != nil {
					name = call.Function.Name
				}
				t.add(call.ID, name)
				t.resolve(call.ID, toolOutcome(nil, call.Status))
			}
		case "tool":
			t.resolve(row.ToolCallID, toolOutcome(row.IsError, row.Status))
		}
	}
}
