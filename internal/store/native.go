package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
)

const mirrorIndexes = `CREATE INDEX IF NOT EXISTS native_mirror_owner ON native_messages(host, owner, message_id) WHERE owner<>'';
CREATE INDEX IF NOT EXISTS native_droid_turn ON native_messages(host,session,message_id) WHERE host='factory';`

const nativeSchema = `
CREATE TABLE IF NOT EXISTS native_files (
 file_key TEXT PRIMARY KEY, relative_path TEXT NOT NULL DEFAULT '', stamp TEXT NOT NULL DEFAULT '', offset INTEGER NOT NULL DEFAULT 0,
 state TEXT NOT NULL DEFAULT '', anchor TEXT NOT NULL DEFAULT '', revision INTEGER NOT NULL DEFAULT 0,
 failed INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS native_messages (
 id INTEGER PRIMARY KEY, uid TEXT NOT NULL UNIQUE, host TEXT NOT NULL, root TEXT NOT NULL DEFAULT '',
 session TEXT NOT NULL, ts INTEGER NOT NULL, cwd TEXT NOT NULL DEFAULT '',
 role TEXT NOT NULL DEFAULT '', body TEXT NOT NULL DEFAULT '', subagent INTEGER NOT NULL DEFAULT 0,
 message_id TEXT NOT NULL DEFAULT '', parent TEXT NOT NULL DEFAULT '', branch TEXT NOT NULL DEFAULT '',
 owner TEXT NOT NULL DEFAULT '', files TEXT NOT NULL DEFAULT '[]', status TEXT NOT NULL DEFAULT 'history',
 revision INTEGER NOT NULL DEFAULT 1, revised_at INTEGER NOT NULL DEFAULT 0,
 body_source TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS native_ready ON native_messages(status, ts, id);
CREATE INDEX IF NOT EXISTS native_sessions ON native_messages(host, session, ts);
` + mirrorIndexes + `
CREATE TABLE IF NOT EXISTS native_origins (
 file_key TEXT NOT NULL, message_row INTEGER NOT NULL REFERENCES native_messages(id) ON DELETE CASCADE,
 hidden INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(file_key,message_row)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS native_origin_hidden ON native_origins(message_row) WHERE hidden=1;
CREATE INDEX IF NOT EXISTS native_origin_message ON native_origins(message_row);
CREATE TABLE IF NOT EXISTS native_legacy (
 capture_id INTEGER PRIMARY KEY, uid TEXT UNIQUE NOT NULL
);
`

type NativeFile struct {
	Key, RelativePath, Stamp, State, Anchor string
	Offset, Revision                        int64
	Failed                                  bool
	// Non-nil only for a complete, authoritative snapshot, including an empty one.
	SnapshotUIDs          []string
	KiroSession, KiroRoot string
	// Only used during the current scan. Never persist IDs of private threads.
	AlmaRoot     string
	AlmaSessions []string
}
type NativeMessage struct {
	ID, Revision, TS                         int64
	UID, Host, Root, Session                 string
	CWD, Role, Body                          string
	MessageID, Parent, Branch, Owner, Status string
	Subagent                                 bool
	Files                                    []string
	preferredRoot                            string // Recheck a fallback selection when claiming it.
	mirrors                                  *mirrorFilter
}
type NativeHealth struct{ Files, Errors, Unassigned, Legacy, LastScan int64 }

// FreezeNativeClock is first-writer-wins across notification and sweep
// processes. This file-checkpoint boundary is independent of extraction.
func (s *Store) FreezeNativeClock(ctx context.Context, grant string, cutoff int64) (int64, error) {
	source := "native_clock_v1_" + grant
	raw, err := s.GetWatermark(source)
	if err != nil {
		return 0, err
	}
	if raw == "" {
		_, err := s.db.ExecContext(ctx, `INSERT INTO watermarks(source,cursor,updated_at)
			VALUES(?,?,unixepoch()) ON CONFLICT(source) DO NOTHING`, source, strconv.FormatInt(cutoff, 10))
		if err != nil {
			return 0, err
		}
		raw, err = s.GetWatermark(source)
		if err != nil {
			return 0, err
		}
	}
	return strconv.ParseInt(raw, 10, 64)
}

