package collector

import (
	"strings"

	"github.com/Zker67/pro-memory/internal/project"
)

// Message is the source-agnostic normalized conversation turn consumed by the consolidator.
type Message struct {
	Source        string           `json:"source"`
	CursorID      int64            `json:"cursor_id"`
	SessionKey    string           `json:"session_key"`
	AgentID       string           `json:"agent_id"`
	Project       project.Identity `json:"project"`
	Role          string           `json:"role"`
	Text          string           `json:"text"`
	Timestamp     int64            `json:"timestamp"`
	ModifiedFiles []string         `json:"modified_files,omitempty"`
}

func messageSessionTrack(m Message) string {
	if strings.TrimSpace(m.SessionKey) != "" {
		return m.SessionKey
	}
	return m.Project.Key + "|" + m.AgentID
}

// MergeConsecutiveUser merges adjacent user messages within the same session and project
// (without crossing an assistant turn) so short multi-part interjections keep their combined context
// before minimum-length filtering runs.
func MergeConsecutiveUser(msgs []Message) []Message {
	if len(msgs) <= 1 {
		return msgs
	}
	out := make([]Message, 0, len(msgs))
	lastUserIdx := make(map[string]int)

	for _, m := range msgs {
		track := messageSessionTrack(m)
		if m.Role == "user" {
			if idx, exists := lastUserIdx[track]; exists && out[idx].Project.Key == m.Project.Key {
				merged := appendUniqueParagraph(out[idx].Text, m.Text)
				out[idx].Text = merged
				out[idx].ModifiedFiles = mergeUniqueStrings(out[idx].ModifiedFiles, m.ModifiedFiles)
				if m.CursorID > out[idx].CursorID {
					out[idx].CursorID = m.CursorID
				}
				if m.Timestamp > out[idx].Timestamp {
					out[idx].Timestamp = m.Timestamp
				}
				continue
			}
			lastUserIdx[track] = len(out)
			out = append(out, m)
		} else {
			delete(lastUserIdx, track)
			out = append(out, m)
		}
	}
	return out
}

func appendUniqueParagraph(existing, incoming string) string {
	existing = strings.TrimSpace(existing)
	incoming = strings.TrimSpace(incoming)
	if incoming == "" {
		return existing
	}
	if existing == "" {
		return incoming
	}
	if existing == incoming {
		return existing
	}
	// Avoid duplicating identical retry/dual-source lines already present in the merged burst.
	for _, line := range strings.Split(existing, "\n") {
		if strings.TrimSpace(line) == incoming {
			return existing
		}
	}
	return existing + "\n" + incoming
}

// FinalizeMessages merges consecutive user messages per session and then applies the minimum
// signal length and maximum rune cap to every message.
func FinalizeMessages(msgs []Message) []Message {
	if len(msgs) == 0 {
		return nil
	}
	merged := MergeConsecutiveUser(msgs)
	out := make([]Message, 0, len(merged))
	for _, m := range merged {
		fin, ok := FinalizeForConsolidation(m.Text)
		if !ok {
			continue
		}
		m.Text = fin
		out = append(out, m)
	}
	return out
}

// NormalizeMessages runs the full consolidation pre-processing pipeline in order:
// merge consecutive user bursts -> apply length bounds -> optionally collapse consecutive assistant narrations.
func NormalizeMessages(msgs []Message, finalAssistantOnly bool) []Message {
	out := FinalizeMessages(msgs)
	if finalAssistantOnly && len(out) > 1 {
		out = CollapseConsecutiveAssistant(out)
	}
	return out
}

// DeduplicateCrossSource drops hook-queue user messages whose normalized text is already covered
// by a Wake user message in the same project, preventing auto mode from sending duplicate user turns.
func DeduplicateCrossSource(msgs []Message) []Message {
	if len(msgs) <= 1 {
		return msgs
	}
	wakeSeen := make(map[string]map[string]bool)
	hasWake := false
	for _, m := range msgs {
		if m.Source != WakeSourceName || m.Role != "user" {
			continue
		}
		hasWake = true
		pKey := m.Project.Key
		if wakeSeen[pKey] == nil {
			wakeSeen[pKey] = make(map[string]bool)
		}
		norm := collapseWhitespace(m.Text)
		if norm != "" {
			wakeSeen[pKey][norm] = true
			for _, ln := range strings.Split(norm, "\n") {
				if t := strings.TrimSpace(ln); t != "" {
					wakeSeen[pKey][t] = true
				}
			}
		}
	}
	if !hasWake {
		return msgs
	}
	out := make([]Message, 0, len(msgs))
	for _, m := range msgs {
		if m.Source == HookQueueSourceName && m.Role == "user" {
			if seen := wakeSeen[m.Project.Key]; seen != nil {
				norm := collapseWhitespace(m.Text)
				if norm == "" || seen[norm] {
					continue
				}
				// Also skip if every line of a merged hook-queue burst already exists in Wake for this project.
				allCovered := true
				for _, ln := range strings.Split(norm, "\n") {
					t := strings.TrimSpace(ln)
					if t != "" && !seen[t] {
						allCovered = false
						break
					}
				}
				if allCovered {
					continue
				}
			}
		}
		out = append(out, m)
	}
	return out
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
	carriedFiles := make(map[int][]string)

	for i, m := range msgs {
		key := messageSessionTrack(m)
		if m.Role == "assistant" {
			if prev, exists := lastAsst[key]; exists {
				drop[prev] = true
				if len(msgs[prev].ModifiedFiles) > 0 {
					carriedFiles[i] = mergeUniqueStrings(carriedFiles[i], msgs[prev].ModifiedFiles)
				}
				if len(carriedFiles[prev]) > 0 {
					carriedFiles[i] = mergeUniqueStrings(carriedFiles[i], carriedFiles[prev])
				}
			}
			lastAsst[key] = i
		} else {
			delete(lastAsst, key)
		}
	}

	out := make([]Message, 0, len(msgs))
	// Preserve any modified-file metadata attached to dropped intermediate assistant messages.
	for i, m := range msgs {
		if !drop[i] {
			if len(carriedFiles[i]) > 0 {
				m.ModifiedFiles = mergeUniqueStrings(carriedFiles[i], m.ModifiedFiles)
			}
			out = append(out, m)
		}
	}
	return out
}

func mergeUniqueStrings(a, b []string) []string {
	if len(b) == 0 {
		return a
	}
	seen := make(map[string]bool, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, s := range a {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, s := range b {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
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
