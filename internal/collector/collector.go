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
