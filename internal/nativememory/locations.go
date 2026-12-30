package nativememory

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Location is only a suggestion for the local file picker. It confers no
// access. In particular, Claude's lossy project name can refer to more than
// one workspace. Always show the resulting path before the user grants it.
type Location struct {
	Label, Path string
}

type Locations struct {
	Start   string
	Choices []Location
}

// SuggestedLocations constructs paths without probing any client files.
// Version-specific stores require the authorized local discovery result.
func SuggestedLocations(agent, home, project string) Locations {
	return suggestedLocations(agent, home, project, true)
}

func suggestedLocations(agent, home, project string, picker bool) Locations {
	out := Locations{Start: project}
	add := func(label, base, rel string) {
		if base != "" {
			out.Choices = append(out.Choices, Location{label, filepath.Join(base, filepath.FromSlash(rel))})
		}
	}
	start := func(rel string) {
		if home != "" {
			out.Start = filepath.Join(home, filepath.FromSlash(rel))
		}
	}
	switch agent {
	case "codex":
		start(".codex")
		// Only the raw format inventory needs legacy candidates. Discovery
		// replaces them with the active profile for the local library.
		if !picker {
			add("默认记忆目录", home, ".codex/memories")
		}
		add("默认规则目录", home, ".codex/rules")
		add("项目 AGENTS.md", project, "AGENTS.md")
		if !picker && project == "" {
			add("全局线程记忆库", home, ".codex/memories_1.sqlite")
		}
		add("个人 AGENTS.md", home, ".codex/AGENTS.md")
	case "claude":
		start(".claude/projects")
		if project != "" && home != "" {
			name := claudeProjectSlug(project)
			add("项目自动记忆", out.Start, filepath.Join(name, "memory"))
		}
		add("个人 CLAUDE.md", home, ".claude/CLAUDE.md")
		add("项目 CLAUDE.md", project, "CLAUDE.md")
		add("项目本地指令", project, "CLAUDE.local.md")
	case "cursor", "cursor_ide":
		add("项目规则目录", project, ".cursor/rules")
		add("旧版项目规则", project, ".cursorrules")
	case "kiro":
		add("项目指导目录", project, ".kiro/steering")
	case "qoder":
		start(".qoder")
		add("个人 AGENTS.md", home, ".qoder/AGENTS.md")
		add("个人记忆", home, ".qoder/memory")
		add("项目指令", project, "AGENTS.md")
		add("项目本地指令", project, "AGENTS.local.md")
		add("项目规则", project, ".qoder/rules")
	case "copilot":
		add("个人指令", home, ".copilot/copilot-instructions.md")
		add("个人规则", home, ".copilot/instructions")
		add("项目规则", project, ".github/instructions")
		add("项目指令文件", project, ".github/copilot-instructions.md")
	case "gemini":
		// The client chooses a project identifier. Never guess it from the
		// project basename or offer the entire transcript root as a source.
		start(".gemini/tmp")
		add("个人 GEMINI.md", home, ".gemini/GEMINI.md")
		add("项目 GEMINI.md", project, "GEMINI.md")
	case "hermes":
		start(".hermes/memories")
		add("记忆目录", home, ".hermes/memories")
		add("长期记忆", home, ".hermes/memories/MEMORY.md")
		add("用户偏好", home, ".hermes/memories/USER.md")
		if picker && runtime.GOOS == "windows" && home != "" {
			if current, err := os.UserHomeDir(); err == nil && strings.EqualFold(home, current) {
				if base := os.Getenv("LOCALAPPDATA"); filepath.IsAbs(base) {
					add("Windows 本地记忆", base, "hermes/memories")
				}
			}
		}
	case "openclaw":
		start(".openclaw/workspace")
		add("默认工作区记忆", home, ".openclaw/workspace/MEMORY.md")
		add("用户偏好", home, ".openclaw/workspace/USER.md")
		add("每日记忆目录", home, ".openclaw/workspace/memory")
		add("当前工作区记忆", project, "MEMORY.md")
		add("当前工作区日记", project, "memory")
	case "workbuddy", "codebuddy":
		start(".codebuddy")
		add("个人 CODEBUDDY.md", home, ".codebuddy/CODEBUDDY.md")
		add("个人规则", home, ".codebuddy/rules")
		add("项目 CODEBUDDY.md", project, "CODEBUDDY.md")
		add("项目本地偏好", project, "CODEBUDDY.local.md")
		add("项目配置指令", project, ".codebuddy/CODEBUDDY.md")
		add("项目规则", project, ".codebuddy/rules")
	case "deepseek_harness":
		start(".dsh")
		add("个人 AGENTS.md", home, ".dsh/AGENTS.md")
		add("项目 AGENTS.md", project, "AGENTS.md")
		add("项目 CLAUDE.md", project, "CLAUDE.md")
	case "grok":
		start(".grok")
		add("项目 AGENTS.md", project, "AGENTS.md")
	case "devin":
		add("个人 AGENTS.md", home, ".config/devin/AGENTS.md")
		add("个人规则", home, ".devin/rules")
		add("个人全局指令", home, ".devin/global_rules.md")
		add("项目规则", project, ".devin/rules")
		add("项目全局指令", project, ".devin/global_rules.md")
	case "kimi":
		add("个人 SYSTEM.md", home, ".kimi-code/SYSTEM.md")
		add("项目专用指令", project, ".kimi-code/AGENTS.md")
		add("个人 AGENTS.md", home, ".kimi-code/AGENTS.md")
		add("项目 AGENTS.md", project, "AGENTS.md")
	case "pi":
		for _, file := range []string{"AGENTS.override.md", "CLAUDE.md", "SYSTEM.md", "APPEND_SYSTEM.md"} {
			add("个人 "+file, home, ".pi/agent/"+file)
			rel := file
			if file == "SYSTEM.md" || file == "APPEND_SYSTEM.md" {
				rel = filepath.Join(".pi", file)
			}
			add("项目 "+file, project, rel)
		}
		start(".pi/agent")
		add("个人 AGENTS.md", home, ".pi/agent/AGENTS.md")
		add("项目 AGENTS.md", project, "AGENTS.md")
	case "opencode":
		start(".config/opencode")
		add("个人 AGENTS.md", home, ".config/opencode/AGENTS.md")
		add("项目 AGENTS.md", project, "AGENTS.md")
	case "factory":
		start(".factory")
		add("个人 AGENTS.md", home, ".factory/AGENTS.md")
		add("项目 AGENTS.md", project, "AGENTS.md")
		add("项目专用指令", project, ".factory/AGENTS.md")
	case "antigravity":
		start(".gemini")
		add("个人 AGENTS.md", home, ".gemini/AGENTS.md")
		add("个人 GEMINI.md", home, ".gemini/GEMINI.md")
		add("个人规则", home, ".gemini/config/rules")
		add("项目 AGENTS.md", project, "AGENTS.md")
		add("项目 GEMINI.md", project, "GEMINI.md")
		add("项目规则", project, ".agents/rules")
	case "zcode":
		start(".zcode/cli/memories/projects")
	}
	return out
}

func claudeProjectSlug(project string) string {
	return strings.Map(func(r rune) rune {
		if 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9' {
			return r
		}
		return '-'
	}, project)
}
