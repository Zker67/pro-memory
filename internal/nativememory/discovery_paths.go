package nativememory

import (
	"os"
	"path/filepath"
	"strings"
)

// Account roots are client-specific. A transcript directory can locate a
// sibling store, but is never passed to inventory or offered as a grant.
type accountLayout struct {
	home, env, history string
}

var accountLayouts = map[string]accountLayout{
	"codex":            {".codex", "CODEX_HOME", "sessions"},
	"claude":           {".claude", "CLAUDE_CONFIG_DIR", "projects"},
	"gemini":           {".gemini", "GEMINI_CLI_HOME", "tmp"},
	"hermes":           {".hermes", "HERMES_HOME", ""},
	"openclaw":         {".openclaw", "OPENCLAW_STATE_DIR", "agents"},
	"grok":             {".grok", "", "sessions"},
	"zcode":            {".zcode", "ZCODE_STORAGE_DIR", "cli/db"},
	"craft":            {".craft-agent/workspaces", "", ""},
	"mimo":             {".local/share/mimocode", "", ""},
	"omp":              {".omp/agent", "", "sessions"},
	"kimi":             {".kimi-code", "KIMI_CODE_HOME", "sessions"},
	"pi":               {".pi/agent", "PI_CODING_AGENT_DIR", "sessions"},
	"factory":          {".factory", "", "sessions"},
	"deepseek_harness": {".dsh", "DSH_HOME", "sessions"},
	"kiro":             {".kiro", "", "sessions"},
	"qoder":            {".qoder", "QODER_CONFIG_DIR", "projects"},
	"codebuddy":        {".codebuddy", "CODEBUDDY_CONFIG_DIR", "projects"},
	"opencode":         {".config/opencode", "OPENCODE_CONFIG_DIR", ""},
	"trae_cn":          {".trae-cn", "", "memodock"},
	"alma":             {".config/alma", "", ""},
}

func (d *discovery) locations(in DiscoveryInput, useEnv bool) {
	project := in.ProjectRoot
	d.dataLocations(in, useEnv)
	if !in.ProjectOnly {
		d.clientLocations(in, useEnv)
	}
	if d.project != "" {
		d.local = true
		d.projectLocations(project)
		d.local = false
	}
	d.profiles(in, useEnv)
}

func (d *discovery) dataLocations(in DiscoveryInput, useEnv bool) {
	home := in.Home
	if d.agent == "opencode" || d.agent == "kilo" || d.agent == "kilocode" {
		name := d.agent
		if name == "kilocode" {
			name = "kilo"
		}
		roots := []string{filepath.Join(home, ".local/share", name)}
		if useEnv && safeBase(os.Getenv("XDG_DATA_HOME")) {
			roots = append(roots, filepath.Join(os.Getenv("XDG_DATA_HOME"), name))
		}
		if d.agent != "kilocode" {
			roots = append(roots, in.Roots[d.agent])
			roots = append(roots, in.ExtraRoots[d.agent]...)
		}
		for _, root := range roots {
			if !safeBase(root) {
				continue
			}
			if name == "kilo" {
				d.kiloProjects(filepath.Join(root, "memory"))
			} else {
				mem := filepath.Join(root, "files", "memory")
				d.add(mem, "个人记忆", false)
				d.subfolders(filepath.Join(mem, "projects"), "", "项目记忆", true)
			}
		}
	}
}

