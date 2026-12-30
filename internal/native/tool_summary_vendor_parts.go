package native

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
)

// MiMo and ZCode use V1 tool parts but have distinct session visibility.
// Walk newest first, so no inherited call before a fork marker is counted.
func (t *toolTally) vendorParts(ctx context.Context, tx *sql.Tx, host, session, project string, in ToolInput) error {
	f := map[string]dbFields{}
	for _, name := range []string{"session", "message", "part", "session_v2", "session_message", "external_import", "actor_registry"} {
		cols, err := dbColumns(ctx, tx, name)
		if err != nil {
			return err
		}
		f[name] = cols
	}
	s, m, p := f["session"], f["message"], f["part"]
	if !s["id"] || !m.has("id session_id data") || !p.has("id message_id data") {
		return errExtraFormat
	}
	id, lane, child := session, "", false
	scope := vendorVisible(s) + " AND (SELECT count(*) FROM session x WHERE x.id=s.id)=1"
	where := "m.session_id=?1"
	args := []any{id}
	if host == "mimo" {
		id, lane, child = strings.Cut(session, "/")
		args[0] = id
		if id == "" || !m["time_created"] || !s["directory"] || child && (!m["agent_id"] || lane == "" || lane == "main" || lane == id || strings.Contains(lane, "/")) {
			return errGrant
		}
		if child {
			scope += " AND NOT EXISTS(SELECT 1 FROM session other WHERE other.id=?3)"
			where += " AND m.agent_id=?2"
			args = append(args, lane)
		} else if m["agent_id"] {
			where += " AND coalesce(m.agent_id,'main') IN ('main',s.id)"
		}
		if s["title"] {
			scope += " AND coalesce(s.title,'') NOT IN ('Auto Dream','Auto Distill')"
		}
		if s["time_created"] {
			where += " AND m.time_created>=s.time_created"
		}
		if m["agent_id"] && f["actor_registry"].has("session_id actor_id agent") {
			where += ` AND NOT EXISTS (SELECT 1 FROM actor_registry a WHERE a.session_id=s.id AND a.actor_id=m.agent_id AND a.agent IN ('checkpoint-writer','dream','distill'))`
		}
		if imports := f["external_import"]; len(imports) > 0 {
			if !imports["session_id"] {
				return errExtraFormat
			}
			if !imports["message_ids"] {
				scope += " AND NOT EXISTS (SELECT 1 FROM external_import i WHERE i.session_id=s.id)"
			} else {
				scope += ` AND NOT EXISTS (SELECT 1 FROM external_import i WHERE i.session_id=s.id AND
					CASE WHEN json_valid(i.message_ids) THEN json_type(i.message_ids)!='array' OR json_array_length(i.message_ids)=0 ELSE 1 END)`
				where += ` AND m.id NOT IN (SELECT j.value FROM external_import i,json_each(i.message_ids) j WHERE i.session_id=?1 AND j.type='text')`
			}
		}
	} else {
		if f["session_v2"]["id"] {
			scope += " AND NOT EXISTS (SELECT 1 FROM session_v2 v WHERE v.id=s.id)"
		}
		if len(f["session_message"]) > 0 {
			scope += " AND NOT EXISTS(SELECT 1 FROM session_message v WHERE v.session_id=s.id AND v.type IN ('assistant','user'))"
		}
		if s["task_type"] {
			scope += " AND s.task_type IN ('interactive','fork','workflow_parent','selection_side_chat','subagent_child','workflow_child','nested_workflow_child')"
		}
	}
	permit := []any{id, project}
	if child {
		permit = append(permit, session)
	}
	var count int
	q := "SELECT count(*) FROM session s WHERE s.id=?1 AND " + s.column("s", "directory cwd", "NULL") + "=?2" + scope
	if err := tx.QueryRowContext(ctx, q, permit...).Scan(&count); err != nil || count != 1 {
		return errGrant
	}
	if host == "zcode" {
		if err := zcodeToolScope(ctx, tx, in, s, id); err != nil {
			return err
		}
	}
	join := "p.message_id=m.id"
	if p["session_id"] {
		join += " AND p.session_id=m.session_id"
	} else {
		join += " AND NOT EXISTS(SELECT 1 FROM message x WHERE x.id=m.id AND x.session_id<>m.session_id)"
	}
	order := ""
	if host == "zcode" && m["sequence"] {
		order += "m.sequence DESC,"
	}
	if m["time_created"] {
		order += "m.time_created DESC,"
	}
	q = `SELECT CASE WHEN octet_length(m.data)<=2097152 THEN m.data END,CASE WHEN octet_length(p.data)<=2097152 THEN p.data END,p.id IS NOT NULL
		FROM session s JOIN message m ON s.id=m.session_id LEFT JOIN part p ON ` + join + ` AND
		CASE WHEN octet_length(p.data)>2097152 OR NOT json_valid(p.data) THEN 1 ELSE json_extract(p.data,'$.type')='tool' END
		WHERE ` + where + " ORDER BY " + order + "m.id DESC LIMIT 16385"
	rows, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	matched := false
	for rows.Next() {
		matched = true
		var raw, part []byte
		var hasPart bool
		if err := rows.Scan(&raw, &part, &hasPart); err != nil {
			return err
		}
		if !t.allowDBRow(len(raw) + len(part)) {
			break
		}
		var msg struct {
			Role                       string
			Hidden, Ignored, Synthetic bool
			ModelOnly                  bool `json:"model_only"`
			Summary                    any
			Semantics                  struct{ Kind, Source, TranscriptVisibility string }
			Time                       *struct{ Completed any }
		}
		if json.Unmarshal(raw, &msg) != nil {
			t.partial = true
			break
		}
		sem := msg.Semantics
		if sem.Kind == "fork_notice" || sem.Kind == "system_reminder" && sem.Source == "selection_side_chat" {
			break
		}
		if !hasPart || msg.Role != "assistant" || msg.Hidden || msg.Ignored || msg.Synthetic || msg.ModelOnly || msg.Summary == true || sem.TranscriptVisibility == "hidden" || sem.Kind == "compact_summary" || host == "mimo" && msg.Time != nil && msg.Time.Completed == nil {
			continue
		}
		var b dbTool
		if json.Unmarshal(part, &b) != nil || b.Type != "tool" {
			t.partial = true
			continue
		}
		t.dbCall(b)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !matched && child {
		return errGrant
	}
	return nil
}

// The desktop index is consulted only under a home grant. Walk the selected
// task's ancestors instead of enumerating all deleted or migrated tasks.
func zcodeToolScope(ctx context.Context, tx *sql.Tx, in ToolInput, s dbFields, id string) error {
	path := filepath.Join(in.Root, in.RelativePath)
	stamp := zcodeTaskStamp(in.Root, path)
	if stamp == "standalone" {
		return nil
	}
	if stamp == "unsafe" || !strings.HasSuffix(in.Stamp, "|"+stamp) {
		return errGrant
	}
	if stamp == "missing" {
		return nil
	}
	err := withNativeDB(ctx, zcodeTaskIndex(in.Root, path), func(index *sql.Tx) error {
		f, err := dbColumns(ctx, index, "tasks")
		if err != nil || !f["task_id"] || !f["deleted"] && !f["migration_source"] {
			return errExtraFormat
		}
		q := "SELECT EXISTS(SELECT 1 FROM tasks t WHERE task_id=? AND (coalesce(" + f.column("t", "deleted", "0") + ",0)!=0 OR coalesce(" + f.column("t", "migration_source", "''") + ",'')!=''))"
		for depth := 0; depth < 128; depth++ {
			var hidden bool
			if err := index.QueryRowContext(ctx, q, id).Scan(&hidden); err != nil || hidden {
				return errGrant
			}
			if !s["parent_id"] {
				return nil
			}
			var parent string
			trace := "SELECT coalesce(parent_id,'') FROM session WHERE id=?"
			if s["task_type"] {
				trace += " AND task_type IN ('selection_side_chat','subagent_child','workflow_child','nested_workflow_child')"
			}
			err := tx.QueryRowContext(ctx, trace, id).Scan(&parent)
			if err == sql.ErrNoRows {
				return nil
			}
			if err != nil {
				return err
			}
			if parent == "" {
				return nil
			}
			id = parent
		}
		return errGrant
	})
	if err == nil && zcodeTaskStamp(in.Root, path) != stamp {
		return errChanged
	}
	return err
}
