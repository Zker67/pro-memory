// Package nativeclaim describes the source turns of a durable consolidation
// job. It does not read transcripts or initialize any runtime services.
package nativeclaim

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
)

// Row identifies one source even after adjacent turns are combined.
type Row struct {
	ID       int64  `json:"id"`
	Revision int64  `json:"revision,omitempty"`
	Digest   string `json:"digest,omitempty"`
}

// Older jobs only have the last cursor. Alma can replace the active thread
// and edit its workspace in place. Require a verifiable single turn in that
// case. A legacy merge without evidence for earlier turns cannot be replayed.
func Sources(rows []Row, cursor int64, host, root, session, project, role, text string) []Row {
	if len(rows) > 0 {
		return rows
	}
	row := Row{ID: cursor}
	if host == "alma" {
		row.Digest = Material(host, root, session, project, role, strings.TrimSpace(text), false, nil)
	}
	return []Row{row}
}

// Material includes the text and attribution used by the consolidator.
// A changed timestamp or backing file alone does not invalidate a job.
func Material(host, root, session, cwd, role, body string, subagent bool, files []string) string {
	if len(files) == 0 {
		files = nil
	}
	data, _ := json.Marshal([]any{host, root, session, cwd, role, body, subagent, files})
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}