func (d *discovery) clientLocations(in DiscoveryInput, useEnv bool) {
	home := in.Home
	switch d.agent {
	case "codebuddy":
		bases := []string{filepath.Join(home, "AppData/Local"), filepath.Join(home, ".local/share"), filepath.Join(home, "Library/Application Support")}
		if useEnv && safeBase(os.Getenv("LOCALAPPDATA")) {
			bases = append(bases, os.Getenv("LOCALAPPDATA"))
		}
		for _, dir := range bases {
			d.add(filepath.Join(dir, "CodeBuddyExtension/Data/Public/.memories"), "IDE 个人记忆", false)
		}
	case "cursor", "cursor_ide":
		// Existing Cursor rules are project-scoped even for a personal copy.
		d.candidate(filepath.Join(home, ".cursor/rules"), "个人规则（仅当前项目）", true, d.project == "")
	case "finch":
		// Finch Home is user-chosen and distinct from the default global
		// ~/.finch profile. Never infer it from the current user home.
		for _, root := range append([]string{in.Roots["finch"]}, in.ExtraRoots["finch"]...) {
			if !filepath.IsAbs(root) || strings.HasPrefix(filepath.ToSlash(root), "//") {
				continue
			}
			root = filepath.FromSlash(root)
			base := root
			suffix := filepath.FromSlash("/.finch/pi/sessions")
			if len(root) > len(suffix) && strings.EqualFold(root[len(root)-len(suffix):], suffix) {
				base = root[:len(root)-len(suffix)]
			}
			if !safeBase(base) || sameNativePath(base, home) || strings.EqualFold(filepath.Base(base), ".finch") {
				continue
			}
			if st, err := localStat(root); err != nil || !st.IsDir() {
				continue
			}
			d.add(filepath.Join(base, "USER.md"), "个人偏好", false)
			d.add(filepath.Join(base, "MEMORY.md"), "个人记忆", false)
			d.add(filepath.Join(base, "memory"), "每日记忆", false)
			d.add(filepath.Join(base, "FINCH.md"), "助手指令", false)
			d.add(filepath.Join(base, "SOUL.md"), "行为指令", false)
		}
	case "qwen_work":
		d.workspace(filepath.Join(home, ".qwenworkcn/awareness/main"))
	case "qwen_legacy":
		d.workspace(filepath.Join(home, "qoderwork/awareness/main"))
	case "deepseek_harness":
		d.add(filepath.Join(home, ".agents/AGENTS.md"), "个人 AGENTS.md", false)
	case "antigravity":
		for _, client := range []string{"antigravity", "antigravity-ide", "antigravity-cli"} {
			d.subfolders(filepath.Join(home, ".gemini", client, "knowledge"), "artifacts", "知识条目", false)
		}
	case "devin":
		d.add(filepath.Join(home, "AppData/Roaming/devin/AGENTS.md"), "个人 AGENTS.md", false)
		if useEnv && safeBase(os.Getenv("APPDATA")) {
			d.add(filepath.Join(os.Getenv("APPDATA"), "devin/AGENTS.md"), "个人 AGENTS.md", false)
		}
	case "kimi":
		d.add(filepath.Join(home, ".agents/AGENTS.md"), "个人 AGENTS.md", false)
	}
}

func (d *discovery) projectLocations(project string) {
	for _, loc := range suggestedLocations(d.agent, "", project, false).Choices {
		d.add(loc.Path, loc.Label, true)
	}
	if d.agent == "factory" {
		d.add(filepath.Join(project, "CLAUDE.md"), "兼容 CLAUDE.md 指令", true)
	}
	if d.agent == "kilo" || d.agent == "kilocode" {
		for _, name := range []string{".kilocode", ".kilo"} {
			d.add(filepath.Join(project, name, "rules", "memory-bank"), "旧版项目规则", true)
		}
		d.add(filepath.Join(project, "AGENTS.md"), "项目 AGENTS.md", true)
	}
	if d.agent == "deepseek_harness" {
		d.add(filepath.Join(project, "CLAUDE.local.md"), "项目本地 CLAUDE.md", true)
		d.add(filepath.Join(project, "AGENTS.local.md"), "项目本地 AGENTS.md", true)
	}
	if d.agent == "claude" {
		d.add(filepath.Join(project, ".claude", "CLAUDE.md"), "项目配置指令", true)
		d.add(filepath.Join(project, ".claude", "rules"), "项目规则", true)
		for _, name := range []string{"agent-memory", "agent-memory-local"} {
			d.subfolders(filepath.Join(project, ".claude", name), "", "项目子代理记忆", true)
		}
	}
}

