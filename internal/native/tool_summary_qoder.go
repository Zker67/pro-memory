package native

import (
	"context"
	"encoding/json"
	"io"
	"path/filepath"
)

// Qoder rewinds can leave abandoned tool calls in the journal. Project the
// active leaf before counting, including assistant fragments sharing one
// response ID and the corresponding result children.
func (t *toolTally) qoderJournal(ctx context.Context, session, project string, in ToolInput) bool {
	if cliSubagentDir(in.RelativePath) != "" {
		return false
	}
	tree := qoderTree{
		session:      cliProjectSession(in.RelativePath),
		fileIdentity: filepath.Base(filepath.Dir(in.RelativePath)) == "transcript" || qwenProject(filepath.Join(in.Root, in.RelativePath)),
	}
	seen := map[string]int{}
	if !scanToolLines(ctx, in, false, func(seq int, line []byte) bool {
		var row map[string]any
		if json.Unmarshal(line, &row) != nil || row == nil {
			return false
		}
		if row["isSidechain"] == true {
			return true
		}
		if msg, ok := row["message"].(map[string]any); ok {
			delete(msg, "content")
		}
		if tree.add(row, int64(seq)) != nil {
			return false
		}
		if id := transcriptMeta(row, "uuid"); id != "" {
			seen[id] = seq
		}
		return true
	}) || tree.session != session {
		return false
	}
	ids, err := tree.branch()
	if err != nil {
		return false
	}
	selected := map[string]bool{}
	responses := map[string]bool{}
	cwd := tree.worktree
	if cwd == "" {
		cwd = tree.relocated
	}
	fixed := cwd != ""
	for _, id := range ids {
		n := tree.nodes[id]
		if !fixed && n.CWD != "" {
			cwd = n.CWD
		}
		if cwd == project {
			selected[id] = true
			if n.response != "" {
				responses[n.response] = true
			}
		}
	}
	if len(selected) == 0 {
		return false
	}
	for _, id := range tree.order {
		n := tree.nodes[id]
		if responses[n.response] && (n.CWD == "" || n.CWD == project) {
			selected[id] = true
		}
	}
	if _, err = in.Seek(0, io.SeekStart); err != nil {
		return false
	}
	return scanToolLines(ctx, in, false, func(seq int, line []byte) bool {
		var row map[string]any
		if json.Unmarshal(line, &row) != nil {
			return false
		}
		id := transcriptMeta(row, "uuid")
		n := tree.nodes[id]
		if id == "" || seen[id] != seq || !selected[id] && !(n.Role == "user" && selected[n.Parent]) {
			return true
		}
		msg, _ := row["message"].(map[string]any)
		if !exportHidden(row) && !exportHidden(msg) && row["isVisibleInTranscriptOnly"] != true && toolScopeMatches(row, session, project) {
			t.anthropicBlocks(n.Role, msg)
		}
		return true
	})
}
