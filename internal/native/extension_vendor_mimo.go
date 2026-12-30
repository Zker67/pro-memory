package native

import (
	"context"
	"database/sql"
	"strings"
)

// MiMo uses OpenCode v1 text blocks. Its own session lanes, imports and
// generated summaries must be filtered before passing rows to the decoder.
func mimoMessages(ctx context.Context, tx *sql.Tx, emit func(Record) error) error {
	fields := make(map[string]dbFields)
	for _, table := range []string{"session", "message", "part", "external_import", "actor_registry"} {
		f, err := dbColumns(ctx, tx, table)
		if err != nil {
			return err
		}
		fields[table] = f
	}
	sessions, messages, parts := fields["session"], fields["message"], fields["part"]
	if !sessions["id"] || !messages.has("id session_id time_created data") || !parts.has("id message_id data") {
		return errExtraFormat
	}
	where := []string{
		"json_extract(p.data,'$.type')='text'",
		"coalesce(json_extract(m.data,'$.summary'),0)=0",
		`(json_extract(m.data,'$.role')='user' AND json_extract(m.data,'$.provenance') IS NULL OR
          json_extract(m.data,'$.role')='assistant' AND (json_extract(m.data,'$.time') IS NULL OR json_extract(m.data,'$.time.completed') IS NOT NULL))`,
	}
	sid := "s.id"
	child := "coalesce(" + sessions.column("s", "parent_id", "''") + ",'')!=''"
	if messages["agent_id"] {
		lane := "coalesce(m.agent_id,'main') NOT IN ('main',s.id)"
		sid = "CASE WHEN " + lane + " THEN s.id||'/'||m.agent_id ELSE s.id END"
		child = "(" + child + " OR " + lane + ")"
		if fields["actor_registry"].has("session_id actor_id agent") {
			where = append(where, `NOT EXISTS (SELECT 1 FROM actor_registry a
            WHERE a.session_id=s.id AND a.actor_id=m.agent_id AND a.agent IN ('checkpoint-writer','dream','distill'))`)
		}
	}
	if sessions["title"] {
		where = append(where, "coalesce(s.title,'') NOT IN ('Auto Dream','Auto Distill')")
	}
	if sessions["time_created"] {
		// Some Windows snapshots record the first local prompt a
		// few ms before session creation. Only suppress such a close call
		// if another session has the same turn at that exact millisecond.
		where = append(where, `(m.time_created>=s.time_created OR (s.time_created-m.time_created<1000 AND
            NOT EXISTS (SELECT 1 FROM message origin CROSS JOIN part src ON src.message_id=origin.id
                WHERE origin.session_id<>m.session_id AND origin.time_created=m.time_created
                AND json_extract(origin.data,'$.role')=json_extract(m.data,'$.role')
                AND json_extract(src.data,'$.type')='text' AND json_extract(src.data,'$.text')=json_extract(p.data,'$.text'))))`)
	}
	if imports := fields["external_import"]; len(imports) > 0 {
		if !imports["session_id"] {
			return errExtraFormat
		}
		if !imports["message_ids"] {
			where = append(where, "s.id NOT IN (SELECT session_id FROM external_import WHERE session_id IS NOT NULL)")
		} else {
			// Where import attribution is missing, keep the whole imported
			// thread out rather than redispatching another client's history.
			where = append(where,
				`s.id NOT IN (SELECT session_id FROM external_import WHERE session_id IS NOT NULL AND
                    CASE WHEN json_valid(message_ids) THEN json_type(message_ids)!='array' OR json_array_length(message_ids)=0 ELSE 1 END)`,
				`m.id NOT IN (SELECT j.value FROM external_import i,
                    json_each(CASE WHEN json_valid(i.message_ids) THEN i.message_ids ELSE '[]' END) j WHERE j.type='text')`)
		}
	}
	join := "p.message_id=m.id"
	if parts["session_id"] {
		// Do not let SQLite rescan all parts of a session for each message.
		join += " AND CAST(p.session_id AS TEXT)=s.id"
	}
	// Join in session order so SQLite can use the natural message and part
	// indexes. Never read the client database's account or token tables.
	q := "SELECT " + sid + ", coalesce(" + sessions.column("s", "directory", "''") + ",''), " + child +
		", m.id,'',m.time_created,m.data,p.data FROM session s CROSS JOIN message m CROSS JOIN part p " +
		"WHERE m.session_id=s.id AND " + join + " AND " + strings.Join(where, " AND ") +
		" ORDER BY s.id,m.time_created,m.id,p.id"
	return openCodeRows(ctx, tx, q, false, false, emit)
}
