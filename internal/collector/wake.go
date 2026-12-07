package collector

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	_ "modernc.org/sqlite"

	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/redact"
)

const (
	WakeSourceName    = "wake"
	maxMessageRunes   = 1800
	minMessageRunes   = 6
)

// WakeAdapter incrementally reads conversations from a local Wake SQLite index in strict read-only mode.
type WakeAdapter struct {
	DBPath string
}

func (w WakeAdapter) Available() bool {
	if strings.TrimSpace(w.DBPath) == "" {
		return false
	}
	info, err := os.Stat(w.DBPath)
	return err == nil && !info.IsDir()
}

func (w WakeAdapter) openRO() (*sql.DB, error) {
	if !w.Available() {
		return nil, fmt.Errorf("wake db not found at %s", w.DBPath)
	}
	uriPath := filepath.ToSlash(w.DBPath)
	if !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}
	u := url.URL{Scheme: "file", Path: uriPath, RawQuery: "mode=ro&_busy_timeout=150"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("open wake db read-only: %w", err)
	}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		// Fallback for read-only filesystem/lock contention: immutable snapshot read.
		u.RawQuery = "mode=ro&immutable=1"
		db, err = sql.Open("sqlite", u.String())
		if err != nil {
			return nil, fmt.Errorf("open wake db immutable fallback: %w", err)
		}
		if err := db.Ping(); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("ping wake db: %w", err)
		}
	}
	return db, nil
}

// FetchSince reads up to limit messages whose id > cursor, along with the max scanned id.
func (w WakeAdapter) FetchSince(cursor string, limit int) ([]Message, int64, error) {
	if limit <= 0 {
		limit = 40
	}
	var lastID int64
	if cursor != "" {
		parsed, err := strconv.ParseInt(cursor, 10, 64)
		if err == nil && parsed > 0 {
			lastID = parsed
		}
	}

	db, err := w.openRO()
	if err != nil {
		return nil, lastID, err
	}
	defer db.Close()

	rows, err := db.Query(`
		SELECT m.id, m.session_key, COALESCE(s.agent_id, ''), COALESCE(s.project_path, ''), COALESCE(m.role, 'user'), COALESCE(m.text, ''), COALESCE(m.ts, 0)
		FROM messages m
		LEFT JOIN sessions s ON s.key = m.session_key
		WHERE m.id > ?
		ORDER BY m.id ASC
		LIMIT ?
	`, lastID, limit)
	if err != nil {
		return nil, lastID, fmt.Errorf("query wake messages: %w", err)
	}
	defer rows.Close()

	var msgs []Message
	maxID := lastID
	for rows.Next() {
		var id, ts int64
		var sessKey, agentID, projPath, role, text string
		if err := rows.Scan(&id, &sessKey, &agentID, &projPath, &role, &text, &ts); err != nil {
			return nil, maxID, err
		}
		if id > maxID {
			maxID = id
		}
		clean := strings.TrimSpace(redact.Sanitize(text))
		runes := []rune(clean)
		if len(runes) < minMessageRunes {
			continue
		}
		if len(runes) > maxMessageRunes {
			clean = string(runes[:maxMessageRunes]) + "…"
		}
		msgs = append(msgs, Message{
			Source:     WakeSourceName,
			CursorID:   id,
			SessionKey: sessKey,
			AgentID:    agentID,
			Project:    project.Resolve(projPath),
			Role:       strings.ToLower(strings.TrimSpace(role)),
			Text:       clean,
			Timestamp:  ts,
		})
	}
	return msgs, maxID, rows.Err()
}

// LatestCursor returns the current maximum message id in wake.db (useful for bootstrapping without replaying ancient history).
func (w WakeAdapter) LatestCursor() (int64, error) {
	db, err := w.openRO()
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var maxID sql.NullInt64
	if err := db.QueryRow(`SELECT MAX(id) FROM messages`).Scan(&maxID); err != nil {
		return 0, err
	}
	if !maxID.Valid {
		return 0, nil
	}
	return maxID.Int64, nil
}