func (d *discovery) profiles(in DiscoveryInput, useEnv bool) {
	if in.ProjectOnly {
		switch d.agent {
		case "gemini", "grok", "claude":
		default:
			return
		}
	}
	home := in.Home
	layout, ok := accountLayouts[d.agent]
	if !ok {
		for _, loc := range suggestedLocations(d.agent, home, "", false).Choices {
			d.add(loc.Path, loc.Label, false)
		}
		return
	}
	base := filepath.Join(home, layout.home)
	profiles := d.accountRoots(in, useEnv, layout, base)
	if d.agent == "codex" && in.CurrentOnly && useEnv && os.Getenv("CODEX_HOME") != "" {
		override := os.Getenv("CODEX_HOME")
		if !safeBase(override) {
			d.page.CodexStatus = "unavailable"
			return
		}
		profiles = []string{filepath.Clean(override)}
	}
	visited := map[string]bool{}
	defaults := suggestedLocations(d.agent, home, "", false).Choices
	for _, p := range profiles {
		if !safeBase(p) || visited[p] || d.ctx.Err() != nil {
			continue
		}
		visited[p] = true
		for _, loc := range defaults {
			// Grok chooses one storage mode for both global and project memory.
			// Do not add the file picker's legacy shortcut before that choice.
			if d.agent == "grok" {
				continue
			}
			rel, err := filepath.Rel(base, loc.Path)
			if err != nil || !filepath.IsLocal(rel) {
				continue
			}
			if d.agent == "codex" && in.CurrentOnly && (rel == "memories" || rel == "memories_1.sqlite") {
				continue
			}
			if d.agent == "hermes" && rel != "memories" {
				continue
			}
			d.add(filepath.Join(p, rel), loc.Label, false)
		}
		d.profile(p, sameNativePath(p, base) || useEnv && d.agent == "claude" && personalClaudeConfig(p))
	}
}

func (d *discovery) accountRoots(in DiscoveryInput, useEnv bool, layout accountLayout, base string) []string {
	home := in.Home
	profiles := []string{base}
	if d.agent == "alma" {
		profiles = append(profiles, filepath.Join(home, "AppData/Roaming/Alma"), filepath.Join(home, "Library/Application Support/Alma"))
	}
	if d.agent == "hermes" {
		profiles = append(profiles, filepath.Join(home, "AppData", "Local", "hermes"))
	}
	if d.agent == "openclaw" {
		profiles = append(profiles, filepath.Join(home, ".clawdbot"))
	}
	if useEnv {
		override := func(key, rel string) {
			if p := os.Getenv(key); safeBase(p) {
				profiles = append(profiles, filepath.Join(p, rel))
			}
		}
		if layout.env != "" {
			rel := ""
			if d.agent == "gemini" {
				rel = ".gemini"
			}
			override(layout.env, rel)
		}
		switch d.agent {
		case "mimo":
			override("MIMOCODE_HOME", "data")
			override("XDG_DATA_HOME", "mimocode")
		case "hermes":
			override("LOCALAPPDATA", "hermes")
		case "opencode":
			override("XDG_CONFIG_HOME", "opencode")
		case "openclaw":
			override("OPENCLAW_HOME", ".openclaw")
		case "alma":
			override("XDG_CONFIG_HOME", "alma")
			override("APPDATA", "Alma")
		}
	}
	for _, root := range append([]string{in.Roots[d.agent]}, in.ExtraRoots[d.agent]...) {
		if d.agent == "opencode" {
			continue
		}
		if root == "" || !filepath.IsAbs(root) || strings.HasPrefix(filepath.ToSlash(root), "//") {
			continue
		}
		prefix := root
		if layout.history != "" {
			suffix := string(filepath.Separator) + filepath.FromSlash(layout.history)
			if d.agent == "codex" && strings.EqualFold(filepath.Base(root), "archived_sessions") {
				suffix = string(filepath.Separator) + "archived_sessions"
			}
			root = filepath.FromSlash(root)
			if len(root) > len(suffix) && strings.EqualFold(root[len(root)-len(suffix):], suffix) {
				prefix = root[:len(root)-len(suffix)]
			}
		}
		if !safeBase(prefix) {
			continue
		}
		if info, err := localStat(root); err != nil || !info.IsDir() {
			continue
		}
		if d.agent == "claude" && strings.EqualFold(filepath.Base(filepath.Dir(prefix)), "projects") {
			// A single authorized history bucket is not an account home.
			if d.project != "" && sameNativePath(filepath.Base(prefix), claudeProjectSlug(d.project)) {
				d.claudeBindings(filepath.Dir(filepath.Dir(prefix)))
			}
			d.add(filepath.Join(prefix, "memory"), "项目自动记忆", true)
			continue
		}
		profiles = append(profiles, prefix)
	}
	return profiles
}

func (d *discovery) subfolders(base, rel, caption string, project bool) {
	if d.in.AutoOnly && project && !d.local || d.in.ProjectOnly && !project {
		return
	}
	d.children(base, func(dir string) { d.add(filepath.Join(dir, rel), caption, project) })
}

