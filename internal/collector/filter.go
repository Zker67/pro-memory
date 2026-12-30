package collector

import (
	"regexp"
	"strings"
	"sync"
	"unicode"

	"github.com/Zker67/pro-memory/internal/hostprompt"
	"github.com/Zker67/pro-memory/internal/redact"
)

const (
	defaultMaxCleanRunes    = 1500
	defaultMinCleanRunes    = 8
	defaultMinCJKCleanRunes = 3
)

// Read-only history commands use the collector's path parser without running
// consolidation. Compile each filter only when a message actually needs it.
func lazyPattern(expr string) func() *regexp.Regexp {
	return sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(expr) })
}

var (
	fencedBlockRe      = lazyPattern("(?s)```[a-zA-Z0-9_+-]*\\n.*?```")
	xmlWrapperStart    = lazyPattern(`(?i)^\s*<(?:system_message|environment_context|user_instructions|instructions|turn_aborted|local-command-caveat|local-command-stdout|command-name|command-message|system-reminder|additional_metadata|user_settings_change|ide_opened_file|ide_selection|task-notification|conversation_history|codeg-now|skill)\b`)
	chatterOnlyRe      = lazyPattern(`^(?i)(?:(?:ok|okay|yes|no|yep|nope|sure|thanks|thank you|thx|lgtm|done|continue|go on|go ahead|proceed|looks good|try again|nice|great|cool|good|got it|sounds good|hello|hi|好的|好了|好|行|可以|收到|继续|继续吧|继续执行|接着做|往下走|谢谢|感谢|明白|了解|知道了|没问题|ok的|可以的|嗯|哦|现在呢|然后呢|过了|改吧|做吧|开始吧|再试一次|重试一下|你好|您好|你都做好吧|你继续看着)[!！。.,，?？~～\s]*){1,3}$`)
	shortChoiceReplyRe = lazyPattern(`^(?i)(?:(?:好的|可以|行|ok|okay|嗯)[,，、\s]*)?(?:(?:按|选|照)(?:第?\s*[1-9一二三四五]\s*(?:种|个|条|项)|方案\s*[1-9a-dA-D一二三四五]|(?:你|您)(?:的)?(?:建议|方案|思路|说的)|这(?:个|套)?(?:方案|建议)?)|就这么|直接)(?:直接)?(?:动手|开始)?(?:改|做|来|办|干|执行|实施|推进|落地)?(?:吧|就行|就好|即可)?[!！。.,，?？~～\s]*$`)

	// Paired host/IDE wrapper blocks that may either stand alone (pure noise) or be prepended to a real user prompt.
	// Stripping the wrapper block preserves the user's actual prompt while dropping boilerplate-only messages.
	stripHostBlockRes = sync.OnceValue(func() []*regexp.Regexp {
		return []*regexp.Regexp{
			regexp.MustCompile(`(?is)<ide_opened_file\b[^>]*>.*?</ide_opened_file>`),
			regexp.MustCompile(`(?is)<ide_selection\b[^>]*>.*?</ide_selection>`),
			regexp.MustCompile(`(?is)<task-notification\b[^>]*>.*?</task-notification>`),
			regexp.MustCompile(`(?is)<local-command-stdout\b[^>]*>.*?</local-command-stdout>`),
			regexp.MustCompile(`(?is)<local-command-caveat\b[^>]*>.*?</local-command-caveat>`),
			regexp.MustCompile(`(?is)<conversation_history\b[^>]*>.*?</conversation_history>`),
			regexp.MustCompile(`(?is)<system-reminder\b[^>]*>.*?</system-reminder>`),
			regexp.MustCompile(`(?is)<codeg-now\b[^>]*>.*?</codeg-now>`),
			regexp.MustCompile(`(?is)<skill\b[^>]*>.*?</skill>`),
		}
	})

	// Attachment placeholders such as `[image]` or `[image: screenshot.png]` emitted by hosts.
	stripAttachmentPlaceholderRe = lazyPattern(`(?i)\[(?:image|img|file|attachment|screenshot|audio|video)(?:\s*(?::[^\]]*|#?\d+))?\]`)

	// Known non-user-facing tool names that clients serialize into role='assistant' rows as
	// " <ToolName> <args/summary>" when the assistant invokes a tool without emitting prose.
	pureToolNames = map[string]bool{
		// Claude Code / Factory
		"Bash": true, "Read": true, "Edit": true, "Write": true, "MultiEdit": true,
		"NotebookEdit": true, "Grep": true, "Glob": true, "LS": true, "Skill": true,
		"Agent": true, "Task": true, "TaskOutput": true, "TaskStop": true,
		"ToolSearch": true, "TodoWrite": true, "WebFetch": true, "WebSearch": true,
		"EnterPlanMode": true, "ExitPlanMode": true, "Monitor": true,
		// Codex
		"exec": true, "wait": true, "shell": true, "shell_command": true,
		"apply_patch": true, "exec_command": true, "write_stdin": true,
		// Antigravity / Cursor / Gemini
		"run_command": true, "read_file": true, "edit_file": true, "write_file": true,
		"write_to_file": true, "replace_file_content": true, "multi_replace_file_content": true,
		"list_dir": true, "find_by_name": true, "grep_search": true, "view_file": true,
		"view_file_outline": true, "command_status": true, "update_steps": true,
		"manage_task": true, "manage_subagents": true, "invoke_subagent": true,
		"define_subagent": true, "search_web": true, "call_mcp_tool": true,
		"list_resources": true, "read_resource": true,
	}
)

