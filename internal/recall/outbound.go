package recall

import (
	"errors"
	"unicode"

	"github.com/Zker67/pro-memory/internal/redact"
)

// errOutboundOnlySecrets signals that a prompt carried nothing but secrets, so no external
// decision-model request is made (callers fall back to local recall or skip routing).
var errOutboundOnlySecrets = errors.New("prompt contained only secrets; skipped external decision model")

// outboundQuery strips high-confidence secrets (as spaces, never "[REDACTED]") from text that is about
// to be sent to the external decision model. maxRunes <= 0 keeps the full (scan-window bounded) text.
func outboundQuery(raw string, maxRunes int) (string, error) {
	cleaned, redacted := redact.StripSecretsForQuery(raw, maxRunes)
	if cleaned == "" || (redacted && meaningfulRunes(cleaned) < 2) {
		return "", errOutboundOnlySecrets
	}
	return cleaned, nil
}

func meaningfulRunes(s string) int {
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			n++
		}
	}
	return n
}