// Native scans own a single connection. NORMAL is the same WAL policy used
// at creation. Restore the prior setting before writing irreversible sync
// job claims on a reopened database. Transcript checkpoints are replayable.
func (s *Store) BeginNativeScan(ctx context.Context) (func() error, error) {
	// Older v12 stores lack this optional index. Install it only on the
	// background writer, never during a prompt or read-only history query.
	if _, err := s.db.ExecContext(ctx, mirrorIndexes); err != nil {
		return nil, err
	}
	var level int
	if err := s.db.QueryRowContext(ctx, "PRAGMA synchronous").Scan(&level); err != nil {
		return nil, err
	}
	if level <= 1 {
		return func() error { return nil }, nil
	}
	if _, err := s.db.ExecContext(ctx, "PRAGMA synchronous=NORMAL"); err != nil {
		return nil, err
	}
	return func() error {
		mode := "FULL"
		if level == 3 {
			mode = "EXTRA"
		}
		_, err := s.db.Exec("PRAGMA synchronous=" + mode)
		return err
	}, nil
}

// A sweep only needs to compare stamps for unchanged files. Avoid a new
// statement and an unmarshal of the parser cursor for every old transcript.
func (s *Store) NativeStamps(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT file_key,stamp FROM native_files WHERE failed=0 AND stamp!='partial'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]string)
	for rows.Next() {
		var key, stamp string
		if err := rows.Scan(&key, &stamp); err != nil {
			return nil, err
		}
		out[key] = stamp
	}
	return out, rows.Err()
}

// A chunk is durable before the parser has validated the whole snapshot.
// Check again at handoff because a scanner can start between fetch and stage.
// Faults leave the last checkpoint intact. A malformed later append must
// not quarantine turns that were already committed in a complete scan.
const nativeDispatchable = `status='pending' AND id NOT IN (` + hiddenNativeRows + `) AND NOT EXISTS (
 SELECT 1 FROM native_origins o JOIN native_files f ON f.file_key=o.file_key
 WHERE o.message_row=native_messages.id AND (f.stamp='partial' OR (f.failed=1 AND f.stamp='')))`

func (s *Store) NativeHealth() (h NativeHealth, err error) {
	err = s.db.QueryRow(`SELECT
 (SELECT count(*) FROM native_files WHERE stamp!=''),
 (SELECT count(*) FROM native_files WHERE failed=1),
 (SELECT count(*) FROM native_messages WHERE status='unassigned'),
 (SELECT count(*) FROM capture_queue c WHERE processed=0 AND NOT EXISTS (SELECT 1 FROM native_legacy l WHERE l.capture_id=c.id)),
 coalesce((SELECT cursor FROM watermarks WHERE source='native_scan'),0)`).Scan(&h.Files, &h.Errors, &h.Unassigned, &h.Legacy, &h.LastScan)
	return
}

