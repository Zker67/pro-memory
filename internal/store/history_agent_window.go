package store

import (
	"context"
	"database/sql"
)

// AgentWindow binds the page title to the same snapshot as the authorized
// turns. A previous lookup can predate a withdrawal or a new project split.
func (s *Store) AgentWindow(ctx context.Context, roots map[string]string, t HistoryThread, anchor int64, offset, limit, before int, promptsOnly bool) (Transcript, string, error) {
	if !isAgentProjection(roots, t) {
		return Transcript{}, "", ErrHistoryUnavailable
	}
	view := contextWindow
	if promptsOnly {
		view = ownQuestions
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Transcript{}, "", err
	}
	defer tx.Rollback()
	page, err := readTranscript(ctx, tx, roots, t, "", anchor, offset, limit, before, view)
	if err != nil {
		return Transcript{}, "", err
	}
	// A native title describes the entire session. Only reuse it if every
	// visible turn still belongs to the selected directory.
	err = tx.QueryRowContext(ctx, `SELECT coalesce((SELECT title FROM history_metadata m
 WHERE m.host=? AND m.root=? AND m.session=? AND m.title<>'' AND NOT EXISTS (
 SELECT 1 FROM native_messages WHERE host=m.host AND root=m.root AND session=m.session
 AND `+historyVisible+` AND `+historyProject+`<>?)), '')`, t.Host, t.root, t.Session, t.projectFilter).Scan(&t.Title)
	if err != nil {
		return Transcript{}, "", err
	}
	if t.Title == "" && page.Total > 0 {
		rows := []historySummary{{HistoryThread: t}}
		if err := fillHistoryTitles(ctx, tx, rows, HistoryRequest{PromptsOnly: promptsOnly}); err != nil {
			return Transcript{}, "", err
		}
		t.Title = rows[0].Title
	}
	return page, t.Title, nil
}
