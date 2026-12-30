package native

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// ToolDatabase permits only databases with a scoped, read-only query.
func ToolDatabase(host, rel string) bool {
	switch host {
	case "alma":
		return strings.EqualFold(rel, almaDB)
	case "cursor", "cursor_ide":
		return strings.EqualFold(filepath.Base(rel), "state.vscdb")
	case "mimo", "devin":
		return matchVendorSource(host, rel) || host == "devin" && strings.EqualFold(rel, "sessions.db")
	default:
		return matchDBSource(host, rel)
	}
}

func (t *toolTally) database(ctx context.Context, host, session, project string, in ToolInput) error {
	path := filepath.Join(in.Root, in.RelativePath)
	if !ToolDatabase(host, in.RelativePath) || !filepath.IsLocal(in.RelativePath) || !within(in.Root, path) {
		return errGrant
	}
	vendor := host == "mimo" || host == "devin" || host == "zcode"
	if rel := filepath.Dir(in.RelativePath); rel != "." && !vendor {
		id, ok := strings.CutPrefix(session, dbSessionID(rel, ""))
		if !ok || id == "" || dbSessionID(rel, id) != session {
			return errGrant
		}
		session = id
	}
	return withNativeDB(ctx, path, func(tx *sql.Tx) error {
		info, err := os.Stat(path)
		if err != nil || !os.SameFile(in.Database, info) {
			return errChanged
		}
		if host == "alma" {
			return t.almaTools(ctx, tx, session, project, in.Root)
		}
		if vendor {
			return t.vendorTools(ctx, tx, host, session, project, in)
		}
		if host == "hermes" {
			return t.hermesTools(ctx, tx, session, project)
		}
		return t.openCodeTools(ctx, tx, session, project)
	})
}

// Match readOpenCode's session precedence. A hidden or child session in
// the new table must not fall back to an older, less restricted copy.
func toolSession(ctx context.Context, tx *sql.Tx, session, project string) error {
	for _, table := range []string{"session_v2", "session"} {
		cols, err := dbColumns(ctx, tx, table)
		if err != nil {
			return err
		}
		if !cols["id"] {
			continue
		}
		q := "SELECT coalesce(" + cols.column("s", "directory cwd", "''") + ",'')=? AND coalesce(" + cols.column("s", "parent_id", "''") + ",'')=''"
		for _, name := range []string{"hidden", "time_deleted", "is_incognito"} {
			if cols[name] {
				q += " AND coalesce(s." + name + ",0)=0"
			}
		}
		var allowed bool
		err = tx.QueryRowContext(ctx, q+" FROM "+table+" s WHERE s.id=?", project, session).Scan(&allowed)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil || !allowed {
			return errGrant
		}
		return nil
	}
	return errGrant
}

func (t *toolTally) openCodeTools(ctx context.Context, tx *sql.Tx, session, project string) error {
	if err := toolSession(ctx, tx, session, project); err != nil {
		return err
	}
	next, err := dbColumns(ctx, tx, "session_message")
	if err != nil {
		return err
	}
	if next.has("session_id type data") {
		var active bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM session_message WHERE session_id=? AND type IN ('user','assistant'))", session).Scan(&active); err != nil {
			return err
		}
		if active {
			if err := t.toolRows(ctx, tx, session, `SELECT m.type, CASE WHEN octet_length(m.data)<=2097152 THEN m.data END,NULL
                FROM session_message m WHERE m.session_id=? AND m.type IN ('assistant','shell')`); err != nil {
				return err
			}
			parts, err := dbColumns(ctx, tx, "session_part")
			if err != nil || len(parts) == 0 {
				return err
			}
			return t.toolRows(ctx, tx, session, `SELECT 'split',CASE WHEN octet_length(m.data)<=2097152 THEN m.data END,
                CASE WHEN octet_length(p.data)<=2097152 THEN p.data END FROM session_message m
                JOIN session_part p ON p.message_id=m.id AND p.session_id=m.session_id
                WHERE m.session_id=? AND m.type='assistant' AND p.type='tool'`)
		}
	}
	parts, err := dbColumns(ctx, tx, "part")
	if err != nil {
		return err
	}
	join := "p.message_id=m.id"
	if parts["session_id"] {
		join += " AND p.session_id=m.session_id"
	} else {
		// An old schema without part.session_id requires globally unique IDs.
		join += " AND NOT EXISTS(SELECT 1 FROM message x WHERE x.id=m.id AND x.session_id!=m.session_id)"
	}
	return t.toolRows(ctx, tx, session, `SELECT 'legacy',CASE WHEN octet_length(m.data)<=2097152 THEN m.data END,
        CASE WHEN octet_length(p.data)<=2097152 THEN p.data END FROM message m JOIN part p ON `+join+
		` WHERE m.session_id=? AND CASE WHEN octet_length(p.data)>2097152 OR NOT json_valid(p.data)
        THEN 1 ELSE json_extract(p.data,'$.type')='tool' END`)
}

type dbTool struct {
	Type, CallID, ID, Tool, Name string
	State                        struct{ Status string }
	Hidden, Ignored, Synthetic   bool
}

func (t *toolTally) dbCall(b dbTool) {
	if b.Hidden || b.Ignored || b.Synthetic {
		return
	}
	if b.CallID == "" {
		b.CallID = b.ID
	}
	if b.Tool == "" {
		b.Tool = b.Name
	}
	t.add(b.CallID, b.Tool)
	t.resolve(b.CallID, toolOutcome(nil, b.State.Status))
}

// Never load the entire database. Both limits apply across every origin
// and generation, including duplicate records and inline content.
func (t *toolTally) toolRows(ctx context.Context, tx *sql.Tx, session, q string) error {
	rows, err := tx.QueryContext(ctx, q+" LIMIT 16385", session)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var raw, part []byte
		if err := rows.Scan(&kind, &raw, &part); err != nil {
			return err
		}
		if !t.allowDBRow(len(raw) + len(part)) {
			break
		}
		var msg struct {
			Role, CallID               string
			Content                    json.RawMessage
			Hidden, Ignored, Synthetic bool
			ModelOnly                  bool `json:"model_only"`
			Summary                    any
			Semantics                  struct{ TranscriptVisibility, Kind string }
			Time                       struct{ Created, Completed any }
		}
		if json.Unmarshal(raw, &msg) != nil {
			t.partial = true
			continue
		}
		if msg.Hidden || msg.Ignored || msg.Synthetic || msg.ModelOnly || msg.Summary == true || msg.Semantics.TranscriptVisibility == "hidden" || msg.Semantics.Kind == "compact_summary" {
			continue
		}
		switch kind {
		case "shell":
			t.add(msg.CallID, "shell")
		case "assistant":
			if len(msg.Content) == 0 || msg.Content[0] != '[' {
				continue
			}
			var blocks []dbTool
			if json.Unmarshal(msg.Content, &blocks) != nil {
				t.partial = true
				continue
			}
			for _, block := range blocks {
				if block.Type == "tool" {
					t.dbCall(block)
				}
			}
		case "legacy", "split":
			if kind == "legacy" && msg.Role != "assistant" || msg.Time.Created != nil && msg.Time.Completed == nil {
				continue
			}
			var block dbTool
			if json.Unmarshal(part, &block) != nil {
				t.partial = true
				continue
			}
			t.dbCall(block)
		}
	}
	return rows.Err()
}

func (t *toolTally) allowDBRow(size int) bool {
	t.dbBytes += size
	t.dbRows++
	if t.dbBytes > 32<<20 || t.dbRows > 16384 {
		t.partial = true
		return false
	}
	return true
}
