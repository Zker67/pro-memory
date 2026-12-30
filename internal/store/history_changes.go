package store

import (
	"context"
	"fmt"
	"strings"
)

// The history reader can miss many commits between runs. Keep one entry per
// message, including deleted rows, rather than replaying every intermediate edit.
// A new generation starts with a full read, so installation needs no backfill.
const historyClockTable = `
CREATE TABLE IF NOT EXISTS history_clock (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1),
 generation TEXT NOT NULL, rev INTEGER NOT NULL
);`

const historyChangeTables = `
CREATE TABLE IF NOT EXISTS history_changes (
 mid INTEGER PRIMARY KEY, rev INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS history_changes_rev ON history_changes(rev);
CREATE TABLE IF NOT EXISTS history_file_changes (
 file_key TEXT PRIMARY KEY, rev INTEGER NOT NULL
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS history_file_changes_rev ON history_file_changes(rev);`

// Mirror the archive and incomplete predicates in historyEvidence. A file
// checkpoint alone must never fan out to every message of a SQLite source.
const historyFileChanged = `OLD.file_key<>NEW.file_key
 OR (OLD.failed=1 OR OLD.stamp='partial')<>(NEW.failed=1 OR NEW.stamp='partial')
 OR (OLD.relative_path<>NEW.relative_path AND
  (instr('/'||lower(replace(OLD.relative_path,'\','/'))||'/','/archived_sessions/')>0)
  <>(instr('/'||lower(replace(NEW.relative_path,'\','/'))||'/','/archived_sessions/')>0))`

// Each rule selects the affected message IDs. Only transitions into or out
// of withdrawn/unassigned affect history. Keep status-only delivery claims
// off the body trigger, so they don't need to inspect long transcripts.
type historyChangeRule struct{ name, event, ids string }

var historyMessageRules = []historyChangeRule{
	{"message_insert", "INSERT ON native_messages", "SELECT NEW.id"},
	{"message_delete", "DELETE ON native_messages", "SELECT OLD.id"},
	{"message_edit", `UPDATE OF id,host,root,session,ts,cwd,role,body,subagent,message_id,parent,branch,owner ON native_messages
 WHEN OLD.id<>NEW.id OR OLD.host<>NEW.host OR OLD.root<>NEW.root OR OLD.session<>NEW.session
 OR OLD.ts<>NEW.ts OR OLD.cwd<>NEW.cwd OR OLD.role<>NEW.role OR OLD.body<>NEW.body
 OR OLD.subagent<>NEW.subagent OR OLD.message_id<>NEW.message_id OR OLD.parent<>NEW.parent
 OR OLD.branch<>NEW.branch OR OLD.owner<>NEW.owner`, "SELECT NEW.id UNION ALL SELECT OLD.id WHERE OLD.id<>NEW.id"},
	{"message_status", `UPDATE OF status ON native_messages WHEN OLD.status<>NEW.status
 AND (OLD.status IN ('withdrawn','unassigned') OR NEW.status IN ('withdrawn','unassigned'))`, "SELECT NEW.id"},
	{"origin_insert", "INSERT ON native_origins", "SELECT NEW.message_row"},
	{"origin_delete", "DELETE ON native_origins", "SELECT OLD.message_row"},
	{"origin_edit", `UPDATE ON native_origins WHEN OLD.hidden<>NEW.hidden
 OR OLD.file_key<>NEW.file_key OR OLD.message_row<>NEW.message_row`,
		"SELECT NEW.message_row UNION ALL SELECT OLD.message_row WHERE OLD.message_row<>NEW.message_row"},
}

// One file can own thousands of messages. Only record its key while the
// scanner holds the main writer, even when a multipart snapshot starts or ends.
var historyFileRules = []historyChangeRule{
	{"file_insert", "INSERT ON native_files WHEN EXISTS (SELECT 1 FROM native_origins WHERE file_key=NEW.file_key)",
		"SELECT NEW.file_key"},
	{"file_delete", "DELETE ON native_files WHEN EXISTS (SELECT 1 FROM native_origins WHERE file_key=OLD.file_key)",
		"SELECT OLD.file_key"},
	{"file_edit", "UPDATE OF file_key,relative_path,stamp,failed ON native_files WHEN (" + historyFileChanged +
		") AND EXISTS (SELECT 1 FROM native_origins WHERE file_key IN (OLD.file_key,NEW.file_key))",
		"SELECT NEW.file_key UNION ALL SELECT OLD.file_key WHERE OLD.file_key<>NEW.file_key"},
}

var historyTrackers = []struct {
	target string
	rules  []historyChangeRule
}{
	{"history_changes(mid,rev)", historyMessageRules},
	{"history_file_changes(file_key,rev)", historyFileRules},
}

var historyChangeCheck = func() string {
	names := []string{"history_clock", "history_changes", "history_changes_rev", "history_file_changes", "history_file_changes_rev"}
	for _, tracker := range historyTrackers {
		for _, rule := range tracker.rules {
			names = append(names, "history_track_"+rule.name)
		}
	}
	return fmt.Sprintf("SELECT count(*)=%d FROM main.sqlite_schema WHERE name IN ('%s')", len(names), strings.Join(names, "','"))
}()

// Only called by the scanner. Persistent triggers also capture changes from
// older writers and share the original transaction's rollback boundary.
func (s *Store) ensureHistoryTracking(ctx context.Context) error {
	var complete bool
	if err := s.db.QueryRowContext(ctx, historyChangeCheck).Scan(&complete); err != nil {
		return err
	}
	if complete {
		if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM history_clock WHERE singleton=1)").Scan(&complete); err != nil || complete {
			return err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A desktop scan and foreground sync can both reach first installation.
	// Recheck under the writer lock so a late installer cannot invalidate
	// a full build which the winning scanner has already started.
	if _, err := tx.ExecContext(ctx, historyClockTable+"UPDATE history_clock SET rev=rev WHERE 0"); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM history_clock WHERE singleton=1) AND (`+historyChangeCheck+`)`).Scan(&complete); err != nil || complete {
		return err
	}
	if _, err := tx.ExecContext(ctx, historyChangeTables); err != nil {
		return err
	}
	// Reinstalling a missing trigger invalidates any index built across the gap.
	if _, err := tx.ExecContext(ctx, `INSERT INTO history_clock(singleton,generation,rev)
 VALUES(1,lower(hex(randomblob(16))),max(coalesce((SELECT max(rev) FROM history_changes),0),
    coalesce((SELECT max(rev) FROM history_file_changes),0)))
 ON CONFLICT(singleton) DO UPDATE SET generation=excluded.generation,rev=max(rev,excluded.rev)`); err != nil {
		return err
	}
	for _, tracker := range historyTrackers {
		for _, rule := range tracker.rules {
			// Replace the entire rule set atomically if a table or trigger was
			// missing, including any older rules that tracked files per message.
			// Use an explicit UPSERT. An outer INSERT OR IGNORE (origins) would
			// otherwise override a trigger's INSERT OR REPLACE conflict policy.
			stmt := `DROP TRIGGER IF EXISTS history_track_` + rule.name + `;
 CREATE TRIGGER history_track_` + rule.name + ` AFTER ` + rule.event + `
 BEGIN
  UPDATE history_clock SET rev=rev+1 WHERE singleton=1;
  INSERT INTO ` + tracker.target + `
   SELECT ids.*, clock.rev FROM history_clock clock CROSS JOIN (` + rule.ids + `) ids WHERE clock.singleton=1
   ON CONFLICT DO UPDATE SET rev=excluded.rev;
 END;`
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
