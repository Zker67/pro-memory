package llm

import (
	"strings"
	"unicode/utf8"

	"github.com/Zker67/pro-memory/internal/collector"
)

const transcriptBudget = 16000

// Only the model's incremental input is bounded here. Keep the original
// evidence for ownership, routing, safety checks, retries and history.
// Avoid re-parsing role labels inside arbitrary pasted text.
func promptTranscript(raw string, turns []collector.Message) string {
	text, _ := transcriptWindow(raw, turns)
	return text
}

// The second return value is the same window the model sees. Do not cite
// omitted turns or treat the hidden middle of a long turn as an exact quote.
func transcriptWindow(raw string, turns []collector.Message) (string, []collector.Message) {
	if len(turns) == 0 || len(raw) <= transcriptBudget || utf8.RuneCountInString(raw) <= transcriptBudget {
		return raw, turns
	}
	type entry struct {
		label string
		text  []rune
		keep  int
		user  bool
	}
	const omission = "…\n"
	left := transcriptBudget - utf8.RuneCountInString(omission)
	var selected []entry
	// Give each recent turn a minimum before expanding longer turns. An
	// oversized assistant log must not displace the user's final instruction.
	for i := len(turns) - 1; i >= 0; i-- {
		m := turns[i]
		e := entry{label: "[" + m.AgentID + "/" + m.Role + "] ", text: []rune(m.Text), user: m.Role == "user"}
		floor := 64
		if e.user {
			floor = 160
		}
		e.keep = min(floor, len(e.text))
		cost := utf8.RuneCountInString(e.label) + e.keep + 1
		if cost > left {
			break
		}
		selected = append(selected, e)
		left -= cost
	}
	for _, user := range []bool{true, false} {
		for i := range selected {
			e := &selected[i]
			if e.user != user {
				continue
			}
			extra := min(left, len(e.text)-e.keep)
			e.keep += extra
			left -= extra
			if left == 0 {
				break
			}
		}
	}
	view := append([]collector.Message(nil), turns[len(turns)-len(selected):]...)
	var b strings.Builder
	if len(selected) < len(turns) {
		b.WriteString(omission)
	}
	for i := len(selected) - 1; i >= 0; i-- {
		e := selected[i]
		b.WriteString(e.label)
		m := &view[len(view)-1-i]
		if e.keep < len(e.text) {
			head := e.keep / 2
			m.Text = string(e.text[:head]) + "…" + string(e.text[len(e.text)-(e.keep-head-1):])
		}
		b.WriteString(m.Text)
		b.WriteByte('\n')
	}
	return b.String(), view
}
