package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/Zker67/pro-memory/internal/config"
)

// The unit of removal is an entire session from one account. A single
// pending, claimed, incomplete, saved or cited message protects the session.
type HistoryClearPlan struct {
	Sessions  int    `json:"sessions"`
	Messages  int    `json:"messages"`
	Protected int    `json:"protected_sessions"`
	Token     string `json:"token,omitempty"`
}

var ErrHistoryClearChanged = errors.New("可清理范围已变化或确认码无效，请重新预览")
var ErrHistoryClearIndex = errors.New("历史已清理，旧索引已失效。未能更新本地索引，请关闭占用后重新补扫")

func (s *Store) PreviewHistoryClear(ctx context.Context, roots map[string]string, agent string) (HistoryClearPlan, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return HistoryClearPlan{}, err
	}
	defer tx.Rollback()
	plan, _, err := s.historyClearSelection(ctx, tx, roots, agent)
	return plan, err
}

func (s *Store) historyClearSelection(ctx context.Context, tx *sql.Tx, roots map[string]string, agent string) (HistoryClearPlan, []int64, error) {
	var plan HistoryClearPlan
	var schema int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&schema); err != nil {
		return plan, nil, err
	}
	if schema != currentSchemaVersion {
		return plan, nil, ErrHistoryUnavailable
	}
	grants := historyGrants(roots, agent)
	if len(grants) == 0 {
		return plan, nil, ErrHistoryUnavailable
	}
	var proposals, extraction bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='shared_proposals'),
 EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='extraction_turns')`).Scan(&proposals, &extraction); err != nil {
		return plan, nil, err
	}
	eligible := `status='history' AND role IN ('user','assistant')
 AND NOT EXISTS(SELECT 1 FROM history_flags f WHERE f.host=m.host AND f.root=m.root AND f.session=m.session AND (f.favorite OR f.pinned))
 AND NOT EXISTS(SELECT 1 FROM native_origins o JOIN native_files f ON f.file_key=o.file_key WHERE o.message_row=m.id
  AND (o.hidden<>0 OR f.failed<>0 OR f.stamp IN ('','partial')))`
	if proposals {
		eligible += ` AND m.id NOT IN (SELECT message_id FROM shared_proposals WHERE message_id>0)`
	}
	if extraction {
		eligible += ` AND m.id NOT IN (SELECT message_id FROM extraction_turns)`
	}
	mirrors, err := historyClearMirrors(ctx, tx, grants)
	if err != nil {
		return plan, nil, err
	}
	scope, args := nativeScope(grants)
	rows, err := tx.QueryContext(ctx, `SELECT host,root,session,id,uid,revision,`+historyVisible+`,`+eligible+`
 FROM native_messages m WHERE session<>'' AND `+scope+` ORDER BY host,root,session,id`, args...)
	if err != nil {
		return plan, nil, err
	}
	defer rows.Close()
	hash := sha256.New()
	enc := json.NewEncoder(hash)
	if err := enc.Encode([]any{s.homeDir, agent, grants}); err != nil {
		return plan, nil, err
	}
	var ids []int64
	var prev [3]string
	var protected, visible bool
	start := 0
	finish := func() {
		if prev[2] == "" {
			return
		}
		if protected {
			ids = ids[:start]
			if visible {
				plan.Protected++
			}
		} else {
			plan.Sessions++
		}
	}
	for rows.Next() {
		var key [3]string
		var id, rev int64
		var uid string
		var allowed, shown bool
		if err := rows.Scan(&key[0], &key[1], &key[2], &id, &uid, &rev, &shown, &allowed); err != nil {
			return HistoryClearPlan{}, nil, err
		}
		if key != prev {
			finish()
			start, protected, visible, prev = len(ids), false, false, key
			if err := enc.Encode(key); err != nil {
				return HistoryClearPlan{}, nil, err
			}
		}
		allowed = allowed && !mirrors[key]
		if err := enc.Encode([]any{id, uid, rev, allowed}); err != nil {
			return HistoryClearPlan{}, nil, err
		}
		visible = visible || shown
		protected = protected || !allowed || !shown
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return HistoryClearPlan{}, nil, err
	}
	finish()
	plan.Messages = len(ids)
	if len(ids) > 0 {
		plan.Token = hex.EncodeToString(hash.Sum(nil)[:16])
	}
	return plan, ids, nil
}

// A stale snapshot is rejected before any committed change. A concurrent
// writer after validation also causes SQLite to reject the stale transaction.
func (s *Store) ClearHistory(ctx context.Context, roots map[string]string, agent, token string) (HistoryClearPlan, error) {
	var empty HistoryClearPlan
	if token == "" {
		return empty, ErrHistoryClearChanged
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	plan, ids, err := s.historyClearSelection(ctx, tx, roots, agent)
	if err != nil {
		return empty, err
	}
	if plan.Token != token {
		return empty, ErrHistoryClearChanged
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return empty, err
	}
	const targets = "SELECT value FROM json_each(?)"
	const sessions = "SELECT DISTINCT host,root,session FROM native_messages WHERE id IN (" + targets + ")"
	if err := reserveHistoryAliases(ctx, tx, string(raw), roots); err != nil {
		return empty, err
	}
	if err := deleteHistoryHeaders(ctx, tx, sessions, string(raw)); err != nil {
		return empty, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM history_flags WHERE (host,root,session) IN (`+sessions+`)`, string(raw)); err != nil {
		return empty, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM native_origins WHERE message_row IN (`+targets+`)`, string(raw)); err != nil {
		return empty, err
	}
	// Keep the occupied row ID and stable message UID. Replays cannot reclaim
	// it or attach an old message citation to unrelated new text.
	res, err := tx.ExecContext(ctx, `UPDATE native_messages SET host='',root='',session='',ts=0,cwd='',role='',body='',subagent=0,
 message_id='',parent='',branch='',owner='',files='[]',status='cleared',revision=revision+1,revised_at=0,body_source=''
 WHERE status='history' AND id IN (`+targets+`)`, string(raw))
	if err != nil {
		return empty, err
	}
	if n, err := res.RowsAffected(); err != nil || n != int64(len(ids)) {
		return empty, ErrHistoryClearChanged
	}
	if err := tx.Commit(); err != nil {
		return empty, err
	}
	plan.Token = ""
	// Do not create a cache just to clear it. Existing change tracking blocks
	// use of the old cache immediately even when refresh has to be retried.
	if _, err := os.Lstat(filepath.Join(s.homeDir, historyCacheName)); !errors.Is(err, os.ErrNotExist) {
		if err != nil || s.RefreshHistoryIndex(ctx) != nil {
			return plan, ErrHistoryClearIndex
		}
	}
	return plan, nil
}

// A grant change must never let us clear a previously indexed copy that
// belongs to a different grant. Only check for its existence, not its text.
func historyClearMirrors(ctx context.Context, tx *sql.Tx, grants map[string]string) (map[[3]string]bool, error) {
	protected := make(map[[3]string]bool)
	for host, root := range grants {
		other := historyAlternateGrant(host, root)
		if other == "" {
			continue
		}
		rows, err := tx.QueryContext(ctx, `SELECT DISTINCT session FROM native_messages WHERE host=? AND root=? AND session<>''`, other, root)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var session string
			if err := rows.Scan(&session); err != nil {
				rows.Close()
				return nil, err
			}
			protected[[3]string{host, root, session}] = true
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return protected, nil
}

func historyAlternateGrant(host, root string) string {
	base := config.SourceBase(host)
	if !config.SupportsExtraRoots(base) {
		return ""
	}
	if host == base {
		return config.SourceGrantID(base, root)
	}
	return base
}

// The file cursor and UID both include the grant, so swapping the slot
// replays the file. Reserve only the same directory's other UID. Any
// conflict aborts the clear instead of overwriting an existing record.
func reserveHistoryAliases(ctx context.Context, tx *sql.Tx, targets string, grants map[string]string) error {
	others := map[string]string{}
	for host, root := range grants {
		if other := historyAlternateGrant(host, root); other != "" {
			others[host] = other
		}
	}
	if len(others) == 0 {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT host,root,session,branch,message_id,role FROM native_messages WHERE id IN (SELECT value FROM json_each(?))`, targets)
	if err != nil {
		return err
	}
	defer rows.Close()
	var aliases []string
	for rows.Next() {
		var host, root, session, branch, id, role string
		if err := rows.Scan(&host, &root, &session, &branch, &id, &role); err != nil {
			return err
		}
		if other := others[host]; other != "" {
			aliases = append(aliases, config.NativeMessageUID(other, config.SourceRootIdentity(root), session, branch, id, role))
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(aliases) == 0 {
		return nil
	}
	raw, err := json.Marshal(aliases)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO native_messages(uid,host,session,ts,status)
 SELECT value,'','',0,'cleared' FROM json_each(?)`, string(raw))
	return err
}
