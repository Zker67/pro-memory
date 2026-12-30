package store

import (
	"context"
	"database/sql"
	"strings"
)

type transcriptView uint8

const (
	fullConversation transcriptView = iota
	ownQuestions
	contextWindow
)

// The reader and both search paths must agree on which turns belong to
// the person in this session. Prefix is the fixed SQL alias of the message.
func ownQuestion(prefix string) string {
	return prefix + "role='user' AND " + prefix + "subagent=0 AND (" +
		prefix + "owner='' OR " + prefix + "owner=" + prefix + "session)"
}

func (m HistoryMessage) IsOwnQuestion(session string) bool {
	return m.Role == "user" && !m.Subagent && (m.Owner == "" || m.Owner == session)
}

// Transcript treats an anchor as the first visible message. A missing
// anchor cannot silently open a different conversation or a random page.
func (s *Store) Transcript(ctx context.Context, roots map[string]string, thread HistoryThread, query string, anchor int64, offset, limit int) (Transcript, error) {
	return s.transcript(ctx, roots, thread, query, anchor, offset, limit, 0, fullConversation)
}

// PromptTranscript filters the complete conversation before counting or paging.
// A child task's instructions and copies inherited from other sessions are not
// new questions from the person reading this thread.
func (s *Store) PromptTranscript(ctx context.Context, roots map[string]string, thread HistoryThread, query string, anchor int64, offset, limit int) (Transcript, error) {
	return s.transcript(ctx, roots, thread, query, anchor, offset, limit, 0, ownQuestions)
}

// TranscriptWindow reads a bounded neighborhood and its target in the
// same snapshot. Missing predecessors never become extra following turns.
func (s *Store) TranscriptWindow(ctx context.Context, roots map[string]string, thread HistoryThread, anchor int64, offset, limit, before int) (Transcript, error) {
	return s.transcript(ctx, roots, thread, "", anchor, offset, limit, before, contextWindow)
}

func (s *Store) transcript(ctx context.Context, roots map[string]string, thread HistoryThread, query string, anchor int64, offset, limit, before int, view transcriptView) (Transcript, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Transcript{}, err
	}
	defer tx.Rollback()
	return readTranscript(ctx, tx, roots, thread, query, anchor, offset, limit, before, view)
}

