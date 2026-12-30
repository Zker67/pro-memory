package store

import "context"

// HistorySource identifies a visible origin of the selected session. Paths
// are still relative, so the caller can check the live directory and links.
type HistorySource struct {
	RelativePath, Stamp, Project      string
	Incomplete, ChildOnly, Restricted bool
}

// HistorySources uses the same selection as Transcript. An origin can be
// retired while another copy of that message is still live. Never offer the
// retired file or a complete transcript outside a narrowed project view.
func (s *Store) HistorySources(ctx context.Context, roots map[string]string, t HistoryThread) ([]HistorySource, error) {
	if t.root == "" || roots[t.Host] != t.root || t.Session == "" {
		return nil, ErrHistoryUnavailable
	}
	selection, slots := historySelection(roots, t.Host, t.IncludeMirrors)
	args := append([]any{t.projectFilter, t.projectFilter, t.Host, t.root, t.Session}, slots...)
	rows, err := s.db.QueryContext(ctx, `WITH visible AS (
 SELECT id,ts,subagent,`+historyProject+` AS project,(?='' OR `+historyProject+`=?) AS selected FROM native_messages
 WHERE host=? AND root=? AND session=? AND `+historyVisible+selection+`
)
SELECT coalesce(f.relative_path,''),coalesce(f.stamp,''),coalesce(f.failed OR f.stamp='partial',0) AS fault,
 min(m.subagent) AS child,EXISTS(SELECT 1 FROM visible WHERE NOT selected),
 (SELECT CASE WHEN min(project)=max(project) THEN min(project) ELSE '' END FROM visible)
 FROM visible m LEFT JOIN native_origins o ON o.message_row=m.id AND o.hidden=0
 LEFT JOIN native_files f ON f.file_key=o.file_key
 WHERE m.selected GROUP BY f.file_key
 ORDER BY fault ASC,child ASC,max(m.ts) DESC,max(m.id) DESC,f.file_key LIMIT 8`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sources []HistorySource
	for rows.Next() {
		var source HistorySource
		if err := rows.Scan(&source.RelativePath, &source.Stamp, &source.Incomplete, &source.ChildOnly, &source.Restricted, &source.Project); err != nil {
			return nil, err
		}
		if source.Restricted {
			return []HistorySource{{Restricted: true}}, nil
		}
		sources = append(sources, source)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(sources) == 0 {
		return nil, ErrHistoryUnavailable
	}
	return sources, nil
}
