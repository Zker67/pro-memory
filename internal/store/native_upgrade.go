package store

import (
	"context"
	"encoding/json"
	"strings"
)

// PrepareCodexUpgrade is run once per existing grant. Exact single
// recommendation envelopes require no source replay. Hide those at every
// origin, preserving any completed delivery. Mixed messages must be parsed
// from their original block boundaries, never edited as flattened text.
func (s *Store) PrepareCodexUpgrade(ctx context.Context, root string, needsReplay func(string) bool) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT m.id,m.revision,m.body,o.file_key
 FROM native_messages m JOIN native_origins o ON o.message_row=m.id
 WHERE m.host='codex' AND m.root=? AND m.role='user' AND o.hidden=0`, root)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files := map[string]bool{}
	var retired [][2]int64
	for rows.Next() {
		var id, revision int64
		var body, file string
		if err := rows.Scan(&id, &revision, &body, &file); err != nil {
			return nil, err
		}
		if strings.HasPrefix(body, "<recommended_plugins>") && strings.HasSuffix(body, "</recommended_plugins>") && strings.Count(body, "</recommended_plugins>") == 1 {
			retired = append(retired, [2]int64{id, revision})
		} else if !files[file] && needsReplay(body) {
			files[file] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(retired) == 0 {
		return files, nil
	}
	encoded, err := json.Marshal(retired)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	const ids = `SELECT m.id FROM json_each(?) j JOIN native_messages m ON m.id=json_extract(j.value,'$[0]') AND m.revision=json_extract(j.value,'$[1]') WHERE m.host='codex' AND m.root=? AND m.role='user'`
	if _, err = tx.ExecContext(ctx, `UPDATE native_origins SET hidden=1 WHERE message_row IN (`+ids+`)`, string(encoded), root); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE native_messages SET status='withdrawn',revision=revision+1 WHERE id IN (`+ids+`) AND status IN ('pending','unassigned')`, string(encoded), root); err != nil {
		return nil, err
	}
	return files, tx.Commit()
}

func (s *Store) ClearProjectPlaceholder(ctx context.Context, host, root string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE history_metadata SET title='' WHERE host=? AND root=? AND title='Local session (from a project)' COLLATE NOCASE`, host, root)
	return err
}

// Only re-read transcripts affected by the old desktop heading. The
// original parser reconstructs the message ID and the visible block(s).
func (s *Store) CodexRequestFiles(ctx context.Context, root string) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT o.file_key
 FROM native_origins o JOIN native_messages m ON m.id=o.message_row
 WHERE o.hidden=1 AND m.host='codex' AND m.root=? AND m.role='user'
 AND instr(m.body,'# My request:')>0`, root)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files := map[string]bool{}
	for rows.Next() {
		var file string
		if err := rows.Scan(&file); err != nil {
			return nil, err
		}
		files[file] = true
	}
	return files, rows.Err()
}
