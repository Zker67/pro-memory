package collector

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

// ScheduledPrompts links native session IDs to static Codeg launch prompts.
// Store only fingerprints, never copy task definitions into memory records.
type ScheduledPrompts map[string][sha256.Size]byte

// LoadScheduledPrompts limits hook lookups to one session. A sync batch also
// checks sessions whose external ID was linked after the submit hook ran.
// Missing metadata or an unavailable database must never suppress user input.
func LoadScheduledPrompts(ctx context.Context, path, sessionID string) ScheduledPrompts {
	if !filepath.IsAbs(path) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	uri := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil
	}
	defer db.Close()
	query := `SELECT c.external_id, json_extract(a.config,'$.display_text')
		FROM automation_run r
		JOIN conversation c ON c.id=r.conversation_id
		JOIN automation a ON a.id=r.automation_id
		WHERE r."trigger"='schedule' AND c.external_id IS NOT NULL AND c.external_id<>''
		AND json_valid(a.config) AND json_extract(a.config,'$.action')='launch_session'`
	var args []any
	if sessionID != "" {
		query += " AND c.external_id=?"
		args = append(args, sessionID)
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	prompts := make(ScheduledPrompts)
	// Many runs share the same template. Normalize it only once per lookup.
	fingerprints := make(map[string][sha256.Size]byte)
	for rows.Next() {
		var id string
		var prompt sql.NullString
		if err := rows.Scan(&id, &prompt); err != nil {
			return nil
		}
		digest, known := fingerprints[prompt.String]
		if !known {
			clean, ok := PrepareForConsolidation("user", prompt.String)
			if !ok {
				continue
			}
			digest = sha256.Sum256([]byte(clean))
			fingerprints[prompt.String] = digest
		}
		prompts[id] = digest
	}
	if rows.Err() != nil {
		return nil
	}
	return prompts
}

func (p ScheduledPrompts) MatchesWake(sessionKey, agentID, role, clean string) bool {
	return p.Matches(strings.TrimPrefix(sessionKey, agentID+":"), role, clean)
}

// Matches expects the same prepared text used by both collectors.
func (p ScheduledPrompts) Matches(sessionID, role, clean string) bool {
	if len(p) == 0 || !strings.EqualFold(role, "user") {
		return false
	}
	digest, ok := p[sessionID]
	return ok && digest == sha256.Sum256([]byte(clean))
}
