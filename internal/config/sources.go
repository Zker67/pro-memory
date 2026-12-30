package config

import (
	"slices"
	"strings"
)

// A transcript reader does not imply a Hook implementation. Example is a
// directory hint only. Nothing here expands an authorization or probes a home.
type SourceSpec struct{ ID, Name, Example string }

var sources = []SourceSpec{
	{"codex", "Codex", ".codex/sessions 或 .codex（含归档）"},
	{"claude", "Claude Code", ".claude/projects"},
	{"gemini", "Gemini CLI", ".gemini（含项目索引）或 .gemini/tmp"},
	{"cursor", "Cursor", ".cursor/projects（文本会话）"},
	{"cursor_ide", "Cursor IDE", "Cursor/User（IDE 会话数据库）"},
	{"factory", "Factory Droid", ".factory/sessions"},
	{"antigravity", "Antigravity", ".gemini（仅三端 Antigravity）或单端的 brain 目录"},
	{"hermes", "Hermes", ".hermes 或含 state.db 的目录"},
	{"opencode", "OpenCode", ".local/share/opencode"},
	{"kilo", "Kilo CLI", ".local/share/kilo"},
	{"kilocode", "Kilo Code", "kilocode.kilo-code/tasks"},
	{"copilot", "GitHub Copilot CLI", ".copilot"},
	{"openclaw", "OpenClaw", ".openclaw/agents"},
	{"pi", "Pi", ".pi/agent/sessions"},
	{"omp", "Oh My Pi", ".omp/agent/sessions"},
	{"kimi", "Kimi Code", ".kimi-code（含会话索引）"},
	{"deepseek_harness", "DeepSeek Harness", ".dsh/sessions"},
	{"workbuddy", "WorkBuddy", ".workbuddy/projects"},
	{"codebuddy", "CodeBuddy", ".codebuddy/projects"},
	{"kiro", "Kiro CLI / IDE", ".kiro/sessions（含 CLI 和 v3 工作区）"},
	{"alma", "Alma", "Alma 数据目录（chat_threads.db）或会话导出目录"},
	{"finch", "Finch", ".finch/pi/sessions"},
	{"qoder", "Qoder CLI", ".qoder/projects"},
	{"qwen_work", "千问办公", ".qwenworkcn/projects 或 .qwen/projects"},
	{"qwen_legacy", "千问办公（旧版）", ".qoderworkcn/projects（QoderWork CN）"},
	{"grok", "Grok Build", ".grok/sessions"},
	{"grok_bot", "Grok Bot", "sand-client-persistence（近期缓存）或 .grokbot/exports"},
	{"zcode", "ZCode", ".zcode（含桌面索引）或 .zcode/cli/db"},
	{"mimo", "MiMo Code", ".local/share/mimocode"},
	{"devin", "Devin CLI", ".local/share/devin/cli 或 devin/cli"},
	{"trae_cn", "Trae CN", ".trae-cn/memodock（仅交接记录）"},
	{"craft", "Craft Agents", ".craft-agent/workspaces"},
	{"doubao", "豆包工作", "agent_mode/workspace/.sessions（仅本机任务）"},
}

func Sources() []SourceSpec { return slices.Clone(sources) }

var sourceIDs = func() []string {
	ids := make([]string, len(sources))
	for i, s := range sources {
		ids[i] = s.ID
	}
	return ids
}()

func SourceIDs() []string { return slices.Clone(sourceIDs) }

func normalizeSource(host string) (string, bool) {
	h := strings.ToLower(strings.TrimSpace(host))
	return h, slices.Contains(sourceIDs, h)
}
