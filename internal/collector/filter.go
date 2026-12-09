package collector

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/Zker67/pro-memory/internal/redact"
)

const (
	defaultMaxCleanRunes    = 1500
	defaultMinCleanRunes    = 8
	defaultMinCJKCleanRunes = 3
)

var (
	fencedBlockRe      = regexp.MustCompile("(?s)```[a-zA-Z0-9_+-]*\\n.*?```")
	xmlWrapperStart    = regexp.MustCompile(`(?i)^\s*<(?:system_message|environment_context|user_instructions|instructions|turn_aborted|local-command-caveat|local-command-stdout|command-name|command-message|system-reminder|additional_metadata|user_settings_change|ide_opened_file|ide_selection|task-notification|conversation_history|codeg-now|skill)\b`)
	chatterOnlyRe      = regexp.MustCompile(`^(?i)(?:(?:ok|okay|yes|no|yep|nope|sure|thanks|thank you|thx|lgtm|done|continue|go on|go ahead|proceed|looks good|try again|nice|great|cool|good|got it|sounds good|hello|hi|好的|好了|好|行|可以|收到|继续|继续吧|继续执行|接着做|往下走|谢谢|感谢|明白|了解|知道了|没问题|ok的|可以的|嗯|哦|现在呢|然后呢|过了|改吧|做吧|开始吧|再试一次|重试一下|你好|您好|你都做好吧|你继续看着)[!！。.,，?？~～\s]*){1,3}$`)
	shortChoiceReplyRe = regexp.MustCompile(`^(?i)(?:(?:好的|可以|行|ok|okay|嗯)[,，、\s]*)?(?:(?:按|选|照)(?:第?\s*[1-9一二三四五]\s*(?:种|个|条|项)|方案\s*[1-9a-dA-D一二三四五]|(?:你|您)(?:的)?(?:建议|方案|思路|说的)|这(?:个|套)?(?:方案|建议)?)|就这么|直接)(?:直接)?(?:动手|开始)?(?:改|做|来|办|干|执行|实施|推进|落地)?(?:吧|就行|就好|即可)?[!！。.,，?？~～\s]*$`)

	// Paired host/IDE wrapper blocks that may either stand alone (pure noise) or be prepended to a real user prompt.
	// Stripping the wrapper block preserves the user's actual prompt while dropping boilerplate-only messages.
	stripHostBlockRes = []*regexp.Regexp{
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

	// Attachment placeholders such as `[image]` or `[image: screenshot.png]` emitted by hosts.
	stripAttachmentPlaceholderRe = regexp.MustCompile(`(?i)\[(?:image|img|file|attachment|screenshot|audio|video)(?:\s*(?::[^\]]*|#?\d+))?\]`)

	// Known non-user-facing tool names that Wake concatenates into role='assistant' rows as
	// " <ToolName> <args/summary>" when the assistant invokes a tool without emitting prose.
	wakePureToolNames = map[string]bool{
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

// isWakePureToolCall detects assistant rows emitted by Wake when the model ran a tool
// without outputting user-facing prose (formatted as leading whitespace + tool name + args).
func isWakePureToolCall(raw string) bool {
	if raw == "" {
		return false
	}
	hasLeadSpace := raw[0] == ' ' || raw[0] == '\t'
	trimmed := strings.TrimLeft(raw, " \t")
	if trimmed == "" {
		return false
	}
	tok := trimmed
	rest := ""
	if idx := strings.IndexAny(trimmed, " \t\r\n("); idx >= 0 {
		tok = trimmed[:idx]
		rest = strings.TrimSpace(trimmed[idx:])
	}
	if tok == "" {
		return false
	}
	isKnownTool := wakePureToolNames[tok] ||
		strings.HasPrefix(tok, "mcp__") ||
		strings.HasPrefix(tok, "mcp_") ||
		strings.HasPrefix(tok, "default_api:")
	if !isKnownTool {
		return false
	}
	if hasLeadSpace {
		return true
	}
	// Without leading whitespace, only drop unambiguous machine-formatted tool calls
	// (JSON payload or Codex exec wrapper) so natural prose starting with "Agent ..." is preserved.
	if strings.HasPrefix(rest, "{") ||
		(tok == "exec" && (strings.HasPrefix(rest, "// @exec:") || strings.HasPrefix(rest, "text(await tools.") || strings.HasPrefix(rest, "await "))) ||
		strings.HasPrefix(tok, "mcp__") ||
		strings.HasPrefix(tok, "default_api:") {
		return true
	}
	return false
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
// Wake pure tool-call assistant shells, attachment-only placeholders, folds bulky code blocks,
// and drops tool/system outputs or pure filler chatter,
// WITHOUT discarding short substantive interjections so adjacent user messages can be merged first.
// Returns ("", false) when the message is pure noise and should be skipped completely.
func PrepareForConsolidation(role, text string) (string, bool) {
	r := strings.ToLower(strings.TrimSpace(role))
	if r == "tool" || r == "system" || r == "developer" || r == "function" {
		return "", false
	}

	sanitized := redact.Sanitize(text)
	if r == "assistant" && isWakePureToolCall(sanitized) {
		return "", false
	}

	clean := strings.TrimSpace(sanitized)
	if clean == "" {
		return "", false
	}
	for _, re := range stripHostBlockRes {
		clean = re.ReplaceAllString(clean, "")
	}
	clean = stripAttachmentPlaceholderRe.ReplaceAllString(clean, " ")
	clean = strings.TrimSpace(clean)
	if clean == "" {
		return "", false
	}
	if xmlWrapperStart.MatchString(clean) || strings.HasPrefix(clean, "The following is a <SYSTEM_MESSAGE>") {
		return "", false
	}

	// Fold long fenced code blocks so consolidation models see intent/decisions instead of raw code dumps.
	clean = fencedBlockRe.ReplaceAllStringFunc(clean, func(block string) string {
		lines := strings.Count(block, "\n")
		if lines > 6 || len([]rune(block)) > 300 {
			return "[code block omitted]"
		}
		return block
	})

	clean = collapseWhitespace(clean)
	if clean == "" || chatterOnlyRe.MatchString(clean) || shortChoiceReplyRe.MatchString(clean) {
		return "", false
	}
	return clean, true
}

// FinalizeForConsolidation enforces the minimum signal length and maximum rune cap
// after consecutive user messages have been merged.
// Substantive CJK directives (e.g. "说中文", "别删表", "你只给方案") carry full meaning in >=3 runes,
// whereas ASCII-only fragments require >=8 runes to avoid noisy stubs.
func FinalizeForConsolidation(clean string) (string, bool) {
	clean = collapseWhitespace(clean)
	if clean == "" || chatterOnlyRe.MatchString(clean) || shortChoiceReplyRe.MatchString(clean) {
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
		clean = string(runes[:defaultMaxCleanRunes]) + "…"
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
	return FinalizeForConsolidation(clean)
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