// isPureToolCall detects assistant rows emitted when the model ran a tool
// without outputting user-facing prose. Older rows use leading whitespace + tool name + args;
// current rows put each call on its own line (often after an empty first line) with no indent.
func isPureToolCall(raw string) bool {
	if raw == "" {
		return false
	}
	if raw[0] == ' ' || raw[0] == '\t' {
		tok, _ := splitToolToken(strings.TrimLeft(raw, " \t"))
		if isToolName(tok) {
			return true
		}
	}
	stripped, found := stripEmbeddedToolCalls(raw)
	return found && strings.TrimSpace(stripped) == ""
}

func splitToolToken(s string) (tok, rest string) {
	tok = s
	if idx := strings.IndexAny(s, " \t\r\n("); idx >= 0 {
		tok = s[:idx]
		rest = strings.TrimSpace(s[idx:])
	}
	return tok, rest
}

func isToolName(tok string) bool {
	return tok != "" && (pureToolNames[tok] ||
		strings.HasPrefix(tok, "mcp__") ||
		strings.HasPrefix(tok, "mcp_") ||
		strings.HasPrefix(tok, "default_api:"))
}

var (
	// CLI names that are not English words, so "Bash <name> ..." is always a command.
	shellCommands = map[string]bool{
		"cd": true, "ls": true, "sed": true, "rg": true, "grep": true, "git": true, "gofmt": true,
		"npm": true, "npx": true, "pnpm": true, "yarn": true, "bun": true, "deno": true, "node": true,
		"nodejs": true, "python": true, "python3": true, "py": true, "uv": true, "pip": true,
		"powershell": true, "powershell.exe": true, "pwsh": true, "curl": true, "wget": true,
		"mkdir": true, "rm": true, "cp": true, "mv": true, "wc": true, "awk": true, "jq": true,
		"sqlite3": true, "tar": true, "chmod": true, "gh": true, "docker": true, "ssh": true,
		"scp": true, "cargo": true, "tsc": true, "vitest": true, "xargs": true, "cmd": true,
		"cmd.exe": true, "taskkill": true, "tasklist": true, "netstat": true, "unzip": true,
		"cat": true, "echo": true, "export": true, "du": true, "df": true, "ps": true,
	}
	// CLI names that double as English words ("Bash test failed"); they only count when
	// the next token is an argument (flag, path, quote, number) or shell syntax follows.
	ambiguousShellCommands = map[string]bool{
		"go": true, "find": true, "head": true, "tail": true, "touch": true, "timeout": true,
		"test": true, "start": true, "sleep": true, "until": true, "for": true, "while": true,
		"if": true, "which": true, "where": true, "tree": true, "kill": true, "dir": true,
		"type": true, "set": true, "source": true, "sort": true, "diff": true, "env": true,
		"make": true, "file": true,
	}
	shellArgRe = lazyPattern(`^(?:-|["'./~$\[(]|[0-9]|[A-Za-z]:[\\/])|[/\\=*]`)
	// Subcommands after "go" are plain words, so accept the common ones explicitly.
	goSubcommands = map[string]bool{
		"build": true, "test": true, "vet": true, "run": true, "mod": true, "env": true,
		"install": true, "list": true, "version": true, "fmt": true, "get": true, "generate": true,
		"tool": true, "work": true, "clean": true, "doc": true,
	}
	// Shell syntax that natural prose almost never contains.
	shellSyntaxRe = lazyPattern(`;\s*(?:do|done|then|fi)\b|<<-?\s*['"]?[A-Za-z_]+['"]?|\s&&\s|\s\|\|\s|\s\|\s*[a-z]|2>&1|2>/dev/null|>\s*/dev/null|\$\(`)
	// A hyphenated lowercase CLI name such as ego-browser, cua-driver or lark-cli.
	cliNameRe   = lazyPattern(`^[a-z0-9][a-z0-9._]*-[a-z0-9._-]+$`)
	drivePathRe = lazyPattern(`^[A-Za-z]:[\\/]`)
	execJSRe    = lazyPattern(`^(?:// @exec:|await\s|const\s|let\s|var\s|for\s*\(|[A-Za-z_$][\w$.]*\(|\(|\[)`)
	envAssignRe = lazyPattern(`^[A-Za-z_][A-Za-z0-9_]*=`)
	// Compound identifiers (ToolSearch, TodoWrite, run_command) never open an English sentence.
	compoundToolRe = lazyPattern(`^[A-Za-z][a-z0-9]*(?:_[A-Za-z0-9-]+|[A-Z][a-z0-9]+)+$`)
	heredocRe      = lazyPattern(`<<-?\s*['"]?([A-Za-z_][A-Za-z0-9_]*)['"]?`)
)

