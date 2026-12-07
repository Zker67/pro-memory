package collector

import (
	"regexp"
	"strings"

	"github.com/Zker67/pro-memory/internal/redact"
)

const (
	defaultMaxCleanRunes = 1500
	defaultMinCleanRunes = 8
)

var (
	fencedBlockRe   = regexp.MustCompile("(?s)```[a-zA-Z0-9_+-]*\\n.*?```")
	xmlWrapperStart = regexp.MustCompile(`(?i)^\s*<(?:system_message|environment_context|user_instructions|instructions|turn_aborted|local-command-caveat|command-name|command-message|system-reminder|additional_metadata|user_settings_change)\b`)
	chatterOnlyRe   = regexp.MustCompile(`^(?i)(?:(?:ok|okay|yes|no|yep|nope|sure|thanks|thank you|thx|lgtm|done|continue|go ahead|nice|great|cool|good|got it|sounds good|好的|好|行|可以|收到|继续|谢谢|感谢|明白|了解|知道了|没问题|ok的|可以的|嗯|哦)[!！。.,，~～\s]*){1,3}$`)
)

// CleanForConsolidation strips injected blocks, redacts secrets, drops host XML system frames,
// folds bulky code blocks, and drops tool/system outputs or low-signal filler chatter.
// Returns ("", false) when the message should be skipped completely.
func CleanForConsolidation(role, text string) (string, bool) {
	r := strings.ToLower(strings.TrimSpace(role))
	if r == "tool" || r == "system" || r == "developer" || r == "function" {
		return "", false
	}

	clean := strings.TrimSpace(redact.Sanitize(text))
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
	if chatterOnlyRe.MatchString(clean) {
		return "", false
	}

	runes := []rune(clean)
	if len(runes) < defaultMinCleanRunes {
		return "", false
	}
	if len(runes) > defaultMaxCleanRunes {
		clean = string(runes[:defaultMaxCleanRunes]) + "…"
	}
	return clean, true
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
