package collector

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
)

const (
	WakeSourceName = "wake"
)

// WakeAdapter incrementally reads conversations from a local Wake SQLite index in strict read-only mode.
type WakeAdapter struct {
	Scheduled     ScheduledPrompts
	DBPath        string
	SkipSubagents bool
	MaxAgeDays    int
	DisabledHosts []string
}

// NewWakeAdapter constructs a WakeAdapter wired to CollectorConfig (all filtering thresholds configurable).
func NewWakeAdapter(cfg config.CollectorConfig) WakeAdapter {
	return WakeAdapter{
		DBPath:        cfg.WakeDBPath,
		SkipSubagents: cfg.SkipSubagents,
		MaxAgeDays:    cfg.MaxMessageAgeDays,
	}
}

// WithDisabledHosts returns a copy that skips conversations belonging to disabled agent hosts.
func (w WakeAdapter) WithDisabledHosts(hosts []string) WakeAdapter {
	if len(hosts) == 0 {
		w.DisabledHosts = nil
		return w
	}
	w.DisabledHosts = append([]string(nil), hosts...)
	return w
}

func (w WakeAdapter) isAgentDisabled(agentID string) bool {
	if len(w.DisabledHosts) == 0 {
		return false
	}
	raw := strings.ToLower(strings.TrimSpace(agentID))
	mapped := wakeHookHosts[raw]
	for _, h := range w.DisabledHosts {
		nh := strings.ToLower(strings.TrimSpace(h))
		if nh != "" && (nh == raw || (mapped != "" && nh == mapped)) {
			return true
		}
	}
	return false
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

var wakeHookHosts = map[string]string{
	"claude-code": "claude", "codex": "codex", "antigravity": "antigravity",
	"cursor": "cursor", "factory": "factory", "factory-droid": "factory", "gemini": "gemini",
}

// ActiveHostSessionIDs returns distinct native IDs of recently active primary
// sessions. Coverage always excludes subagents, regardless of sync preferences.
func (w WakeAdapter) ActiveHostSessionIDs(sinceDays int) (map[string][]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	db, err := w.openRO()
	if err != nil {
		return nil, err
	}
	defer db.Close()
	cutoff := time.Now().Unix() - int64(sinceDays)*86400
	query := `
		SELECT COALESCE(agent_id, ''), native_id, COALESCE(project_path, '')
		FROM sessions
		WHERE COALESCE(spawned, 0) = 0 AND native_id <> ''
		  AND ((updated_at < 1000000000000 AND updated_at >= ?) OR updated_at >= ?)`
	if wakeHasColumn(db, "sessions", "parent_key") {
		query += " AND COALESCE(parent_key, '') = ''"
	}
	rows, err := db.QueryContext(ctx, query, cutoff, cutoff*1000)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string][]string)
	seen := make(map[[2]string]bool)
	gitDirs := make(map[string]bool)
	for rows.Next() {
		var agent, id, path string
		if err := rows.Scan(&agent, &id, &path); err != nil {
			return nil, err
		}
		host := wakeHookHosts[agent]
		id = strings.TrimSpace(id)
		key := [2]string{host, id}
		if host == "" || id == "" || seen[key] {
			continue
		}
		if !project.IsEphemeralPathCached(path, gitDirs) {
			seen[key] = true
			out[host] = append(out[host], id)
		}
	}
	return out, rows.Err()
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

	extraWhere := w.subagentWhereClauses(db)
	hasFilePath := wakeHasColumn(db, "sessions", "file_path")
	filePathExpr := `''`
	if hasFilePath {
		filePathExpr = `COALESCE(s.file_path, '')`
	}
	query := `
		SELECT m.id, m.session_key, COALESCE(s.agent_id, ''), COALESCE(s.project_path, ''), ` + filePathExpr + `, COALESCE(m.role, 'user'), COALESCE(m.text, ''), COALESCE(m.ts, 0)
		FROM messages m
		LEFT JOIN sessions s ON s.key = m.session_key
		WHERE m.id > ?` + extraWhere + `
		ORDER BY m.id ASC
		LIMIT ?`
	rows, err := db.Query(query, lastID, limit)
	if err != nil {
		return nil, lastID, fmt.Errorf("query wake messages: %w", err)
	}
	defer rows.Close()

	type sessionTranscriptMeta struct {
		filePath    string
		projectPath string
		minTS       int64
	}
	sessionMeta := make(map[string]*sessionTranscriptMeta)

	nowSec := time.Now().Unix()
	maxAgeSec := int64(w.MaxAgeDays) * 86400
	var msgs []Message
	maxID := lastID
	for rows.Next() {
		var id, ts int64
		var sessKey, agentID, projPath, filePath, role, text string
		if err := rows.Scan(&id, &sessKey, &agentID, &projPath, &filePath, &role, &text, &ts); err != nil {
			return nil, maxID, err
		}
		msgSec := normalizeWakeTS(ts)
		if idleGraceSec > 0 && msgSec > 0 {
			// Stop before scanning messages that are still inside the active grace window
			// so watermark does not jump past ongoing conversations.
			if nowSec-msgSec < int64(idleGraceSec) {
				break
			}
		}
		if id > maxID {
			maxID = id
		}
		// Skip ancient re-indexed transcripts while advancing watermark so stale history is not replayed.
		if maxAgeSec > 0 && msgSec > 0 && nowSec-msgSec > maxAgeSec {
			continue
		}
		// Skip conversations from explicitly disabled hosts while advancing watermark.
		if w.isAgentDisabled(agentID) {
			continue
		}
		// Skip ephemeral scratch/chat-session directories while advancing watermark so they never pollute the registry.
		if project.IsEphemeralPath(projPath) {
			continue
		}
		clean, ok := PrepareForConsolidation(role, text)
		if ok && w.Scheduled.MatchesWake(sessKey, agentID, role, clean) {
			continue
		}
		if sessKey != "" && filePath != "" {
			meta, ok := sessionMeta[sessKey]
			if !ok {
				meta = &sessionTranscriptMeta{filePath: filePath, projectPath: projPath, minTS: msgSec}
				sessionMeta[sessKey] = meta
			} else if msgSec > 0 && (meta.minTS == 0 || msgSec < meta.minTS) {
				meta.minTS = msgSec
			}
		}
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
	if err := rows.Err(); err != nil {
		return nil, maxID, err
	}
	finalized := FinalizeMessages(msgs)
	if len(finalized) > 0 && len(sessionMeta) > 0 {
		// Scan each referenced transcript at most once and attach modified file paths to that session's last message.
		lastIdxBySession := make(map[string]int, len(sessionMeta))
		for i, m := range finalized {
			if m.SessionKey != "" {
				lastIdxBySession[m.SessionKey] = i
			}
		}
		for sessKey, idx := range lastIdxBySession {
			meta := sessionMeta[sessKey]
			if meta == nil || meta.filePath == "" {
				continue
			}
			if modified := ExtractModifiedFilesFromTranscript(meta.filePath, meta.projectPath, meta.minTS); len(modified) > 0 {
				finalized[idx].ModifiedFiles = modified
			}
		}
	}
	return finalized, maxID, nil
}