func looksLikeShellCommand(rest string) bool {
	if rest == "" {
		return false
	}
	first, args := splitToolToken(rest)
	first = strings.Trim(first, `"'`)
	if lower := strings.ToLower(first); ambiguousShellCommands[lower] {
		next, _ := splitToolToken(args)
		if shellArgRe().MatchString(next) || (lower == "go" && goSubcommands[next]) {
			return true
		}
		return shellSyntaxRe().MatchString(rest)
	}
	switch {
	case shellCommands[strings.ToLower(first)],
		envAssignRe().MatchString(first),
		cliNameRe().MatchString(first),
		drivePathRe().MatchString(first),
		strings.HasPrefix(first, "./"), strings.HasPrefix(first, "../"),
		strings.HasPrefix(first, "/"), strings.HasPrefix(first, "~/"),
		strings.HasPrefix(first, "$"):
		return true
	}
	return shellSyntaxRe().MatchString(rest)
}

// looksLikePathArg accepts an absolute path (spaces allowed) or a single token that is
// clearly a path or glob, so prose such as "Read the AGENTS.md before editing" survives.
func looksLikePathArg(rest string) bool {
	if rest == "" {
		return false
	}
	if drivePathRe().MatchString(rest) || strings.HasPrefix(rest, `\\`) ||
		strings.HasPrefix(rest, "/") || strings.HasPrefix(rest, "~/") ||
		strings.HasPrefix(rest, "./") || strings.HasPrefix(rest, "../") {
		return true
	}
	if strings.ContainsAny(rest, " \t") || containsCJK(rest) {
		return false
	}
	return strings.ContainsAny(rest, `/\*`)
}

// isToolCallLine reports whether a single unindented line is a tool-call row.
// Plain tool words are ambiguous with prose ("Bash script failed", "Read the docs"),
// so each tool family only matches when its arguments carry an unambiguous machine shape.
func isToolCallLine(line string) bool {
	tok, rest := splitToolToken(strings.TrimSpace(line))
	if !isToolName(tok) {
		return false
	}
	if strings.HasPrefix(tok, "mcp__") || strings.HasPrefix(tok, "default_api:") || strings.HasPrefix(rest, "{") {
		return true
	}
	switch tok {
	case "exec":
		return execJSRe().MatchString(rest)
	case "Bash", "shell", "shell_command", "exec_command", "Monitor":
		return looksLikeShellCommand(rest)
	case "Read", "Edit", "Write", "MultiEdit", "NotebookEdit", "Grep", "Glob", "LS":
		return looksLikePathArg(rest)
	case "apply_patch":
		return strings.HasPrefix(rest, "*** Begin Patch")
	}
	// Compound names carry a short English step title or query instead of JSON; a CJK
	// argument is more likely Chinese prose that mentions the tool, so it is kept.
	return compoundToolRe().MatchString(tok) && rest != "" && !containsCJK(rest)
}

// toolCallEnd returns the index just past the tool-call block that starts at lines[i],
// absorbing heredoc bodies and multi-line JSON payloads.
func toolCallEnd(lines []string, i int) int {
	line := lines[i]
	if m := heredocRe().FindStringSubmatch(line); m != nil {
		for j := i + 1; j < len(lines); j++ {
			if strings.TrimSpace(lines[j]) == m[1] {
				return j + 1
			}
		}
		return i + 1
	}
	_, rest := splitToolToken(strings.TrimSpace(line))
	if !strings.HasPrefix(rest, "{") {
		return i + 1
	}
	depth := jsonDepth(rest, 0)
	for j := i + 1; depth > 0 && j < len(lines); j++ {
		depth = jsonDepth(lines[j], depth)
		if depth <= 0 {
			return j + 1
		}
	}
	return i + 1
}

// jsonDepth tracks brace depth outside JSON string literals.
func jsonDepth(s string, depth int) int {
	inStr, esc := false, false
	for _, r := range s {
		switch {
		case esc:
			esc = false
		case inStr && r == '\\':
			esc = true
		case r == '"':
			inStr = !inStr
		case !inStr && (r == '{' || r == '['):
			depth++
		case !inStr && (r == '}' || r == ']'):
			depth--
		}
	}
	return depth
}

