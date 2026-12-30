package nativememory

import (
	"context"
	"database/sql"
	"strings"
)

// Alma keeps conversations, credentials and memories in the same file. Never
// load transcript text, embeddings, archived bodies or another user's records.
func almaMemories(ctx context.Context, g Grant, s *selection, tx *sql.Tx) error {
	if g.ProjectKey != "" || g.Writable {
		return errGrant
	}
	// Fail closed on views, virtual tables, or a changed visibility schema.
	var known bool
	err := tx.QueryRowContext(ctx, `SELECT
   (SELECT count(*) FROM sqlite_schema WHERE type='table' AND upper(sql) LIKE 'CREATE TABLE %'
    AND name IN ('memories','chat_threads','chat_messages','thread_trash','memory_archive'))=5
   AND (SELECT count(*)=8 AND sum(name IN ('id','content','metadata','thread_id','message_id','created_at','updated_at','user_id'))=8
      AND sum(pk>0)=1 AND sum(name='id' AND pk=1 AND upper(type)='TEXT')=1 FROM pragma_table_xinfo('memories'))
   AND NOT EXISTS(SELECT 1 FROM (
    SELECT name FROM pragma_table_xinfo('chat_threads') UNION SELECT name FROM pragma_table_xinfo('chat_messages')
   ) WHERE lower(replace(name,'_','')) IN ('hidden','ishidden','private','isprivate','deleted','isdeleted','deletedat','archived','isarchived'))`).Scan(&known)
	if err != nil || !known {
		return errSource
	}
	// Prepare the scoped query even when granting an empty database. Missing
	// fields in related tables must never cause a fallback to unfiltered reads.
	stmt, err := tx.PrepareContext(ctx, almaRows)
	if err != nil {
		return errSource
	}
	defer stmt.Close()
	if s == nil {
		rows, err := stmt.QueryContext(ctx, 0, 0)
		if err != nil {
			return errSource
		}
		return rows.Close()
	}
	n := maxEntries + 1
	if s.ref != "" {
		n = -1
	}
	rows, err := stmt.QueryContext(ctx, n, s.scanOffset)
	if err != nil {
		return err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var id, updated string
		var size int64
		if err := rows.Scan(&id, &updated, &size); err != nil {
			return err
		}
		if s.ref != "" && g.reference(id) != s.ref {
			continue
		}
		if count == maxEntries || s.term != "" && size <= maxDocument && size > int64(maxSearch-s.scanned) {
			s.nextScanOffset = s.scanOffset + count
			var total int
			if err := tx.QueryRowContext(ctx, "SELECT count(*) "+almaVisible).Scan(&total); err != nil {
				return err
			}
			s.skipped += max(0, total-s.nextScanOffset)
			break
		}
		count++
		if size > maxDocument || strings.ContainsAny(id, "\x00\r\n") {
			s.skipped++
			continue
		}
		item := g.item(id, "memory", "Alma 记忆", generatedAt(updated))
		item.placeholder = true
		item.dedupe = g.localKey(g.Path, id)
		if err := s.consider(item, size, func() (string, error) {
			var body string
			err := tx.QueryRowContext(ctx, `SELECT content FROM memories WHERE id COLLATE BINARY=? AND COALESCE(user_id,'')=''`, id).Scan(&body)
			return body, err
		}); err != nil {
			return err
		}
		if s.ref != "" {
			break
		}
	}
	return rows.Err()
}

var almaRows = `SELECT m.id,COALESCE(substr(m.updated_at,1,64),substr(m.created_at,1,64),''),octet_length(m.content) ` + almaVisible + `
 ORDER BY m.id COLLATE BINARY LIMIT ? OFFSET ?`

// An unlinked memory may be standalone. A still-linked message or thread
// must resolve to a visible original. Never recover missing links from trash.
var almaVisible = ` FROM memories m
 LEFT JOIN chat_threads t ON t.id=m.thread_id
 LEFT JOIN chat_messages c ON c.thread_id=t.id AND c.id=CASE
  WHEN substr(m.message_id,1,length(t.id)+2)=t.id||'--' THEN m.message_id ELSE t.id||'--'||m.message_id END
 WHERE COALESCE(m.user_id,'')='' AND typeof(m.id)='text' AND octet_length(m.id) BETWEEN 1 AND 512
 AND typeof(m.content)='text' AND octet_length(m.content)>0
 AND m.metadata IS NOT NULL AND (m.thread_id IS NULL OR (t.id IS NOT NULL AND t.is_incognito=0))
 AND (m.message_id IS NULL OR (c.id IS NOT NULL AND COALESCE(c.parent_tool_call_id,'')=''))
 AND NOT EXISTS(SELECT 1 FROM thread_trash WHERE thread_id=m.thread_id)
 AND NOT EXISTS(SELECT 1 FROM memory_archive WHERE original_id=m.id)
 AND ` + publicAlmaMetadata("m") + ` AND ` + publicAlmaMetadata("t") + ` AND ` + publicAlmaMetadata("c")

// The aliases below are fixed query constants, never caller input. Only
// metadata is inspected, including flags nested inside a JSON object.
func publicAlmaMetadata(alias string) string {
	return strings.ReplaceAll(`CASE
    WHEN @.metadata IS NULL THEN 1
    WHEN typeof(@.metadata)<>'text' OR octet_length(@.metadata)>65536 OR NOT json_valid(@.metadata) THEN 0
    WHEN json_type(@.metadata)<>'object' THEN 0
    ELSE NOT EXISTS(SELECT 1 FROM json_tree(@.metadata)
       WHERE (lower(replace(key,'_','')) IN ('private','isprivate','incognito','isincognito','deleted','isdeleted','deletedat','hidden','ishidden','archived','isarchived','archivedat','parenttoolcallid')
              AND lower(COALESCE(value,'')) NOT IN ('','0','false'))
          OR (lower(replace(key,'_','')) IN ('botid','userid') AND COALESCE(value,'')<>'')
          OR (lower(key) IN ('status','visibility','state') AND lower(value) IN ('private','deleted','hidden','incognito','archived','trashed'))
          OR (lower(replace(key,'_',''))='expiresat' AND value IS NOT NULL AND COALESCE(unixepoch(value),0)<=unixepoch()))
    END`, "@", alias)
}
