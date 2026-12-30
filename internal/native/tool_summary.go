package native

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
)

// Categories are a closed set. Client-controlled tool names (including
// custom MCP names), arguments and outputs must never reach the UI.
const commandGroup = "执行命令"

type ToolGroup struct {
	Label                    string
	Calls, Succeeded, Failed int
}
type ToolSummary struct {
	Groups         []ToolGroup
	Calls, Unknown int
	Partial        bool
}

type toolResult uint8

const (
	toolUnknown toolResult = iota
	toolSuccess
	toolFailure
)

type toolCall struct {
	group  int
	result toolResult
}

type toolTally struct {
	calls           map[string]toolCall
	groups          []ToolGroup
	partial         bool
	dbBytes, dbRows int
}

func toolGroup(name string) string {
	key := strings.ReplaceAll(strings.ToLower(name), "-", "_")
	if strings.HasPrefix(key, "mcp__") || strings.HasPrefix(key, "mcp_") && strings.Contains(key[4:], "_") {
		return "MCP 工具"
	}
	switch key {
	case "read", "read_file", "view_image", "list_dir", "ls", "read_file_v2", "view", "view_file",
		"readfile", "read_many_files", "notebookread", "notebook_read", "open_file":
		return "读取文件"
	case "grep", "glob", "grep_files", "search", "search_files", "codebase_search", "grep_search",
		"file_search", "search_file_content", "glob_file_search", "semantic_search", "find", "list", "list_directory",
		"list_files", "find_files", "list_dir_v2", "ripgrep_raw_search":
		return "搜索代码"
	case "edit", "write", "multiedit", "notebookedit", "apply_patch", "write_file", "multi_edit", "create", "create_file",
		"write_to_file", "edit_file", "search_replace", "str_replace", "str_replace_editor", "str_replace_based_edit_tool",
		"replace", "replace_in_file", "apply_diff", "insert_edit_into_file", "replace_string_in_file", "notebook_edit",
		"patch", "strreplace", "edit_file_v2", "edit_file_v2_search_replace", "edit_file_v2_write", "applypatch":
		return "编辑文件"
	case "bash", "shell", "shell_command", "exec_command", "write_stdin", "powershell", "exec", "execute",
		"local_shell", "run_terminal_cmd", "run_shell_command", "execute_command", "run_command", "run_in_terminal",
		"terminal", "container.exec", "run_terminal_command_v2":
		return commandGroup
	case "websearch", "web_search", "google_web_search", "web_search_call", "search_web":
		return "网页搜索"
	case "webfetch", "web_fetch", "fetch", "fetch_webpage", "read_url", "open_url", "fetchurl":
		return "访问网页"
	case "task", "agent", "spawn_agent", "create_agent", "send_message", "wait_agent", "task_v2", "subagent", "launch_agent", "new_task":
		return "子代理"
	case "todowrite", "todo_write", "update_plan", "todoread", "todo_read", "update_todos", "manage_todo_list", "update_current_step":
		return "任务计划"
	default:
		return "其他工具"
	}
}

func (t *toolTally) add(id, name string) {
	if id == "" || name == "" || len(id) > 256 || len(t.calls) >= 16384 {
		t.partial = true
		return
	}
	if _, ok := t.calls[id]; ok {
		return
	}
	label := toolGroup(name)
	index := 0
	for index < len(t.groups) && t.groups[index].Label != label {
		index++
	}
	if index == len(t.groups) {
		t.groups = append(t.groups, ToolGroup{Label: label})
	}
	t.calls[id] = toolCall{group: index}
	t.groups[index].Calls++
}

func (t *toolTally) resolve(id string, result toolResult) {
	c, ok := t.calls[id]
	if !ok || result == toolUnknown || c.result != toolUnknown {
		return
	}
	c.result = result
	t.calls[id] = c
	if result == toolSuccess {
		t.groups[c.group].Succeeded++
	} else {
		t.groups[c.group].Failed++
	}
}

func ToolSummarySupported(host string) bool {
	switch parserHost(host) {
	case "claude", "codex", "factory", "pi", "omp", "finch", "openclaw", "workbuddy", "codebuddy", "deepseek_harness", "craft", "qoder", "qwen_work", "kiro", "opencode", "kilo", "grok", "hermes",
		"alma", "mimo", "devin", "zcode", "cursor", "antigravity", "kilocode", "kimi", "grok_bot", "doubao", "gemini":
		return true
	default:
		return false
	}
}

// ToolInput only borrows the caller's bounded snapshot. SQLite also requires
// a pinned file identity for its own read-only transaction.
type ToolInput struct {
	io.ReadSeeker
	Root, RelativePath, Stamp string
	Metadata                  io.Reader
	Database                  os.FileInfo
}