// stripEmbeddedToolCalls removes tool-call rows that follow assistant prose on
// their own lines, keeping the prose. Fenced code blocks are left for fencedBlockRe.
func stripEmbeddedToolCalls(text string) (string, bool) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	kept := make([]string, 0, len(lines))
	inFence, found := false, false
	for i := 0; i < len(lines); {
		line := lines[i]
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inFence = !inFence
		} else if !inFence && line != "" && line[0] != ' ' && line[0] != '\t' && isToolCallLine(line) {
			found = true
			i = toolCallEnd(lines, i)
			continue
		}
		kept = append(kept, line)
		i++
	}
	if !found {
		return text, false
	}
	return strings.Join(kept, "\n"), true
}

func containsCJK(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// PrepareForConsolidation strips injected blocks, redacts secrets, drops host XML system frames,
// pure tool-call assistant shells, attachment-only placeholders, folds bulky code blocks,
// and drops tool/system outputs or pure filler chatter,
// WITHOUT discarding short substantive interjections so adjacent user messages can be merged first.
// Returns ("", false) when the message is pure noise and should be skipped completely.
func PrepareForConsolidation(role, text string) (string, bool) {
	r := strings.ToLower(strings.TrimSpace(role))
	if r == "tool" || r == "system" || r == "developer" || r == "function" {
		return "", false
	}

	sanitized := redact.Sanitize(text)
	if r == "assistant" {
		if isPureToolCall(sanitized) {
			return "", false
		}
		sanitized, _ = stripEmbeddedToolCalls(sanitized)
	}

	clean := strings.TrimSpace(sanitized)
	if clean == "" {
		return "", false
	}
	for _, re := range stripHostBlockRes() {
		clean = re.ReplaceAllString(clean, "")
	}
	clean = stripAttachmentPlaceholderRe().ReplaceAllString(clean, " ")
	clean = strings.TrimSpace(clean)
	if clean == "" {
		return "", false
	}
	if r == "user" && hostprompt.AppGenerated(clean) {
		return "", false
	}
	if xmlWrapperStart().MatchString(clean) || strings.HasPrefix(clean, "The following is a <SYSTEM_MESSAGE>") {
		return "", false
	}

	// Fold long fenced code blocks so consolidation models see intent/decisions instead of raw code dumps.
	clean = fencedBlockRe().ReplaceAllStringFunc(clean, func(block string) string {
		lines := strings.Count(block, "\n")
		if lines > 6 || len([]rune(block)) > 300 {
			return "[code block omitted]"
		}
		return block
	})

	clean = collapseWhitespace(clean)
	if clean == "" || chatterOnlyRe().MatchString(clean) || shortChoiceReplyRe().MatchString(clean) {
		return "", false
	}
	return clean, true
}

// FinalizeForConsolidation enforces the minimum signal length and maximum rune cap
// after consecutive user messages have been merged.
// Substantive CJK directives (e.g. "说中文", "别删表", "你只给方案") carry full meaning in >=3 runes,
// whereas ASCII-only fragments require >=8 runes to avoid noisy stubs.
func FinalizeForConsolidation(clean string) (string, bool) {
	return finalizeTurn("", clean)
}

func finalizeTurn(role, clean string) (string, bool) {
	clean = collapseWhitespace(clean)
	if clean == "" || chatterOnlyRe().MatchString(clean) || shortChoiceReplyRe().MatchString(clean) {
		return "", false
	}
	runes := []rune(clean)
	minRunes := defaultMinCleanRunes
	if containsCJK(clean) {
		minRunes = defaultMinCJKCleanRunes
	}
	if len(runes) < minRunes {
		return "", false
	}
	if len(runes) > defaultMaxCleanRunes {
		if role == "user" {
			// A final correction can follow a long paste or be merged into it.
			const head = defaultMaxCleanRunes * 2 / 3
			clean = string(runes[:head]) + "…" + string(runes[len(runes)-(defaultMaxCleanRunes-head-1):])
		} else {
			clean = string(runes[:defaultMaxCleanRunes]) + "…"
		}
	}
	return clean, true
}

// CleanForConsolidation strips injected blocks, redacts secrets, drops host XML system frames,
// folds bulky code blocks, and drops tool/system outputs, low-signal filler chatter, or short fragments.
// Returns ("", false) when the message should be skipped completely.
func CleanForConsolidation(role, text string) (string, bool) {
	clean, ok := PrepareForConsolidation(role, text)
	if !ok {
		return "", false
	}
	return finalizeTurn(role, clean)
}

func collapseWhitespace(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	var kept []string
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" {
			continue
		}
		kept = append(kept, t)
	}
	return strings.Join(kept, "\n")
}
