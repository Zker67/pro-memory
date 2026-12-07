package collector

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/Zker67/pro-memory/internal/project"
)

const (
	WakeSourceName = "wake"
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

// FetchSince reads up to limit messages whose id > cursor, skipping noisy/tool turns.
func (w WakeAdapter) FetchSince(cursor string, limit int) ([]Message, int64, error) {
	return w.FetchSinceWithGrace(cursor, limit, 0)
}

// FetchSinceWithGrace reads up to limit messages whose id > cursor and whose timestamp
// is older than idleGraceSec (avoiding mid-conversation harvesting). Supports both ms and sec timestamps.
func (w WakeAdapter) FetchSinceWithGrace(cursor string, limit int, idleGraceSec int) ([]Message, int64, error) {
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

	nowSec := time.Now().Unix()
	var msgs []Message
	maxID := lastID
	for rows.Next() {
		var id, ts int64
		var sessKey, agentID, projPath, role, text string
		if err := rows.Scan(&id, &sessKey, &agentID, &projPath, &role, &text, &ts); err != nil {
			return nil, maxID, err
		}
		if idleGraceSec > 0 && ts > 0 {
			msgSec := ts
			if msgSec >= 1_000_000_000_000 {
				msgSec = msgSec / 1000
			}
			// Stop before scanning messages that are still inside the active grace window
			// so watermark does not jump past ongoing conversations.
			if nowSec-msgSec < int64(idleGraceSec) {
				break
			}
		}
		if id > maxID {
			maxID = id
		}
		clean, ok := CleanForConsolidation(role, text)
		if !ok {
			continue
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

// CountNewSince quickly counts rows with id > cursor for background sync threshold checks.
func (w WakeAdapter) CountNewSince(cursor string) (int64, error) {
	var lastID int64
	if cursor != "" {
		if parsed, err := strconv.ParseInt(cursor, 10, 64); err == nil && parsed > 0 {
			lastID = parsed
		}
	}
	db, err := w.openRO()
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var n int64
	err = db.QueryRow(`SELECT COUNT(*) FROM messages WHERE id > ?`, lastID).Scan(&n)
	return n, err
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
