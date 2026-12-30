package native

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Cursor CLI can omit tool IDs and never guarantees a result. A log-local
// ordinal is enough to distinguish repeated operations with identical names.
func (t *toolTally) cursorLog(ctx context.Context, session, project string, in ToolInput) error {
	path := filepath.Join(in.Root, in.RelativePath)
	if !matchExtra("cursor", path) || sqliteFile(path) {
		return errGrant
	}
	st := transcriptState{Session: strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))}
	if strings.HasSuffix(in.Stamp, "|cursor-turn-v1:"+key(project)) {
		st.CWD = project
	}
	matched := false
	if !scanToolLines(ctx, in, false, func(seq int, line []byte) bool {
		var row map[string]any
		if json.Unmarshal(line, &row) != nil || row == nil {
			return false
		}
		rec := extraRecord("cursor", row, &st)
		if st.Subagent || st.Session != session || st.CWD != project {
			return true
		}
		matched = true
		msg, _ := row["message"].(map[string]any)
		if msg == nil {
			msg = row
		}
		if rec.Role != "assistant" || exportHidden(msg) || exportHidden(row) {
			return true
		}
		blocks, _ := msg["content"].([]any)
		for i, b := range blocks {
			block, _ := b.(map[string]any)
			if block["type"] != "tool_use" || block["hidden"] == true {
				continue
			}
			id := transcriptString(block, "id")
			if id == "" {
				id = fmt.Sprintf("cursor:%d:%d", seq, i)
			}
			t.add(id, transcriptString(block, "name"))
		}
		return true
	}) || !matched {
		return errGrant
	}
	return nil
}

// Read only the composer and its own linked keys. Do not enumerate IDE
// storage or unrelated chats in aggregate legacy ItemTable values.
func (t *toolTally) cursorIDE(ctx context.Context, session, project string, in ToolInput) error {
	path := filepath.Join(in.Root, in.RelativePath)
	if !strings.EqualFold(filepath.Base(path), "state.vscdb") || strings.Contains(session, ":") {
		return errGrant
	}
	return withNativeDB(ctx, path, func(tx *sql.Tx) error {
		info, err := os.Stat(path)
		if err != nil || !os.SameFile(in.Database, info) {
			return errChanged
		}
		stmt, err := tx.PrepareContext(ctx, `SELECT CASE WHEN octet_length(value)<=2097152 THEN value END
                FROM cursorDiskKV WHERE key=?`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		read := func(k string, dst any) error {
			var raw []byte
			if err := stmt.QueryRowContext(ctx, k).Scan(&raw); err != nil {
				return err
			}
			if !t.allowDBRow(len(raw)) || json.Unmarshal(raw, dst) != nil {
				return errExtraFormat
			}
			return nil
		}
		var chat map[string]any
		if err := read("composerData:"+session, &chat); err != nil {
			return err
		}
		if id := transcriptMeta(chat, "composerId"); id != "" && id != session {
			return errGrant
		}
		if exportHidden(chat) || chat["isSubagent"] == true || chat["isDeleted"] == true || chat["isIncognito"] == true {
			return errGrant
		}
		workspace, _ := chat["workspaceIdentifier"].(map[string]any)
		cwd := metadataField(workspace, "uri", "fsPath")
		var checkWorkspace func() bool
		if !filepath.IsAbs(cwd) {
			dir := filepath.Dir(path)
			cols, err := dbColumns(ctx, tx, "composerHeaders")
			if err != nil {
				return err
			}
			if cols.has("composerid workspaceid") {
				var ws string
				err = tx.QueryRowContext(ctx, "SELECT coalesce(workspaceId,'') FROM composerHeaders WHERE composerId=?", session).Scan(&ws)
				if err != nil && err != sql.ErrNoRows {
					return err
				}
				if ws != "" {
					if ws == "." || !filepath.IsLocal(ws) || filepath.Base(ws) != ws {
						return errGrant
					}
					dir = filepath.Join(filepath.Dir(dir), "workspaceStorage", ws)
				}
			}
			meta := filepath.Join(dir, "workspace.json")
			if !within(in.Root, meta) || !realPath(meta) {
				return errGrant
			}
			before, err := os.Lstat(meta)
			if err != nil || !before.Mode().IsRegular() {
				return errGrant
			}
			cwd = cursorWorkspace(in.Root, dir)
			checkWorkspace = func() bool {
				after, err := os.Lstat(meta)
				return err == nil && realPath(meta) && os.SameFile(before, after) && before.Size() == after.Size() && before.ModTime() == after.ModTime()
			}
		}
		if cwd != project {
			return errGrant
		}
		list := cursorMessages(chat)
		linked := len(list) == 0
		if linked {
			list, _ = chat["fullConversationHeadersOnly"].([]any)
			log, _ := chat["headerLog"].(map[string]any)
			count, _ := log["count"].(float64)
			if count > float64(len(list)) {
				chunks, _ := log["chunkCount"].(float64)
				if chunks < 1 || chunks > count || count > 16384 {
					return errExtraFormat
				}
				list = nil
				for i := 0; i < int(chunks); i++ {
					var part []any
					if err := read(fmt.Sprintf("composerConvHeaders:%s:%06d", session, i), &part); err != nil {
						return err
					}
					list = append(list, part...)
					if len(list) > int(count) {
						return errExtraFormat
					}
				}
				if len(list) != int(count) {
					return errExtraFormat
				}
			}
		}
		if len(list) == 0 {
			return errExtraFormat
		}
		for _, item := range list {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			msg, _ := item.(map[string]any)
			id := extraFirst(msg, "bubbleId", "id")
			kind := msg["type"]
			if linked {
				if id == "" || strings.Contains(id, ":") {
					return errExtraFormat
				}
				msg = nil
				if err := read("bubbleId:"+session+":"+id, &msg); err != nil {
					return err
				}
				if msg["type"] != nil {
					kind = msg["type"]
				}
			}
			if kind == float64(1) || kind == "user" || exportHidden(msg) || msg["isSidechain"] == true {
				continue
			}
			if kind != float64(2) && kind != "assistant" && kind != "ai" && msg["role"] != "assistant" {
				continue
			}
			if sid := transcriptMeta(msg, "composerId"); sid != "" && sid != session {
				return errGrant
			}
			tool, _ := msg["toolFormerData"].(map[string]any)
			if tool == nil {
				continue
			}
			call := transcriptString(tool, "toolCallId")
			if call == "" {
				call = id
			}
			t.add(call, transcriptString(tool, "name"))
			t.resolve(call, toolOutcome(nil, transcriptString(tool, "status")))
		}
		if checkWorkspace != nil && !checkWorkspace() {
			return errChanged
		}
		return nil
	})
}