// CountNewSince quickly counts rows with id > cursor for background sync threshold checks.
func (w WakeAdapter) CountNewSince(cursor string) (int64, error) {
	return w.CountMatureSince(cursor, 0)
}

// CountMatureSince counts rows with id > cursor matching idleGraceSec, SkipSubagents, and MaxAgeDays
// (matching FetchSinceWithGrace so catch-up checks never misfire on in-flight, subagent, or re-indexed ancient rows).
func (w WakeAdapter) CountMatureSince(cursor string, idleGraceSec int) (int64, error) {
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

	nowSec := time.Now().Unix()
	var clauses []string
	var args []any
	clauses = append(clauses, "m.id > ?")
	args = append(args, lastID)

	if extra := strings.TrimSpace(w.subagentWhereClauses(db)); extra != "" {
		clauses = append(clauses, strings.TrimPrefix(extra, "AND "))
	}
	if idleGraceSec > 0 {
		cutoffSec := nowSec - int64(idleGraceSec)
		cutoffMs := cutoffSec * 1000
		clauses = append(clauses, `(COALESCE(m.ts, 0) <= 0 OR (m.ts >= 1000000000000 AND m.ts <= ?) OR (m.ts < 1000000000000 AND m.ts <= ?))`)
		args = append(args, cutoffMs, cutoffSec)
	}
	if w.MaxAgeDays > 0 {
		minSec := nowSec - int64(w.MaxAgeDays)*86400
		minMs := minSec * 1000
		clauses = append(clauses, `(COALESCE(m.ts, 0) <= 0 OR (m.ts >= 1000000000000 AND m.ts >= ?) OR (m.ts < 1000000000000 AND m.ts >= ?))`)
		args = append(args, minMs, minSec)
	}

	query := `SELECT COUNT(*) FROM messages m LEFT JOIN sessions s ON s.key = m.session_key WHERE ` + strings.Join(clauses, " AND ")
	var n int64
	err = db.QueryRow(query, args...).Scan(&n)
	return n, err
}

func normalizeWakeTS(ts int64) int64 {
	if ts <= 0 {
		return 0
	}
	if ts >= 1_000_000_000_000 {
		return ts / 1000
	}
	return ts
}

func (w WakeAdapter) subagentWhereClauses(db *sql.DB) string {
	if !w.SkipSubagents {
		return ""
	}
	var b strings.Builder
	if wakeHasColumn(db, "sessions", "spawned") {
		b.WriteString(" AND COALESCE(s.spawned, 0) = 0")
	}
	if wakeHasColumn(db, "sessions", "parent_key") {
		b.WriteString(" AND COALESCE(s.parent_key, '') = ''")
	}
	if wakeHasColumn(db, "messages", "sidechain_id") {
		b.WriteString(" AND COALESCE(m.sidechain_id, '') = ''")
	}
	return b.String()
}

func wakeHasColumn(db *sql.DB, table, col string) bool {
	rows, err := db.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err == nil {
			if strings.EqualFold(name, col) {
				return true
			}
		}
	}
	return false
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