func (d *discovery) profile(base string, personal bool) {
	add := func(rel, caption string) { d.add(filepath.Join(base, rel), caption, false) }
	switch d.agent {
	case "mimo":
		add("memory/global", "个人记忆")
		d.subfolders(filepath.Join(base, "memory/projects"), "", "项目记忆", true)
	case "craft":
		if d.in.AutoOnly {
			return
		}
		d.children(base, func(dir string) { d.subfolders(filepath.Join(dir, "projects"), "MEMORY.md", "项目记忆", true) })
	case "codex":
		if d.in.CurrentOnly {
			d.codexProfile(base)
			return
		}
		add("memories_v2_1.sqlite", "新版全局线程记忆库")
		add("memories_v2/memory_summary.md", "新版记忆摘要")
		add("memories_v2/rollout_summaries", "新版会话记忆摘要")
		add("memories_v2/extensions/ad_hoc/notes", "新版补充记忆")
		add("memories/rollout_summaries", "会话记忆摘要")
		add("memories/extensions/ad_hoc/notes", "补充记忆")
	case "codebuddy", "qoder":
		d.subfolders(filepath.Join(base, "projects"), "memory", "项目记忆", true)
		if d.agent == "codebuddy" {
			add("memories/global", "个人记忆")
			if d.in.AutoOnly {
				return
			}
			d.children(filepath.Join(base, "memories"), func(dir string) {
				if strings.EqualFold(filepath.Base(dir), "global") {
					d.add(dir, "个人记忆", false)
				} else {
					d.add(dir, "旧版项目记忆", true)
				}
			})
		}
	case "claude":
		add("rules", "个人规则")
		d.claudeBindings(base)
		d.subfolders(filepath.Join(base, "projects"), "memory", "项目自动记忆", true)
		d.subfolders(filepath.Join(base, "agent-memory"), "", "子代理记忆", !personal)
	case "gemini":
		d.geminiProjects(base)
	case "zcode":
		d.subfolders(filepath.Join(base, "cli/memories/projects"), "memory", "项目记忆", true)
	case "grok":
		add("AGENTS.md", "个人 AGENTS.md")
		d.grokMemories(base)
	case "hermes":
		add("SOUL.md", "助手指令")
		d.children(filepath.Join(base, "profiles"), func(dir string) {
			d.add(filepath.Join(dir, "memories"), "账号记忆", false)
			d.add(filepath.Join(dir, "SOUL.md"), "账号指令", false)
		})
	case "openclaw":
		d.children(base, func(dir string) {
			name := filepath.Base(dir)
			if name == "workspace" || strings.HasPrefix(name, "workspace-") {
				d.workspace(dir)
			}
		})
	case "alma":
		d.workspace(base)
		add("chat_threads.db", "Alma 全局记忆库")
		d.children(filepath.Join(base, "bots"), func(dir string) {
			d.add(filepath.Join(dir, "MEMORY.md"), "助手记忆", false)
			d.add(filepath.Join(dir, "memory"), "助手日记", false)
		})
	case "omp":
		if d.in.AutoOnly {
			return
		}
		d.children(filepath.Join(base, "memories"), func(dir string) {
			if strings.EqualFold(filepath.Base(dir), "sharpshooter") {
				d.subfolders(dir, "", "项目决策", true)
				return
			}
			d.add(dir, "项目记忆", true)
			d.add(filepath.Join(dir, "rollout_summaries"), "会话记忆摘要", true)
		})
	case "trae_cn":
		add("memory/user_profile.md", "用户画像")
		d.subfolders(filepath.Join(base, "memory/projects"), "project_memory.md", "项目记忆", true)
	case "kiro":
		add("memories", "个人 Markdown 文档")
		d.subfolders(filepath.Join(base, "identities"), "memories", "账号 Markdown 文档", false)
	}
}

func (d *discovery) workspace(dir string) {
	d.add(filepath.Join(dir, "MEMORY.md"), "长期记忆", false)
	d.add(filepath.Join(dir, "USER.md"), "用户偏好", false)
	d.add(filepath.Join(dir, "memory"), "每日记忆目录", false)
	if d.agent == "alma" {
		return
	}
	instructions := []string{"AGENTS.md", "SOUL.md"}
	if d.agent == "openclaw" {
		instructions = append(instructions, "IDENTITY.md", "TOOLS.md", "HEARTBEAT.md", "BOOTSTRAP.md")
	}
	for _, name := range instructions {
		d.add(filepath.Join(dir, name), "工作区指令 "+name, false)
	}
}
