package nativememory

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Zker67/pro-memory/internal/localdb"
)

var codexRolloutLocation = regexp.MustCompile(`^[0-9]{4}/[0-9]{2}/[0-9]{2}/rollout-[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}-[0-9]{2}-[0-9]{2}-[0-9a-fA-F-]{36}[.]jsonl$`)

// A Desktop rollout can select v2 per launch even when a standalone CLI
// would default to v1. Only an explicitly authorized, full Codex profile
// permits inspecting the indexed launch envelope. Never widen a sessions-only
// authorization to read the parent database.
func codexDesktopStore(ctx context.Context, base string, in DiscoveryInput) string {
	authorized := false
	for _, root := range in.CodexHistoryRoots {
		if sameNativePath(root, base) {
			authorized = true
			break
		}
	}
	if !authorized || !safeBase(base) || ctx.Err() != nil {
		return ""
	}
	db := filepath.Join(base, "state_5.sqlite")
	info, err := localStat(db)
	if err != nil || checkDatabase(db) != nil {
		return ""
	}
	var id, path, version string
	err = localdb.ReadOnly(ctx, db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "PRAGMA trusted_schema=OFF; PRAGMA query_only=ON"); err != nil {
			return err
		}
		var table bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='threads' AND upper(sql) LIKE 'CREATE TABLE %')").Scan(&table); err != nil || !table {
			return errGrant
		}
		return tx.QueryRowContext(ctx, `SELECT id,rollout_path,cli_version FROM threads
			WHERE originator='Codex Desktop' AND source='vscode' AND archived=0
			AND length(id)=36 AND length(rollout_path)<=4096 AND length(cli_version) BETWEEN 1 AND 80
			ORDER BY created_at DESC, id DESC LIMIT 1`).Scan(&id, &path, &version)
	})
	after, statErr := localStat(db)
	if err != nil || statErr != nil || !os.SameFile(info, after) || checkDatabase(db) != nil || ctx.Err() != nil {
		return ""
	}
	if in.Home == "" {
		if runtimeVersion := os.Getenv("CODEX_VERSION"); runtimeVersion != "" && runtimeVersion != version {
			return ""
		}
	}
	rel, err := filepath.Rel(filepath.Join(base, "sessions"), path)
	// This is an authorized history index lookup, never a grant. Constrain
	// the relative path to the client's dated session layout and exact ID.
	if err != nil || !filepath.IsLocal(rel) || filepath.Clean(path) != path ||
		!codexRolloutLocation.MatchString(filepath.ToSlash(rel)) || !strings.HasSuffix(path, "-"+id+".jsonl") {
		return ""
	}
	before, err := localStat(path)
	if err != nil || !before.Mode().IsRegular() {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	live, err := f.Stat()
	if err != nil || !os.SameFile(before, live) || !singleLink(f) {
		return ""
	}
	dir := codexLaunchHeader(f, base, id, version)
	end, err := localStat(path)
	if err != nil || !os.SameFile(live, end) {
		return ""
	}
	return dir
}

// Bind the host's own pre-user marker to the catalog ID, CLI version and
// exact profile. Do not use user text, summaries, assistant replies or paths
// from a different profile. The only possible outputs are two fixed names.
func codexLaunchHeader(r io.Reader, base, id, version string) string {
	sc := bufio.NewScanner(io.LimitReader(r, 512<<10))
	sc.Buffer(make([]byte, 32<<10), 256<<10)
	for n := 0; n < 8 && sc.Scan(); n++ {
		var rec struct {
			Type    string
			Payload struct {
				ID, Type, Role, Originator, Source string
				CLI                                string `json:"cli_version"`
				Fork                               string `json:"forked_from_id"`
				Parent                             string `json:"parent_thread_id"`
				Content                            json.RawMessage
			}
		}
		if json.Unmarshal(sc.Bytes(), &rec) != nil {
			return ""
		}
		p := rec.Payload
		if n == 0 {
			if rec.Type != "session_meta" || p.ID != id || p.CLI != version || p.Originator != "Codex Desktop" || p.Source != "vscode" || p.Fork != "" || p.Parent != "" {
				return ""
			}
			continue
		}
		if rec.Type == "event_msg" && p.Type == "task_started" {
			continue
		}
		if rec.Type != "response_item" || p.Role != "developer" {
			return ""
		}
		if p.Type == "additional_tools" {
			continue
		}
		var content []struct{ Type, Text string }
		if p.Type != "message" || json.Unmarshal(p.Content, &content) != nil {
			return ""
		}
		for _, part := range content {
			if part.Type != "input_text" || !(strings.HasPrefix(part.Text, "## Memory\n") || strings.HasPrefix(part.Text, "## Memory\r\n")) {
				continue
			}
			header, _, ok := strings.Cut(part.Text, "MEMORY_SUMMARY BEGINS")
			if !ok {
				return ""
			}
			header = strings.ReplaceAll(header, "\\", "/")
			found := ""
			for _, dir := range []string{"memories", "memories_v2"} {
				root := filepath.ToSlash(filepath.Join(base, dir))
				if strings.Contains(header, "`"+root+"/rollout_summaries/`") && strings.Contains(header, "`"+root+"/extensions/ad_hoc/notes/`") {
					if found != "" {
						return ""
					}
					found = dir
				}
			}
			return found
		}
	}
	return ""
}
