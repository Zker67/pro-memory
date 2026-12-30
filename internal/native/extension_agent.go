package native

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/redact"
)

// Only known transcript locations are eligible. In particular, the other
// SQLite stores and JSON files in an editor profile are not conversations.
func matchAgentSource(host, path string) bool {
	name := strings.ToLower(filepath.Base(path))
	switch host {
	case "openclaw":
		return name == "openclaw-agent.sqlite" || (strings.EqualFold(filepath.Base(filepath.Dir(path)), "sessions") &&
			strings.HasSuffix(name, ".jsonl") && !strings.HasPrefix(name, ".") &&
			!strings.Contains(name, ".reset.") && !strings.Contains(name, ".deleted.") && !strings.Contains(name, ".checkpoint."))
	case "copilot":
		return name == "session-store.db"
	case "kilocode":
		return name == "api_conversation_history.json"
	}
	return false
}

func agentMetadataPaths(host, root, path string) []string {
	var sidecar string
	switch {
	case host == "kilocode":
		sidecar = "history_item.json"
	case host == "openclaw" && strings.EqualFold(filepath.Ext(path), ".jsonl"):
		sidecar = "sessions.json"
	default:
		return nil
	}
	candidate := filepath.Join(filepath.Dir(path), sidecar)
	if !within(root, candidate) {
		return nil
	}
	return []string{candidate}
}

// All three adapters read snapshots. OpenClaw can change the active leaf
// merely by appending a branch reference to an otherwise unchanged JSONL.
func parseAgentSource(ctx context.Context, host, path, root string, start Cursor, size int64, emit func(Record) error) (Cursor, error) {
	if err := ctx.Err(); err != nil {
		return start, err
	}
	if !matchAgentSource(host, path) || !within(root, path) || !realPath(path) {
		return start, errExtraFormat
	}
	var err error
	switch host {
	case "copilot":
		blocks := dbBlocks{emit: emit}
		if start.State != "" {
			blocks.before = strings.Split(start.State, ",")
		}
		if err = withNativeDB(ctx, path, func(tx *sql.Tx) error {
			if extensionMetadataEnabled(ctx) {
				_ = databaseHeaders(ctx, tx, host, "", func(m SessionMetadata) {
					m.Session = redact.Sanitize(m.Session)
					recordMetadata(ctx, m)
				})
			}
			return copilotTurns(ctx, tx, blocks.add)
		}); err != nil {
			return start, err
		}
		if err = blocks.flush(); err != nil {
			return start, err
		}
		return Cursor{State: strings.Join(blocks.after, ",")}, nil
	case "openclaw":
		if strings.EqualFold(filepath.Ext(path), ".jsonl") {
			err = clawFile(ctx, path, root, size, emit)
		} else {
			err = withNativeDB(ctx, path, func(tx *sql.Tx) error { return clawDB(ctx, tx, emit) })
		}
	case "kilocode":
		err = kiloHistory(ctx, path, root, size, emit)
	}
	if err != nil {
		return start, err
	}
	return Cursor{}, nil
}

func copilotTurns(ctx context.Context, tx *sql.Tx, emit func(Record) error) error {
	cols, err := dbColumns(ctx, tx, "sessions")
	if err != nil {
		return err
	}
	cwd := "''"
	if cols["cwd"] {
		cwd = "coalesce(s.cwd,'')"
	}
	rows, err := tx.QueryContext(ctx, "SELECT t.session_id, t.turn_index, "+cwd+", coalesce(t.user_message,''), coalesce(t.assistant_response,''), coalesce(t.timestamp,'') FROM turns t JOIN sessions s ON s.id=t.session_id ORDER BY t.session_id,t.turn_index")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var session, dir, user, assistant, stamp string
		var turn int64
		if err := rows.Scan(&session, &turn, &dir, &user, &assistant, &stamp); err != nil {
			return err
		}
		if session == "" {
			return errors.New("missing Copilot session ID")
		}
		ts := transcriptStamp(stamp)
		if ts == 0 {
			if t, e := time.Parse(time.DateTime, stamp); e == nil {
				ts = t.Unix()
			}
		}
		rec := Record{Session: redact.Sanitize(session), CWD: redact.Sanitize(dir), Timestamp: ts}
		for i, body := range []string{user, assistant} {
			if rec.Text = transcriptText(body); rec.Text == "" {
				continue
			}
			rec.Role = []string{"user", "assistant"}[i]
			rec.ID = "turn:" + strconv.FormatInt(turn, 10) + ":" + rec.Role
			if err := emit(rec); err != nil {
				return err
			}
			rec.Parent = rec.ID
		}
	}
	return rows.Err()
}
