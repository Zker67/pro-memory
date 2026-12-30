package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// The cache is disposable. Its writer never runs on the hook's WAL. A read
// uses the cache only if the identity AND change sequence match its snapshot.
const historyCacheName = "history-search-v1.db"
const historyManifestDDL = `CREATE TABLE IF NOT EXISTS manifest(
 singleton INTEGER PRIMARY KEY, generation TEXT NOT NULL, rev INTEGER NOT NULL
);`
const historyCacheDDL = `
CREATE TABLE IF NOT EXISTS parts(
 id INTEGER PRIMARY KEY,host TEXT NOT NULL,root TEXT NOT NULL,session TEXT NOT NULL,dir TEXT NOT NULL,
 ref TEXT NOT NULL UNIQUE, first_ts INTEGER,last_ts INTEGER,latest INTEGER,n INTEGER,archived INTEGER,
 incomplete INTEGER,nonempty INTEGER,
 UNIQUE(host,root,session,dir)
);
CREATE TABLE IF NOT EXISTS turns(
 mid INTEGER PRIMARY KEY,part INTEGER NOT NULL,ts INTEGER NOT NULL,archived INTEGER NOT NULL,
 incomplete INTEGER NOT NULL,nonempty INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS by_part ON turns(part,ts,mid);
CREATE VIRTUAL TABLE IF NOT EXISTS grams USING fts5(terms,tokenize='ascii',content='',contentless_delete=1,detail=none);
`

// HistoryRef names one projection and grants no authority to read it.
func HistoryRef(host, root, session, dir string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{host, root, session, dir}, "\x00")))
	return "h1_" + hex.EncodeToString(sum[:16])
}

func (s *Store) RefreshHistoryIndex(ctx context.Context) error {
	if err := s.ensureHistoryTracking(ctx); err != nil {
		return err
	}
	path := filepath.Join(s.homeDir, historyCacheName)
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return ErrHistoryUnavailable
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.ExecContext(ctx, `PRAGMA busy_timeout=300; PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL; PRAGMA cache_size=-24576;`); err != nil {
		return err
	}
	dst, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer dst.Rollback()
	// Take the cache writer before the source snapshot. A competing rebuilder
	// cannot publish an older checkpoint after a more recent refresh.
	if _, err = dst.ExecContext(ctx, historyManifestDDL+"UPDATE manifest SET rev=rev WHERE 0"); err != nil {
		return err
	}
	// A surviving manifest cannot vouch for freshly recreated tables. Publish
	// schema repair and its full replacement snapshot in the same transaction.
	var complete bool
	if err = dst.QueryRowContext(ctx, `SELECT count(*)=4 FROM sqlite_schema
 WHERE (type='table' AND name IN ('parts','turns','grams')) OR (type='index' AND name='by_part')`).Scan(&complete); err != nil {
		return err
	}
	if !complete {
		if _, err = dst.ExecContext(ctx, historyCacheDDL); err != nil {
			return err
		}
	}
	// This optional order index contains no message text. Add it to existing
	// caches on the next normal refresh without replaying any history.
	if _, err = dst.ExecContext(ctx, "CREATE INDEX IF NOT EXISTS by_activity ON parts(last_ts DESC, latest DESC)"); err != nil {
		return err
	}
	src, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer src.Rollback()
	var generation, prev string
	var rev, last int64
	if err = src.QueryRowContext(ctx, "SELECT generation,rev FROM history_clock WHERE singleton=1").Scan(&generation, &rev); err != nil {
		return err
	}
	err = dst.QueryRowContext(ctx, "SELECT generation,rev FROM manifest WHERE singleton=1").Scan(&prev, &last)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	full := !complete || generation != prev || last > rev
	if !full && last == rev {
		return dst.Commit()
	}
	if full {
		if _, err = dst.ExecContext(ctx, `DELETE FROM parts; DELETE FROM turns; INSERT INTO grams(grams) VALUES('delete-all')`); err != nil {
			return err
		}
	}
	if err = refreshTurns(ctx, src, dst, full, last); err != nil {
		return err
	}
	if _, err = dst.ExecContext(ctx, "INSERT OR REPLACE INTO manifest VALUES(1,?,?)", generation, rev); err != nil {
		return err
	}
	return dst.Commit()
}

// File status is evaluated for every origin of a changed message, including
// healthy mirrors that mask another file's partial or failed snapshot.
const historyFileState = `
 EXISTS (SELECT 1 FROM native_origins o JOIN native_files f USING(file_key) WHERE o.message_row=m.id AND o.hidden=0
 AND instr('/'||lower(replace(f.relative_path,'\','/'))||'/','/archived_sessions/')>0),
 EXISTS (SELECT 1 FROM native_origins o JOIN native_files f USING(file_key) WHERE o.message_row=m.id AND o.hidden=0
 AND (f.stamp='partial' OR f.failed=1))
 AND NOT EXISTS (SELECT 1 FROM native_origins o JOIN native_files f USING(file_key) WHERE o.message_row=m.id AND o.hidden=0
 AND f.stamp<>'partial' AND f.failed=0)`

const cacheTurns = `
SELECT m.id,m.host,m.root,m.session,` + historyProject + `,m.ts,m.body,` + historyFileState +
	` FROM native_messages m WHERE ` + historyVisible