// NativeSessions keeps one ID per active directory so callers can detect
// collisions between accounts before attributing session-only Hook evidence.
func (s *Store) NativeSessions(ctx context.Context, since time.Time, roots map[string]string) (map[string][]string, error) {
	scope, args := nativeScope(roots)
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT host,session FROM native_messages
 WHERE `+scope+` AND ts>=? AND subagent=0 AND `+historyVisible+`
 ORDER BY host,session`, append(args, since.Unix())...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var h, id string
		if err := rows.Scan(&h, &id); err != nil {
			return nil, err
		}
		out[h] = append(out[h], id)
	}
	return out, rows.Err()
}

func (s *Store) NativePending() (int64, error) {
	var n int64
	err := s.db.QueryRow(`SELECT count(*) FROM native_messages WHERE ` + nativeDispatchable).Scan(&n)
	return n, err
}

func (s *Store) ListNativePending(limit int) ([]PendingCapture, error) {
	return s.listNativePending(limit, "1", nil)
}

func (s *Store) ListNativePendingFor(roots map[string]string, limit int, rules ...config.FolderRule) ([]PendingCapture, error) {
	scope, args, err := s.pendingScope(roots, rules)
	if err != nil {
		return nil, err
	}
	return s.listNativePending(limit, scope, args)
}

func (s *Store) listNativePending(limit int, scope string, args []any) ([]PendingCapture, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.db.Query(`SELECT id,host,cwd,role,body,ts FROM native_messages WHERE `+nativeDispatchable+` AND `+scope+` ORDER BY ts DESC,id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PendingCapture
	for rows.Next() {
		var c PendingCapture
		var cwd string
		if err := rows.Scan(&c.ID, &c.Host, &cwd, &c.Role, &c.Text, &c.CreatedAt); err != nil {
			return nil, err
		}
		p := project.Resolve(cwd)
		c.ProjectName, c.ProjectKey = p.Name, p.Key
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) NativeProgress(ctx context.Context, key string) (NativeFile, error) {
	f := NativeFile{Key: key}
	err := s.db.QueryRowContext(ctx, `SELECT relative_path,stamp,offset,state,anchor,revision,failed FROM native_files WHERE file_key=?`, key).Scan(&f.RelativePath, &f.Stamp, &f.Offset, &f.State, &f.Anchor, &f.Revision, &f.Failed)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return f, err
}

func (s *Store) NativeFault(ctx context.Context, key string, failed bool) error {
	if !failed {
		_, err := s.db.ExecContext(ctx, `DELETE FROM native_files WHERE file_key=? AND failed=1 AND stamp=''`, key)
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO native_files(file_key,failed) VALUES(?,1)
 ON CONFLICT(file_key) DO UPDATE SET failed=1 WHERE failed=0`, key)
	return err
}

var ErrNativeConflict = errors.New("native progress changed during scan")

func nativeScope(roots map[string]string) (string, []any) {
	var parts []string
	var args []any
	for host, root := range roots {
		parts = append(parts, "(host=? AND root=?)")
		args = append(args, host, root)
	}
	if len(parts) == 0 {
		return "0", nil
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

func (s *Store) NativePendingFor(roots map[string]string, rules ...config.FolderRule) (int64, error) {
	scope, args, err := s.pendingScope(roots, rules)
	if err != nil {
		return 0, err
	}
	var n int64
	err = s.db.QueryRow(`SELECT count(*) FROM native_messages WHERE `+nativeDispatchable+` AND `+scope, args...).Scan(&n)
	return n, err
}

func (s *Store) NativeBatch(roots map[string]string, limit, grace int, rules ...config.FolderRule) ([]NativeMessage, error) {
	scope, args, err := s.pendingScope(roots, rules)
	if err != nil {
		return nil, err
	}
	cutoff := time.Now().Unix() - int64(grace)
	args = append(args, cutoff, cutoff, limit)
	rows, err := s.db.Query(`SELECT id,revision,host,root,session,ts,cwd,role,body,files,subagent FROM native_messages
 WHERE `+nativeDispatchable+` AND `+scope+` AND ts<=? AND revised_at<=? ORDER BY ts,id LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NativeMessage
	mirrors := compileMirrors(roots)
	for rows.Next() {
		var m NativeMessage
		var files string
		if err := rows.Scan(&m.ID, &m.Revision, &m.Host, &m.Root, &m.Session, &m.TS, &m.CWD, &m.Role, &m.Body, &files, &m.Subagent); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(files), &m.Files); err != nil {
			return nil, err
		}
		if peer, fallback := counterpart(m.Host); fallback {
			m.preferredRoot = roots[peer]
		}
		m.mirrors = mirrors[accountFamily(m.Host)]
		out = append(out, m)
	}
	return out, rows.Err()
}

// StageNativeJobs also consumes rows removed by the normal signal filters.
// In particular an empty batch must never keep the automatic worker busy.
func (s *Store) StageNativeJobs(jobs []SyncJob, batch []NativeMessage) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, m := range batch {
		status := "queued"
		if m.Status == "filtered" {
			status = "filtered"
		}
		eligible := nativeDispatchable
		if kiloMigration(m) {
			eligible += ` AND NOT EXISTS (SELECT 1 FROM native_messages p WHERE ` + kiloPeer + ` AND p.status IN ('queued','filtered'))`
		}
		bind := []any{status, m.ID, m.Revision}
		if filter := m.mirrors; filter != nil {
			eligible += filter.clause
			bind = append(bind, filter.args...)
		}
		if peer, fallback := counterpart(m.Host); peer != "" {
			if fallback && m.preferredRoot != "" {
				eligible += " AND " + noPreferredSession
				bind = append(bind, peer, m.preferredRoot)
			}
			eligible += " AND " + noClaimedMirror
			bind = append(bind, peer)
		}
		res, err := tx.Exec(`UPDATE native_messages SET status=? WHERE id=? AND revision=? AND `+eligible, bind...)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrNativeConflict
		}
	}
	if err := insertSyncJobs(tx, jobs); err != nil {
		return err
	}
	return tx.Commit()
}