func readTranscript(ctx context.Context, tx *sql.Tx, roots map[string]string, thread HistoryThread, query string, anchor int64, offset, limit, before int, view transcriptView) (Transcript, error) {
	if thread.root == "" || roots[thread.Host] != thread.root || thread.Session == "" ||
		before < 0 || before >= historyLimit(limit) || before > 0 && anchor <= 0 {
		return Transcript{}, ErrHistoryUnavailable
	}
	match, args := historyMatch(strings.TrimSpace(query))
	matchArgs := len(args)
	where := "host=? AND root=? AND session=? AND " + historyVisible
	args = append(args, thread.Host, thread.root, thread.Session)
	selection, slots := historySelection(roots, thread.Host, thread.IncludeMirrors)
	where += selection
	args = append(args, slots...)
	if thread.projectFilter != "" {
		where += " AND " + historyProject + "=?"
		args = append(args, thread.projectFilter)
	}
	scope := where
	ancestry := "message_id,parent"
	if view == ownQuestions {
		where += " AND " + ownQuestion("")
		// Parents are resolved after returning to the full transcript. A
		// filtered list cannot infer adjacency and needs no ancestor map.
		ancestry = "'',''"
	}
	// Inspect only message IDs, ancestry and hit flags for navigation. Fetch bodies
	// separately for the requested page, even in very long conversations.
	rows, err := tx.QueryContext(ctx, "SELECT id,"+ancestry+","+match+">0 FROM native_messages WHERE "+where+" ORDER BY ts,id", args...)
	if err != nil {
		return Transcript{}, err
	}
	defer rows.Close()
	limit = historyLimit(limit)
	out := Transcript{Offset: max(0, offset)}
	selected := make([]any, 0, limit)
	ancestors := make(map[string]int64)
	var previous int64
	leading := make([]HistoryMessage, 0, before)
	for rows.Next() {
		var msg HistoryMessage
		var key string
		if err := rows.Scan(&msg.ID, &key, &msg.Parent, &msg.Match); err != nil {
			return Transcript{}, err
		}
		if anchor > 0 && msg.ID == anchor {
			out.Offset, anchor = out.Total-len(leading), 0
			limit -= before - len(leading)
			for _, prior := range leading {
				selected = append(selected, prior.ID)
				out.Messages = append(out.Messages, prior)
			}
		} else if anchor > 0 && before > 0 {
			if len(leading) == before {
				copy(leading, leading[1:])
				leading = leading[:before-1]
			}
			leading = append(leading, msg)
		}
		visible := anchor == 0 && out.Total >= out.Offset && len(selected) < limit
		if visible {
			if parent := ancestors[msg.Parent]; parent != previous {
				msg.ParentID = parent
			}
			selected = append(selected, msg.ID)
			out.Messages = append(out.Messages, msg)
		}
		if key != "" && len(selected) < limit {
			if _, duplicate := ancestors[key]; duplicate {
				ancestors[key] = 0 // Ambiguous across branches.
			} else {
				ancestors[key] = msg.ID
			}
		}
		previous = msg.ID
		if msg.Match {
			out.Hits++
			if anchor == 0 && out.Total >= out.Offset && !visible && out.AfterHit == 0 {
				out.AfterHit = msg.ID
			}
			switch {
			case anchor > 0 || out.Total < out.Offset:
				out.PrevHit = msg.ID
			case visible && out.HitIndex == 0:
				out.HitIndex = out.Hits
			case out.NextHit == 0:
				out.NextHit = msg.ID
			}
		}
		out.Total++
	}
	if err := rows.Err(); err != nil {
		return Transcript{}, err
	}
	if anchor != 0 {
		return Transcript{}, ErrHistoryUnavailable
	}
	if out.Total == 0 {
		// An authorized assistant-only thread is a valid empty view. A vanished
		// or newly hidden conversation still invalidates the selection.
		if view == ownQuestions {
			var visible bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM native_messages WHERE "+scope+")", args[matchArgs:]...).Scan(&visible); err != nil {
				return Transcript{}, err
			}
			if visible {
				return Transcript{}, nil
			}
		}
		return Transcript{}, ErrHistoryUnavailable
	}
	if len(selected) == 0 {
		out.Offset = out.Total
		return out, nil
	}
	bodyRows, err := tx.QueryContext(ctx, `SELECT ts,role,body,branch,status,owner,subagent FROM native_messages WHERE id IN (`+placeholders(len(selected))+`) ORDER BY ts,id`, selected...)
	if err != nil {
		return Transcript{}, err
	}
	defer bodyRows.Close()
	for i := 0; bodyRows.Next(); i++ {
		m := &out.Messages[i]
		if err := bodyRows.Scan(&m.TS, &m.Role, &m.Body, &m.Branch, &m.Status, &m.Owner, &m.Subagent); err != nil {
			return Transcript{}, err
		}
	}
	if err := bodyRows.Err(); err != nil {
		return Transcript{}, err
	}
	// An answer can span an entire reader page. Keep the ID of the previous
	// question in the same snapshot and scope, without fetching another body.
	// In-session searches use the selected hit, and context windows never
	// switch to the question list.
	first := out.Messages[0]
	if view == fullConversation && query == "" && out.Offset > 0 && !first.IsOwnQuestion(thread.Session) {
		prev := "SELECT coalesce((SELECT id FROM native_messages WHERE " + scope + " AND " + ownQuestion("") +
			" AND (ts,id)<(?,?) ORDER BY ts DESC,id DESC LIMIT 1),0)"
		if err := tx.QueryRowContext(ctx, prev, append(args[matchArgs:], first.TS, first.ID)...).Scan(&out.PreviousPrompt); err != nil {
			return Transcript{}, err
		}
	}
	return out, nil
}
