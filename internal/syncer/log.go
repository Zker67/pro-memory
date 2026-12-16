package syncer

import (
	"encoding/json"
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
