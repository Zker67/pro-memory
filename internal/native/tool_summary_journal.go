package native

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"path/filepath"
)

// An absent result, in-progress status, or output that only looks like an
// error is not evidence of either success or failure.
func toolOutcome(flag any, status string) toolResult {
	if p, ok := flag.(*bool); ok && p != nil {
		flag = *p
	}
	if flag == true || status == "error" || status == "failed" {
		return toolFailure
	}
	switch status {
	case "success", "succeeded", "completed":
		return toolSuccess
	case "":
		if flag == false {
			return toolSuccess
		}
	}
	return toolUnknown
}

func scanToolLines(ctx context.Context, input ToolInput, batch bool, visit func(int, []byte) bool) bool {
	lines := bufio.NewScanner(input)
	lines.Buffer(make([]byte, 64<<10), 2<<20)
	n := 0
	for lines.Scan() {
		if ctx.Err() != nil {
			return false
		}
		line := bytes.TrimSpace(lines.Bytes())
		if len(line) == 0 {
			continue
		}
		if batch && line[0] == '[' {
			var records []json.RawMessage
			if json.Unmarshal(line, &records) != nil {
				return false
			}
			for _, record := range records {
				n++
				if ctx.Err() != nil || !visit(n, record) {
					return false
				}
			}
		} else {
			n++
			if !visit(n, line) {
				return false
			}
		}
	}
	return lines.Err() == nil
}

type toolJournal struct {
	*toolTally
	host, session, project, path string
	matched                      bool
	cut                          string
	st                           lineSourceState
	droid                        droidState
}

// Every file starts with a fresh identity. Do not carry a last good scope
// through an unparseable row or a branch whose origin cannot be verified.
func (t *toolTally) journal(ctx context.Context, host, session, project string, in ToolInput) bool {
	if host == "openclaw" || host == "finch" {
		return t.branchJournal(ctx, host, session, project, in)
	}
	if host == "qwen_work" && !qwenProject(filepath.Join(in.Root, in.RelativePath)) {
		return false
	}
	if host == "qoder" || host == "qwen_work" {
		return t.qoderJournal(ctx, session, project, in)
	}
	var state transcriptState
	j := toolJournal{toolTally: t, host: host, session: session, project: project, path: filepath.Join(in.Root, in.RelativePath)}
	switch host {
	case "grok":
		if in.Metadata == nil || !matchCLISource(host, j.path) || filepath.Base(filepath.Dir(j.path)) != session {
			return false
		}
		var side struct{ Info struct{ Cwd string } }
		if !decodeToolMetadata(in.Metadata, &side) || side.Info.Cwd != project {
			return false
		}
	case "kiro":
		src, ok := kiroV3Location(j.path)
		if !ok || src.owner != "" || src.session != session || in.Metadata == nil {
			return false
		}
		var side map[string]any
		if !decodeToolMetadata(in.Metadata, &side) || kiroV3Workspace(side) != project {
			return false
		}
		for _, key := range []string{"workspacePaths", "rootPaths"} {
			dirs, _ := side[key].([]any)
			for _, dir := range dirs {
				if dir != project {
					return false
				}
			}
		}
	case "codebuddy", "workbuddy":
		if cliSubagentDir(in.RelativePath) != "" {
			return false
		}
		j.st.Session = cliProjectSession(in.RelativePath)
	case "craft":
		if !matchDesktopSource(host, in.RelativePath) || filepath.ToSlash(filepath.Dir(in.RelativePath)) != session {
			return false
		}
	case "deepseek_harness":
		if _, ok := harnessGeneration(filepath.Base(in.RelativePath)); !ok {
			return false
		}
	}
	ok := scanToolLines(ctx, in, false, func(seq int, line []byte) bool {
		switch host {
		case "codex":
			if !t.codexTool(line, &state, session, project) {
				return false
			}
			if state.Session == session && state.CWD == project && state.CodexKind == codexVisible && !state.Subagent {
				j.matched = true
			}
			return true
		case "grok":
			return j.grok(line)
		case "kiro":
			return j.kiro(line)
		case "claude":
			j.matched = t.claudeTool(line, session, project) || j.matched
			return true
		}
		var row map[string]any
		if json.Unmarshal(line, &row) != nil || row == nil {
			return false
		}
		j.st.Number = int64(seq)
		switch host {
		case "pi", "omp":
			return j.pi(row)
		case "codebuddy", "workbuddy":
			return j.buddy(row)
		case "factory":
			return j.factory(row)
		case "deepseek_harness":
			return j.harness(row)
		case "craft":
			return j.craft(row)
		default:
			return false
		}
	})
	if !ok {
		t.partial = true
	}
	return j.matched
}

func (j *toolJournal) pi(row map[string]any) bool {
	kind := transcriptString(row, "type")
	if j.st.Session == "" {
		if _, err := j.st.piEvent(j.host, row); err != nil {
			return false
		}
		if j.st.Session == "" { // OMP title
			return true
		}
		if j.st.Session != j.session || j.st.CWD != j.project {
			return false
		}
		j.matched = true
	} else if kind == "session" {
		return false
	}
	if kind == "message" && toolScopeMatches(row, j.session, j.project) {
		j.piMessage(row)
	}
	return true
}

