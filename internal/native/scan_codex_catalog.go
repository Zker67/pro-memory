package native

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	codexDB    = "state_5.sqlite"
	codexIndex = "session_index.jsonl"
)

func codexHome(root string) bool {
	return strings.EqualFold(filepath.Base(root), ".codex")
}

// Never probe a parent when only sessions or archived_sessions is granted.
// Manual state names win over the append-only index, then generated titles.
// An automated worker's generated title may contain the entire task prompt.
func (s *scanner) loadCodexCatalog(root string) {
	catalog := make(metadataSet)
	s.metadata.catalog = catalog
	if !codexHome(root) || !realPath(root) {
		return
	}
	if err := readCodexNames(s.ctx, root, catalog); err != nil && !errors.Is(err, os.ErrNotExist) {
		s.report.Errors++
	}
	err := withNativeDB(s.ctx, filepath.Join(root, codexDB), func(tx *sql.Tx) error {
		fields, err := dbColumns(s.ctx, tx, "threads")
		if err != nil || !fields["id"] {
			return err
		}
		// Only identifiers from the fixed list below ever enter SQL. Some
		// client versions lack name, model or usage columns.
		columns := []string{"t.id"}
		for _, name := range []string{"name", "title", "model", "git_branch", "source"} {
			columns = append(columns, "substr(coalesce("+fields.column("t", name, "''")+",''),1,4096)")
		}
		columns = append(columns, "coalesce("+fields.column("t", "tokens_used", "0")+",0)")
		rows, err := tx.QueryContext(s.ctx, "SELECT "+strings.Join(columns, ",")+" FROM threads t WHERE length(t.id) BETWEEN 1 AND 4096")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var row SessionMetadata
			var manual, generated string
			if err := rows.Scan(&row.Session, &manual, &generated, &row.Model, &row.GitBranch, &row.Source, &row.Tokens); err != nil {
				return err
			}
			row.Title = cleanMetadataTitle(manual)
			worker := strings.HasPrefix(strings.TrimSpace(row.Source), "{") || row.Source == "subagent"
			if worker {
				var source map[string]any
				if json.Unmarshal([]byte(row.Source), &source) == nil {
					row.ParentSession, row.Relation = codexParent(source), "subagent"
				}
				row.Source = "subagent"
				delete(catalog, row.Session)
			} else if row.Title == "" && catalog[row.Session].Title == "" {
				row.Title = cleanMetadataTitle(generated)
			}
			catalog.merge(row)
		}
		return rows.Err()
	})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		s.report.Errors++
	}
	if s.ctx.Err() != nil {
		clear(catalog)
	}
}

func readCodexNames(ctx context.Context, root string, catalog metadataSet) error {
	path := filepath.Join(root, codexIndex)
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || !realPath(path) {
		return errExtraFormat
	}
	f, err := os.OpenInRoot(root, codexIndex)
	if err != nil {
		return err
	}
	defer f.Close()
	br := bufio.NewReaderSize(io.LimitReader(f, info.Size()), 64<<10)
	var skip bool
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := br.ReadSlice('\n')
		if err == io.EOF {
			return nil
		}
		if err == bufio.ErrBufferFull {
			skip = true
			continue
		}
		if err != nil {
			return err
		}
		if skip {
			skip = false
			continue
		}
		var entry struct {
			ID        string
			SessionID string `json:"session_id"`
			Name      string `json:"thread_name"`
		}
		if json.Unmarshal(line, &entry) != nil {
			continue
		}
		if entry.ID == "" {
			entry.ID = entry.SessionID
		}
		if len(entry.ID) <= 4096 {
			catalog.merge(SessionMetadata{Session: entry.ID, Title: entry.Name})
		}
	}
}