// Resolve file-only changes outside the main write transaction. A completed
// multipart scan often has the same final state as the previous snapshot.
// Never fetch the body or touch the text index for these messages.
func refreshHistoryFileState(ctx context.Context, src, dst *sql.Tx, last int64) error {
	rows, err := src.QueryContext(ctx, `WITH affected AS (
 SELECT DISTINCT o.message_row id FROM history_file_changes c
 CROSS JOIN native_origins o ON o.file_key=c.file_key
 WHERE c.rev>? AND o.hidden=0
)
SELECT m.id,`+historyFileState+` FROM affected m WHERE NOT EXISTS (
 SELECT 1 FROM history_changes h WHERE h.mid=m.id AND h.rev>?)`, last, last)
	if err != nil {
		return err
	}
	defer rows.Close()
	update, err := dst.PrepareContext(ctx, `UPDATE turns SET archived=?1,incomplete=?2
 WHERE mid=?3 AND (archived<>?1 OR incomplete<>?2) RETURNING part`)
	if err != nil {
		return err
	}
	defer update.Close()
	touch, err := dst.PrepareContext(ctx, "INSERT OR IGNORE INTO touched VALUES(?)")
	if err != nil {
		return err
	}
	defer touch.Close()
	for rows.Next() {
		var mid, part int64
		var archived, incomplete bool
		if err := rows.Scan(&mid, &archived, &incomplete); err != nil {
			return err
		}
		err := update.QueryRowContext(ctx, archived, incomplete, mid).Scan(&part)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if _, err := touch.ExecContext(ctx, part); err != nil {
			return err
		}
	}
	return rows.Err()
}

func refreshTurns(ctx context.Context, src, dst *sql.Tx, full bool, last int64) error {
	query := cacheTurns
	var args []any
	if _, err := dst.ExecContext(ctx, "CREATE TEMP TABLE touched(part INTEGER PRIMARY KEY)"); err != nil {
		return err
	}
	if !full {
		if err := refreshHistoryFileState(ctx, src, dst, last); err != nil {
			return err
		}
		query += " AND m.id IN (SELECT mid FROM history_changes WHERE rev>?)"
		args = []any{last}
		// A row may move between directories, lose its last visible origin or
		// disappear entirely. Recompute both its old and its new projection.
		rows, err := src.QueryContext(ctx, "SELECT mid FROM history_changes WHERE rev>?", last)
		if err != nil {
			return err
		}
		if _, err = dst.ExecContext(ctx, "CREATE TEMP TABLE changed(mid INTEGER PRIMARY KEY)"); err != nil {
			rows.Close()
			return err
		}
		ins, err := dst.PrepareContext(ctx, "INSERT INTO changed VALUES(?)")
		if err != nil {
			rows.Close()
			return err
		}
		for rows.Next() {
			var id int64
			if err = rows.Scan(&id); err == nil {
				_, err = ins.ExecContext(ctx, id)
			}
			if err != nil {
				break
			}
		}
		ins.Close()
		rows.Close()
		if err != nil {
			return err
		}
		if err = rows.Err(); err != nil {
			return err
		}
		if _, err = dst.ExecContext(ctx, `INSERT OR IGNORE INTO touched SELECT part FROM turns WHERE mid IN changed;
 DELETE FROM grams WHERE rowid IN changed; DELETE FROM turns WHERE mid IN changed;`); err != nil {
			return err
		}
	}
	rows, err := src.QueryContext(ctx, query+" ORDER BY m.id", args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	add, err := dst.PrepareContext(ctx, "INSERT INTO turns VALUES(?,?,?,?,?,?)")
	if err != nil {
		return err
	}
	defer add.Close()
	index, err := dst.PrepareContext(ctx, "INSERT INTO grams(rowid,terms) VALUES(?,?)")
	if err != nil {
		return err
	}
	defer index.Close()
	create, err := dst.PrepareContext(ctx, `INSERT INTO parts(host,root,session,dir,ref) VALUES(?,?,?,?,?)
 ON CONFLICT(host,root,session,dir) DO UPDATE SET ref=excluded.ref RETURNING id`)
	if err != nil {
		return err
	}
	defer create.Close()
	type identity struct{ host, root, session, dir string }
	parts := map[identity]int64{}
	for rows.Next() {
		var k identity
		var id, ts int64
		var body string
		var archive, incomplete bool
		if err = rows.Scan(&id, &k.host, &k.root, &k.session, &k.dir, &ts, &body, &archive, &incomplete); err != nil {
			return err
		}
		part, ok := parts[k]
		if !ok {
			ref := HistoryRef(k.host, k.root, k.session, k.dir)
			if err = create.QueryRowContext(ctx, k.host, k.root, k.session, k.dir, ref).Scan(&part); err != nil {
				return err
			}
			parts[k] = part
			if _, err = dst.ExecContext(ctx, "INSERT OR IGNORE INTO touched VALUES(?)", part); err != nil {
				return err
			}
		}
		if _, err = add.ExecContext(ctx, id, part, ts, archive, incomplete, body != ""); err != nil {
			return err
		}
		if _, err = index.ExecContext(ctx, id, historyTokens(body)); err != nil {
			return err
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	_, err = dst.ExecContext(ctx, `UPDATE parts SET (first_ts,last_ts,latest,n,archived,incomplete,nonempty)=
 (SELECT min(ts),max(ts),max(mid),count(*),max(archived),max(incomplete),max(nonempty)
 FROM turns WHERE part=parts.id) WHERE id IN touched;
 DELETE FROM parts WHERE id IN touched AND n=0;`)
	return err
}