func (j *toolJournal) buddy(row map[string]any) bool {
	kind := transcriptString(row, "type")
	if row["isSidechain"] == true {
		return true
	}
	if id := extraFirst(row, "sessionId", "session_id"); id != "" && id != j.st.Session {
		j.st.Session, j.st.CWD = id, ""
	}
	if dir := transcriptMeta(row, "cwd"); dir != "" {
		j.st.CWD = dir
	}
	if j.st.Session != j.session || j.st.CWD != j.project {
		return true
	}
	j.matched = true
	flags, _ := row["providerData"].(map[string]any)
	if row["isMeta"] == true || flags["isMeta"] == true || flags["isCompactInternal"] == true || flags["isSummary"] == true {
		return true
	}
	switch kind {
	case "function_call":
		j.add(transcriptString(row, "callId"), transcriptString(row, "name"))
	case "function_call_result":
		j.resolve(transcriptString(row, "callId"), toolOutcome(row["isError"], transcriptString(row, "status")))
	case "assistant", "user":
		msg, _ := row["message"].(map[string]any)
		j.anthropicBlocks(kind, msg)
	case "message":
		j.anthropicBlocks(transcriptString(row, "role"), row)
	}
	return true
}

func (j *toolJournal) factory(row map[string]any) bool {
	kind := transcriptString(row, "type")
	if j.st.Number == 1 && kind == "session_start" {
		j.droid.header(row)
		if j.droid.Session != j.session || j.droid.Subagent {
			return false
		}
		j.cut = j.droid.PendingCut
		return true
	}
	if kind == "session_start" {
		return false
	}
	if j.cut != "" {
		if extraFirst(row, "id", "uuid", "messageId") == j.cut {
			j.cut = ""
		}
		return true
	}
	if row["isSidechain"] == true {
		return false
	}
	msg, _ := row["message"].(map[string]any)
	if msg == nil {
		msg = row
	}
	if droidHidden(row) || droidHidden(msg) {
		return true
	}
	if !j.droid.Header && extraFirst(row, "sessionId", "session_id") != j.session {
		return true
	}
	if dir := extraFirst(row, "cwd", "projectRoot"); dir != "" {
		j.droid.CWD = dir
	}
	if j.droid.CWD != j.project || !toolScopeMatches(row, j.session, j.project) {
		return true
	}
	j.matched = true
	j.anthropicBlocks(transcriptString(msg, "role"), msg)
	return true
}

func (j *toolJournal) harness(row map[string]any) bool {
	if _, err := j.st.harnessEvent(row, j.path); err != nil || j.st.Subagent || j.st.Session != j.session || j.st.CWD != j.project || j.st.Harness.Seeded || j.st.Harness.SeedLength > 0 {
		return false
	}
	j.matched = true
	if toolScopeMatches(row, j.session, j.project) && row["surfaceOp"] != "replace" {
		if op, _ := row["surfaceOp"].(map[string]any); op["op"] != "replace" {
			j.harnessTools(row)
		}
	}
	return true
}

func (j *toolJournal) craft(row map[string]any) bool {
	kind := transcriptString(row, "type")
	if j.st.Number == 1 {
		if row["type"] != nil || row["hidden"] == true || row["taskDraft"] == true || craftDirectory(row, filepath.Dir(j.path)) != j.project {
			return false
		}
		j.cut = transcriptMeta(row, "branchFromMessageId")
		return true
	}
	if j.cut != "" {
		if transcriptMeta(row, "id") == j.cut {
			j.cut = ""
		}
		return true
	}
	j.matched = true
	if kind == "tool" && row["hidden"] != true && row["isSidechain"] != true {
		id := extraFirst(row, "toolUseId", "id")
		j.add(id, transcriptString(row, "toolName"))
		j.resolve(id, toolOutcome(row["isError"], transcriptString(row, "toolStatus")))
	}

	return true
}

func toolScopeMatches(row map[string]any, session, project string) bool {
	id := extraFirst(row, "sessionId", "session_id")
	cwd := extraFirst(row, "cwd", "projectRoot")
	return (id == "" || id == session) && (cwd == "" || cwd == project) && row["isSidechain"] != true && row["isMeta"] != true
}

func (t *toolTally) anthropicBlocks(role string, msg map[string]any) {
	blocks, _ := msg["content"].([]any)
	for _, block := range blocks {
		b, _ := block.(map[string]any)
		switch {
		case role == "assistant" && b["type"] == "tool_use":
			t.add(transcriptString(b, "id"), transcriptString(b, "name"))
		case role == "user" && b["type"] == "tool_result":
			t.resolve(transcriptString(b, "tool_use_id"), toolOutcome(b["is_error"], ""))
		}
	}
}

func (t *toolTally) harnessTools(row map[string]any) {
	data, _ := row["data"].(map[string]any)
	msg, _ := data["message"].(map[string]any)
	blocks, _ := msg["content"].([]any)
	switch row["type"] {
	case "assistant/message":
		for _, block := range blocks {
			b, _ := block.(map[string]any)
			if b["type"] == "tool-call" {
				t.add(transcriptString(b, "id"), transcriptString(b, "name"))
			}
		}
	case "tool/result":
		if msg["toolCallId"] == nil && len(blocks) > 0 {
			msg, _ = blocks[0].(map[string]any)
		}
		result := toolOutcome(msg["isError"], "")
		if data["error"] != nil {
			result = toolFailure
		}
		t.resolve(transcriptString(msg, "toolCallId"), result)
	}
}

func decodeToolMetadata(meta io.Reader, dst any) bool {
	raw, err := io.ReadAll(io.LimitReader(meta, (4<<20)+1))
	return err == nil && len(raw) <= 4<<20 && json.Unmarshal(raw, dst) == nil
}
