package syncer

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/redact"
)

const (
	LastSyncErrorKey   = "last_sync_error"
	LastSyncErrorAtKey = "last_sync_error_at"

	syncLogFileName = "sync.log"
	maxSyncLogBytes = 512 << 10 // 512 KiB rolling cap
)

// SyncLogEntry is one secret-safe JSONL line persisted to ~/.pro-memory/sync.log for background/CLI observability.
type SyncLogEntry struct {
	Timestamp  string `json:"ts"`
	Level      string `json:"level"` // info | warn | error
	Mode       string `json:"mode"`  // background | foreground
	ProjectKey string `json:"project_key,omitempty"`
	Project    string `json:"project,omitempty"`
	Kind       string `json:"kind,omitempty"` // parse_error | llm_error | low_signal_skip | batch_ok
	Messages   int    `json:"messages,omitempty"`
	Source     string `json:"source,omitempty"`
	CursorID   int64  `json:"cursor_id,omitempty"`
	Detail     string `json:"detail,omitempty"`
}

// FailureTarget identifies a batch across log rotation. Numeric queue IDs may
// be reused after a successful sync, and cursor IDs overlap between streams.
type FailureTarget struct {
	Source, ProjectKey string
	CursorID           int64
	Messages           int
}

// RecentFailureKinds is only used for explicit diagnostics. Logs may be
// rotated or incomplete, so callers must not infer a reason from a missing key.
func RecentFailureKinds(homeDir string) map[FailureTarget]string {
	out := make(map[FailureTarget]string)
	for _, name := range []string{syncLogFileName + ".1", syncLogFileName} {
		f, err := os.Open(filepath.Join(homeDir, name))
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(io.LimitReader(f, maxSyncLogBytes+64*1024))
		for scanner.Scan() {
			var e SyncLogEntry
			if json.Unmarshal(scanner.Bytes(), &e) != nil || e.Level != "error" ||
				e.Source == "" || e.CursorID <= 0 || e.ProjectKey == "" || e.Messages <= 0 {
				continue
			}
			// Never reflect log text or an unrecognized provider string in diagnostics.
			switch e.Kind {
			case "content_rejection", "context_length", "output_truncated", "parse_error", "llm_error", "quota_error",
				"outcome_unknown", "apply_failed", "authorization_revoked":
				out[FailureTarget{e.Source, e.ProjectKey, e.CursorID, e.Messages}] = e.Kind
			}
		}
		f.Close()
	}
	return out
}

// AppendSyncLog writes a single redacted JSONL record to ~/.pro-memory/sync.log with simple size rotation.
func AppendSyncLog(homeDir string, entry SyncLogEntry) {
	if strings.TrimSpace(homeDir) == "" {
		return
	}
	if entry.Timestamp == "" {
		entry.Timestamp = time.Now().Format(time.RFC3339)
	}
	if entry.Level == "" {
		entry.Level = "info"
	}
	entry.Detail = redact.Sanitize(entry.Detail)
	if runes := []rune(entry.Detail); len(runes) > 400 {
		entry.Detail = string(runes[:400]) + "…"
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return
	}
	path := filepath.Join(homeDir, syncLogFileName)
	if info, statErr := os.Stat(path); statErr == nil && info.Size() >= maxSyncLogBytes {
		backup := path + ".1"
		_ = os.Remove(backup)
		_ = os.Rename(path, backup)
	}
	if err := os.MkdirAll(homeDir, 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(line, '\n'))
}
