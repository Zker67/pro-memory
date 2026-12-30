package store

import (
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/Zker67/pro-memory/internal/nativeclaim"
)

// NativeJobChanged is shared by the worker's preflight and request-time gate.
func (s *Store) NativeJobChanged(group []nativeclaim.Row) (bool, error) {
	if len(group) == 0 {
		return false, nil
	}
	changed, err := s.changedNativeJobs([][]nativeclaim.Row{group})
	return changed[0], err
}

// Check every visible job in one read snapshot. Fetch bodies only for rows
// whose version changed. A timestamp or source label alone must not pause an
// otherwise unchanged job. No part of a hidden batch is returned to the UI.
func (s *Store) changedNativeJobs(groups [][]nativeclaim.Row) (map[int]bool, error) {
	changed := map[int]bool{}
	type reference [4]int64
	var refs []reference
	for i, group := range groups {
		for j, row := range group {
			version := row.Revision
			// Legacy Alma jobs lack a version. Always check the original row.
			if version == 0 && row.Digest != "" {
				version = -1
			}
			refs = append(refs, reference{int64(i), int64(j), row.ID, version})
		}
	}
	if len(refs) == 0 {
		return changed, nil
	}
	raw, err := json.Marshal(refs)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`WITH refs AS (
  SELECT value->>0 batch, value->>1 pos, value->>2 row_id, value->>3 version FROM json_each(?)
 ), invalid AS (
  SELECT r.batch,r.pos,m.id, m.status='withdrawn' OR m.id IN (`+hiddenNativeRows+`) AS hidden
  FROM refs r LEFT JOIN native_messages m ON m.id=r.row_id
  WHERE hidden OR (r.version<>0 AND (m.id IS NULL OR m.revision<>r.version))
 )
 SELECT i.batch,i.pos,m.id,m.host,m.root,m.session,m.cwd,m.role,m.body,m.subagent,m.files
 FROM invalid i LEFT JOIN native_messages m ON m.id=i.id AND NOT i.hidden`, string(raw))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var i, j int
		var id sql.NullInt64
		var host, root, session, cwd, role, body, encoded sql.NullString
		var subagent sql.NullBool
		if err := rows.Scan(&i, &j, &id, &host, &root, &session, &cwd, &role, &body, &subagent, &encoded); err != nil {
			return nil, err
		}
		if !id.Valid {
			changed[i] = true
			continue
		}
		saved := groups[i][j]
		var files []string
		if err := json.Unmarshal([]byte(encoded.String), &files); err != nil {
			return nil, err
		}
		text := body.String
		if saved.Revision == 0 {
			text = strings.TrimSpace(text)
		}
		if nativeclaim.Material(host.String, root.String, session.String, cwd.String, role.String, text, subagent.Bool, files) != saved.Digest {
			changed[i] = true
		}
	}
	return changed, rows.Err()
}
