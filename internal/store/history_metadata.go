package store

import (
	"context"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/redact"
)

// SessionMetadata contains only optional client-reported display fields.
// An absent value must not erase information from an earlier log segment.
type SessionMetadata struct {
	Session, Title, Model, GitBranch, Source string
	ParentSession, Relation                  string
	Tokens                                   int64
}

// FilterHistoryMetadata removes blocked sessions from one scanner batch in
// place. A title-only index change may arrive without a new transcript turn,
// in which case the only available working directory is the captured one.
func (s *Store) FilterHistoryMetadata(ctx context.Context, host, root string, batch []SessionMetadata, cfg config.Config) ([]SessionMetadata, error) {
	if len(batch) == 0 || !slices.ContainsFunc(cfg.FolderRules, func(rule config.FolderRule) bool { return rule.Mode == "off" }) {
		return batch, nil
	}
	args := []any{host, root}
	for _, row := range batch {
		args = append(args, row.Session)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT session,cwd FROM native_messages
 WHERE host=? AND root=? AND session IN (`+placeholders(len(batch))+`) AND status<>'withdrawn'`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	blocked := make(map[string]bool)
	for rows.Next() {
		var session, cwd string
		if err := rows.Scan(&session, &cwd); err != nil {
			return nil, err
		}
		if cfg.FolderMode(cwd) == "off" {
			blocked[session] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(batch, func(row SessionMetadata) bool { return blocked[row.Session] }), nil
}

func metadataText(value string, limit int) string {
	if len(value) > 16384 || strings.ContainsRune(value, 0) {
		return ""
	}
	s := strings.Join(strings.Fields(redact.Sanitize(value)), " ")
	if strings.Contains(s, redact.InjectOpenTag) || !utf8.ValidString(s) {
		return ""
	}
	if utf8.RuneCountInString(s) > limit {
		return string([]rune(s)[:limit])
	}
	return s
}

// SaveHistoryMetadata never creates a session from a client index alone.
// Restrict each write to turns already captured for this exact root. In
// particular no queue, message revision, delivery receipt or user flag changes.
func (s *Store) SaveHistoryMetadata(ctx context.Context, host, root string, rows []SessionMetadata) error {
	const captured = `EXISTS (SELECT 1 FROM native_messages m WHERE m.host=? AND m.root=? AND m.session=input.sid)`
	return s.saveHistoryMetadata(ctx, host, root, rows, captured, []any{host, root})
}

// Apply the same source predicate inside both upserts. A concurrent scan can
// advance a checkpoint between statements, including while importing a batch.
func (s *Store) saveHistoryMetadata(ctx context.Context, host, root string, rows []SessionMetadata, captured string, binds []any) error {
	if host == "" || root == "" {
		return ErrHistoryUnavailable
	}
	for len(rows) > 0 {
		n := min(len(rows), 128)
		if err := s.saveHistoryRelations(ctx, host, root, rows[:n], captured, binds); err != nil {
			return err
		}
		args := make([]any, 0, n*6+4)
		for _, row := range rows[:n] {
			if row.Session == "" || len(row.Session) > 8192 || strings.ContainsAny(row.Session, "\x00\r\n") {
				continue
			}
			title := metadataText(row.Title, 240)
			model := metadataText(row.Model, 160)
			branch := metadataText(row.GitBranch, 256)
			source := metadataText(row.Source, 100)
			if title == "" && model == "" && branch == "" && source == "" && row.Tokens <= 0 {
				continue
			}
			args = append(args, row.Session, title, model, branch, max(0, row.Tokens), source)
		}
		rows = rows[n:]
		if len(args) == 0 {
			continue
		}
		slots := strings.TrimSuffix(strings.Repeat("(?,?,?,?,?,?),", len(args)/6), ",")
		args = append(args, host, root)
		args = append(args, binds...)
		_, err := s.db.ExecContext(ctx, `WITH input(sid,title,model,branch,tokens,source) AS (VALUES `+slots+`)
 INSERT INTO history_metadata(host,root,session,title,model,git_branch,tokens,source)
 SELECT ?,?,sid,title,model,branch,tokens,source FROM input
 WHERE `+captured+`
 ON CONFLICT(host,root,session) DO UPDATE SET
 title=coalesce(nullif(excluded.title,''),title),
 model=coalesce(nullif(excluded.model,''),model),
 git_branch=coalesce(nullif(excluded.git_branch,''),git_branch),
 tokens=coalesce(nullif(excluded.tokens,0),tokens),
 source=coalesce(nullif(excluded.source,''),source)
 WHERE (excluded.title!='' AND excluded.title!=title)
 OR (excluded.model!='' AND excluded.model!=model)
 OR (excluded.git_branch!='' AND excluded.git_branch!=git_branch)
 OR (excluded.tokens!=0 AND excluded.tokens!=tokens)
 OR (excluded.source!='' AND excluded.source!=source)`, args...)
		if err != nil {
			return err
		}
	}
	return nil
}
