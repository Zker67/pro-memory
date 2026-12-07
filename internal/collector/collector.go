package collector

import (
	"github.com/Zker67/pro-memory/internal/project"
)

// Message is the source-agnostic normalized conversation turn consumed by the consolidator.
type Message struct {
	Source     string           `json:"source"`
	CursorID   int64            `json:"cursor_id"`
	SessionKey string           `json:"session_key"`
	AgentID    string           `json:"agent_id"`
	Project    project.Identity `json:"project"`
	Role       string           `json:"role"`
	Text       string           `json:"text"`
	Timestamp  int64            `json:"timestamp"`
}

// CollapseConsecutiveAssistant keeps only the final assistant message in each consecutive
// assistant streak per session, dropping intermediate tool-call narrations while preserving
// chronological turn order and all user messages.
func CollapseConsecutiveAssistant(msgs []Message) []Message {
	if len(msgs) <= 1 {
		return msgs
	}
	drop := make([]bool, len(msgs))
	lastAsst := make(map[string]int)

	for i, m := range msgs {
		key := m.SessionKey
		if key == "" {
			key = m.Project.Key + "|" + m.AgentID
		}
		if m.Role == "assistant" {
			if prev, exists := lastAsst[key]; exists {
				drop[prev] = true
			}
			lastAsst[key] = i
		} else {
			delete(lastAsst, key)
		}
	}

	out := make([]Message, 0, len(msgs))
	for i, m := range msgs {
		if !drop[i] {
			out = append(out, m)
		}
	}
	return out
}

// GroupByProject partitions messages strictly by project.Key so consolidation never mixes projects.
func GroupByProject(msgs []Message) map[string][]Message {
	out := make(map[string][]Message)
	for _, m := range msgs {
		key := m.Project.Key
		if key == "" {
			key = "global"
		}
		out[key] = append(out[key], m)
	}
	return out
}
