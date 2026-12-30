package nativememory

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/localdb"
)

const maxDatabase = 256 << 20

// SQLite also opens its own adjacent files. Check the entire file family,
// including hard links, before handing the path to the read-only adapter.
func checkDatabase(path string) error {
	var total int64
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		info, err := os.Lstat(path + suffix)
		if suffix != "" && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || linked(info) {
			return errGrant
		}
		if info.Size() > maxDatabase-total {
			return errLarge
		}
		total += info.Size()
		f, err := os.Open(path + suffix)
		if err != nil {
			return errGrant
		}
		opened, err := f.Stat()
		ok := err == nil && os.SameFile(opened, info) && singleLink(f)
		f.Close()
		if !ok {
			return errGrant
		}
	}
	return nil
}

// Both native SQLite readers use the same read-only snapshot and link checks.
func withMemoryDB(ctx context.Context, g Grant, s *selection) error {
	before, err := localStat(g.Path)
	if err != nil {
		return errGrant
	}
	err = localdb.ReadOnly(ctx, g.Path, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "PRAGMA trusted_schema=OFF; PRAGMA query_only=ON"); err != nil {
			return err
		}
		if g.Agent == "alma" {
			return almaMemories(ctx, g, s, tx)
		}
		if g.Agent != "codex" {
			return errSource
		}
		var known bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema
			WHERE type='table' AND name='stage1_outputs' AND upper(sql) LIKE 'CREATE TABLE %')`).Scan(&known); err != nil || !known {
			return errSource
		}
		if err := tx.QueryRowContext(ctx, `SELECT count(*)=5 FROM pragma_table_xinfo('stage1_outputs')
			WHERE hidden=0 AND name IN ('thread_id','rollout_slug','rollout_summary','raw_memory','generated_at')`).Scan(&known); err != nil || !known {
			return errSource
		}
		if s == nil {
			return nil
		}
		return s.threads(ctx, g, tx)
	})
	if err != nil {
		return err
	}
	after, err := localStat(g.Path)
	if err != nil || !os.SameFile(before, after) {
		return errGrant
	}
	return checkDatabase(g.Path)
}

const threadColumns = `typeof(thread_id)='text' AND octet_length(thread_id) BETWEEN 1 AND 512
	AND typeof(raw_memory) IN ('null','text') AND typeof(rollout_summary) IN ('null','text')`
const threadBytes = `coalesce(octet_length(rollout_summary),0)+coalesce(octet_length(raw_memory),0)`
const eligibleThread = threadColumns + " AND " + threadBytes + " > 0"

// threadBounds selects the batch from lengths alone. The second query reads
// exactly that range in the same transaction, without loading even one body
// beyond the byte budget. The result order can then differ from scan order.
func (s *selection) threadBounds(ctx context.Context, g Grant, tx *sql.Tx) (first, last string, err error) {
	if s.ref != "" {
		// nm1_ references deliberately do not disclose a native thread ID.
		// Match the opaque key using only IDs, with constant memory, including
		// those past the first inventory page. Never load unrelated bodies.
		rows, err := tx.QueryContext(ctx, `SELECT thread_id FROM stage1_outputs
			WHERE typeof(thread_id)='text' AND octet_length(thread_id) BETWEEN 1 AND 512`)
		if err != nil {
			return "", "", err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return "", "", err
			}
			if g.reference(id) == s.ref {
				return id, id, nil
			}
		}
		return "", "", rows.Err()
	}

	rows, err := tx.QueryContext(ctx, `SELECT thread_id,`+threadBytes+` FROM stage1_outputs WHERE `+eligibleThread+`
		ORDER BY thread_id COLLATE BINARY LIMIT ? OFFSET ?`, maxEntries+1, s.scanOffset)
	if err != nil {
		return "", "", err
	}
	defer rows.Close()
	count, remaining := 0, int64(maxSearch)
	for rows.Next() {
		var id string
		var size int64
		if err := rows.Scan(&id, &size); err != nil {
			return "", "", err
		}
		if id == last || strings.ContainsAny(id, "\x00\r\n") {
			return "", "", errSource
		}
		// Individually oversized records are reported as skipped by threads;
		// they must not cause a zero-length scan window or a stuck cursor.
		if count == maxEntries || s.term != "" && size <= maxDocument && size > remaining {
			if err := rows.Close(); err != nil {
				return "", "", err
			}
			s.nextScanOffset = s.scanOffset + count
			err = tx.QueryRowContext(ctx, `SELECT count(*) FROM stage1_outputs WHERE `+eligibleThread+
				` AND thread_id COLLATE BINARY > ?`, last).Scan(&s.skipped)
			return first, last, err
		}
		if size <= maxDocument {
			remaining -= size
		}
		if count == 0 {
			first = id
		}
		last = id
		count++
	}
	return first, last, rows.Err()
}

func (s *selection) threads(ctx context.Context, g Grant, tx *sql.Tx) error {
	first, last, err := s.threadBounds(ctx, g, tx)
	if err != nil || first == "" {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT thread_id,
		CASE WHEN typeof(rollout_slug)='text' AND octet_length(rollout_slug)<=512 THEN rollout_slug END,
		CASE WHEN octet_length(generated_at)<=64 THEN generated_at END,
		coalesce(octet_length(rollout_summary),0), coalesce(octet_length(raw_memory),0),
		CASE WHEN ?1 AND `+threadBytes+` <= ?2 THEN rollout_summary END,
		CASE WHEN ?1 AND `+threadBytes+` <= ?2 THEN raw_memory END
		FROM stage1_outputs WHERE `+eligibleThread+` AND thread_id COLLATE BINARY BETWEEN ?3 AND ?4
		LIMIT ?5`, s.term != "" || s.ref != "", maxDocument, first, last, maxEntries+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return err
		}
		var id string
		var slug, generated, summary, raw sql.NullString
		var n, m int64
		if err := rows.Scan(&id, &slug, &generated, &n, &m, &summary, &raw); err != nil {
			return err
		}
		if seen[id] || strings.ContainsAny(id, "\x00\r\n") {
			return errSource
		}
		seen[id] = true
		if len(seen) > maxEntries {
			return errLarge
		}
		if n+m > maxDocument {
			s.skipped++
			continue
		}
		kind := "memory"
		if n > 0 {
			kind = "summary"
		}
		title := strings.ReplaceAll(slug.String, id, "")
		if strings.TrimSpace(title) == "" {
			title = "Codex 线程记忆"
		}
		item := g.item(id, kind, title, generatedAt(generated.String))
		if s.ref != "" {
			item.threadKey = id
		}
		item.placeholder = title == "Codex 线程记忆" || item.Title == "原生记忆"
		if n > 0 && m > 0 {
			item.HasMemory = true
			// The driver returns UTF-8 even when SQLite's storage encoding
			// differs. Metadata-only queries deliberately return no text.
			item.summaryBytes = len(summary.String)
		}
		item.dedupe = g.localKey(g.Path, id)
		if s.term != "" {
			// Never fetch both bodies for a metadata-only inventory. During
			// search, merge migrated records only on exact ID and content.
			h := sha256.New()
			for _, field := range []string{id, summary.String, raw.String} {
				h.Write([]byte(field))
				h.Write([]byte{0})
			}
			item.dedupe = "codex:" + hex.EncodeToString(h.Sum(nil))
		}
		if err := s.consider(item, n+m, func() (string, error) {
			return threadBody(summary.String, raw.String), nil
		}); err != nil {
			return err
		}
	}
	return rows.Err()
}

const summaryHeading = "## 会话摘要\n\n"
const memoryHeading = "\n\n## 原生记忆\n\n"

func threadBody(summary, raw string) string {
	if summary == "" {
		return raw
	}
	if raw == "" {
		return summary
	}
	return summaryHeading + summary + memoryHeading + raw
}

func generatedAt(value string) int64 {
	if t, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return t.Unix()
	}
	if ts, err := strconv.ParseFloat(value, 64); err == nil && ts > 0 && ts < 1e16 {
		for ts >= 1e11 {
			ts /= 1000
		}
		return int64(ts)
	}
	return 0
}
