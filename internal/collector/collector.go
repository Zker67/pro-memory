package collector

import (
	"slices"
	"strings"

	"github.com/Zker67/pro-memory/internal/nativeclaim"
	"github.com/Zker67/pro-memory/internal/project"
)

// Message is the source-agnostic normalized conversation turn consumed by the consolidator.
type Message struct {
	OriginRoot    string            `json:"origin_root,omitempty"`
	Source        string            `json:"source"`
	CursorID      int64             `json:"cursor_id"`
	NativeRows    []nativeclaim.Row `json:"native_rows,omitempty"`
	SessionKey    string            `json:"session_key"`
	AgentID       string            `json:"agent_id"`
	Project       project.Identity  `json:"project"`
	Role          string            `json:"role"`
	Text          string            `json:"text"`
	Timestamp     int64             `json:"timestamp"`
	ModifiedFiles []string          `json:"modified_files,omitempty"`
}

// CursorID remains the display cursor. It cannot stand in for every turn
// that contributed text or file paths to a combined message.
func sourceRows(m Message) []nativeclaim.Row {
	if m.Source == "native" && len(m.NativeRows) == 0 && m.CursorID > 0 {
		return []nativeclaim.Row{{ID: m.CursorID}}
	}
	return m.NativeRows
}

// Native session IDs are local to a client instance. A reused ID must not
// merge turns or carry modified paths across projects or authorized roots.
type sessionTrack struct {
	host, root, session, project string
}

func messageSessionTrack(m Message) sessionTrack {
	return sessionTrack{m.AgentID, m.OriginRoot, m.SessionKey, m.Project.Key}
}

// MergeConsecutiveUser merges adjacent user messages within the same session and project
// (without crossing an assistant turn) so short multi-part interjections keep their combined context
// before minimum-length filtering runs.
func MergeConsecutiveUser(msgs []Message) []Message {
	if len(msgs) <= 1 {
		return msgs
	}
	out := make([]Message, 0, len(msgs))
	lastUserIdx := make(map[sessionTrack]int)

	for _, m := range msgs {
		track := messageSessionTrack(m)
		if m.Role == "user" {
			if idx, exists := lastUserIdx[track]; exists {
				// Identity deduplication runs before batching. Separate native
				// messages may intentionally contain exactly the same words.
				out[idx].Text = strings.TrimSpace(out[idx].Text + "\n" + m.Text)
				out[idx].ModifiedFiles = mergeUniqueStrings(out[idx].ModifiedFiles, m.ModifiedFiles)
				out[idx].NativeRows = append(sourceRows(out[idx]), sourceRows(m)...)
				if m.CursorID > out[idx].CursorID {
					out[idx].CursorID = m.CursorID
				}
				if m.Timestamp > out[idx].Timestamp {
					out[idx].Timestamp = m.Timestamp
				}
				continue
			}
			lastUserIdx[track] = len(out)
			m.NativeRows = slices.Clip(m.NativeRows)
			out = append(out, m)
		} else {
			delete(lastUserIdx, track)
			out = append(out, m)
		}
	}
	return out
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
		fin, ok := finalizeTurn(m.Role, m.Text)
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

// CollapseConsecutiveAssistant keeps only the final assistant message in each consecutive
// assistant streak per session, dropping intermediate tool-call narrations while preserving
// chronological turn order and all user messages.
func CollapseConsecutiveAssistant(msgs []Message) []Message {
	if len(msgs) <= 1 {
		return msgs
	}
	drop := make([]bool, len(msgs))
	lastAsst := make(map[sessionTrack]int)
	carriedFiles := make(map[int][]string)
	carriedRows := make(map[int][]nativeclaim.Row)

	for i, m := range msgs {
		key := messageSessionTrack(m)
		if m.Role == "assistant" {
			if prev, exists := lastAsst[key]; exists {
				drop[prev] = true
				carriedRows[i] = carriedRows[prev]
				if len(msgs[prev].ModifiedFiles) > 0 {
					carriedRows[i] = append(carriedRows[i], sourceRows(msgs[prev])...)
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
				m.NativeRows = append(carriedRows[i], sourceRows(m)...)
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