// SummarizeTools consumes bounded, grant-checked snapshots, one physical
// file at a time. Missing identity must not inherit a previous file's scope.
func SummarizeTools(ctx context.Context, host, session, project string, inputs []ToolInput) (ToolSummary, error) {
	if session == "" || project == "" {
		return ToolSummary{}, errors.New("missing tool scope")
	}
	origin := host
	host = parserHost(host)
	t := toolTally{calls: make(map[string]toolCall)}
	matched := false
	for _, input := range inputs {
		if ctx.Err() != nil {
			return ToolSummary{}, ctx.Err()
		}
		var err error
		accepted := true
		switch {
		case host == "cursor" || host == "antigravity":
			err = t.editorTools(ctx, origin, session, project, input)
		case input.Database != nil:
			err = t.database(ctx, host, session, project, input)
		case host == "gemini":
			err = t.geminiTools(ctx, session, project, input)
		case host == "kimi" || host == "kilocode":
			err = t.archiveTools(ctx, host, session, project, input)
		case host == "grok_bot" || host == "doubao":
			err = t.chatTools(ctx, host, session, project, input)
		default:
			accepted = t.journal(ctx, host, session, project, input)
		}
		if err != nil {
			return ToolSummary{}, err
		}
		if ctx.Err() != nil {
			return ToolSummary{}, ctx.Err()
		}
		if !accepted {
			t.partial = true
		}
		matched = matched || accepted
	}
	if !matched {
		return ToolSummary{}, errors.New("unverified tool session")
	}
	summary := ToolSummary{Calls: len(t.calls), Groups: t.groups, Partial: t.partial}
	for _, g := range t.groups {
		summary.Unknown += g.Calls - g.Succeeded - g.Failed
	}
	return summary, ctx.Err()
}

func (t *toolTally) claudeTool(line []byte, session, project string) bool {
	var row struct {
		Type, SessionID, Cwd string
		IsSidechain, IsMeta  bool
		Message              struct{ Content json.RawMessage }
	}
	if json.Unmarshal(line, &row) != nil {
		t.partial = true
		return false
	}
	if row.SessionID != session || row.Cwd != project || row.IsSidechain || row.IsMeta ||
		(row.Type != "assistant" && row.Type != "user") {
		return false
	}
	content := row.Message.Content
	if len(content) == 0 || content[0] != '[' {
		return true
	}
	var blocks []struct {
		Type, ID, Name string
		ToolUseID      string `json:"tool_use_id"`
		IsError        *bool  `json:"is_error"`
	}
	if json.Unmarshal(content, &blocks) != nil {
		t.partial = true
		return false
	}
	for _, b := range blocks {
		if row.Type == "assistant" && b.Type == "tool_use" {
			t.add(b.ID, b.Name)
		}
		if row.Type == "user" && b.Type == "tool_result" {
			t.resolve(b.ToolUseID, toolOutcome(b.IsError, ""))
		}
	}
	return true
}

func (t *toolTally) codexTool(line []byte, state *transcriptState, session, project string) bool {
	var record struct {
		Type      string
		Payload   json.RawMessage
		Timestamp any
	}
	if json.Unmarshal(line, &record) != nil {
		*state = transcriptState{}
		return false
	}
	if record.Type == "session_meta" || record.Type == "turn_context" {
		var row map[string]any
		if json.Unmarshal(line, &row) != nil {
			*state = transcriptState{}
			return false
		}
		if record.Type == "session_meta" {
			*state = transcriptState{}
		}
		state.codex(row)
		return true
	}
	if record.Type != "response_item" || state.CodexKind != codexVisible || state.Subagent || state.Session != session || state.CWD != project || state.inherited(map[string]any{"timestamp": record.Timestamp}) {
		return true
	}
	var p struct {
		Type, Name, Status string
		CallID             string `json:"call_id"`
		Output             json.RawMessage
		IsError            *bool `json:"is_error"`
	}
	if json.Unmarshal(record.Payload, &p) != nil {
		return false
	}
	switch p.Type {
	case "function_call", "custom_tool_call":
		t.add(p.CallID, p.Name)
	case "function_call_output", "custom_tool_call_output":
		if call, ok := t.calls[p.CallID]; ok {
			// A search or reader may quote another program's exit header.
			// Only the runner's own output can report a process exit code.
			command := t.groups[call.group].Label == commandGroup
			t.resolve(p.CallID, codexResult(p.Status, p.IsError, p.Output, command))
		}
	}
	return true
}

// A completed transport is not proof that the command succeeded. Only
// count explicit outcome fields and the runner's fixed status line.
func codexResult(status string, isError *bool, raw json.RawMessage, command bool) toolResult {
	if status == "failed" || status == "error" || isError != nil && *isError {
		return toolFailure
	}
	if len(raw) > 0 && raw[0] == '"' {
		var out string
		if json.Unmarshal(raw, &out) == nil {
			if code, ok := toolExitCode(out); command && ok {
				if code != 0 {
					return toolFailure
				}
				return toolSuccess
			}
			if strings.HasPrefix(out, "{") {
				raw = []byte(out)
			}
		}
	}
	var envelope struct {
		Metadata struct {
			ExitCode *int `json:"exit_code"`
		}
	}
	if len(raw) > 0 && raw[0] == '{' && json.Unmarshal(raw, &envelope) == nil && envelope.Metadata.ExitCode != nil {
		if *envelope.Metadata.ExitCode != 0 {
			return toolFailure
		}
		return toolSuccess
	}
	if isError != nil || status == "success" {
		return toolSuccess
	}
	return toolUnknown
}

func toolExitCode(out string) (int, bool) {
	// Never interpret quoted output or a tool's body as a runner status.
	for line := range strings.SplitSeq(out[:min(len(out), 512)], "\n") {
		line = strings.TrimSpace(strings.ToLower(line))
		if line == "output:" {
			break
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "error:"))
		for _, prefix := range []string{"process exited with code ", "exit code:", "exit code ", "exit status:", "exit status "} {
			if rest, ok := strings.CutPrefix(line, prefix); ok {
				code, err := strconv.Atoi(strings.TrimSpace(rest))
				return code, err == nil
			}
		}
		if line != "" && !strings.HasPrefix(line, "chunk id:") && !strings.HasPrefix(line, "wall time:") {
			break
		}
	}
	return 0, false
}
