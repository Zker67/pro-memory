package native

import (
	"context"
	"encoding/json"
	"io"
)

func (t *toolTally) piMessage(row map[string]any) {
	msg, _ := row["message"].(map[string]any)
	if exportHidden(row) || exportHidden(msg) || msg["runtimeContextCarrier"] == true {
		return
	}
	switch msg["role"] {
	case "assistant":
		blocks, _ := msg["content"].([]any)
		for _, block := range blocks {
			b, _ := block.(map[string]any)
			if b["type"] == "toolCall" {
				t.add(transcriptString(b, "id"), transcriptString(b, "name"))
			}
		}
	case "toolResult":
		t.resolve(transcriptString(msg, "toolCallId"), toolOutcome(msg["isError"], ""))
	}
}

// Finch and OpenClaw only expose the selected branch. Index small graph
// fields first, then visit active rows in chronological order without ever
// holding a transcript's worth of arguments or results in memory.
func (t *toolTally) branchJournal(ctx context.Context, host, session, project string, in ToolInput) bool {
	finch := host == "finch"
	index := finchIndex{nodes: make(map[string]finchNode)}
	linked := false
	ok := scanToolLines(ctx, in, finch, func(seq int, line []byte) bool {
		var ev finchEvent
		if json.Unmarshal(line, &ev) != nil {
			return false
		}
		if !finch {
			// OpenClaw's tip is the last entry when the graph has links.
			if ev.Type == "session" {
				ev.Kind = "header"
			} else {
				ev.Kind = "entry"
				ev.CustomType = ""
				if ev.ID == "" {
					return ev.Type != "message"
				}
				linked = linked || ev.ParentID != ""
				if linked {
					index.tip = ev.ID
				}
			}
		}
		if ev.Kind == "header" && index.header {
			return false
		}
		if ev.Kind == "entry" && !index.header {
			return false
		}
		return index.add(seq, ev, line) == nil
	})
	if !ok || !index.header || index.meta.Session != session || index.cwd != project {
		return false
	}
	cut, err := index.selectBranch()
	if err != nil || index.parent != "" && cut == 0 {
		return false
	}
	if _, err = in.Seek(0, io.SeekStart); err != nil {
		return false
	}
	return scanToolLines(ctx, in, finch, func(seq int, line []byte) bool {
		var ev finchEvent
		if json.Unmarshal(line, &ev) != nil {
			return false
		}
		node := index.nodes[ev.ID]
		if seq <= cut || node.seq != seq || index.tip != "" && !node.active || ev.Type != "message" {
			return true
		}
		var row map[string]any
		if json.Unmarshal(line, &row) != nil {
			return false
		}
		if toolScopeMatches(row, session, project) {
			t.piMessage(row)
		}
		return true
	})
}
