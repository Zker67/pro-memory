// Package hostprompt recognizes provenance declared in host-generated prompts.
// It does not inspect the user's intent or contact a model.
package hostprompt

import "strings"

// AppGenerated matches the two-part authorship declaration used by Codex
// composer requests. The rest of the instructions and schema can change.
// Only match at the start. A quoted example in a real question is user input.
func AppGenerated(text string) bool {
	text = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), "\ufeff"))
	if len(text) < 4 || !strings.EqualFold(text[:4], "this") {
		return false
	}
	// Bound work even for a long paste. Normalize spacing in the header only.
	header := strings.ToLower(strings.Join(strings.Fields(text[:min(len(text), 384)]), " "))
	const prefix = "this is an app-generated request "
	if !strings.HasPrefix(header, prefix) {
		return false
	}
	_, rest, ok := strings.Cut(header, ". ")
	return ok && strings.HasPrefix(rest, "the user did not write this message.")
}
