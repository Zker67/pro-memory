package nativememory

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Zker67/pro-memory/internal/localdb"
	"github.com/zeebo/blake3"
)

// Grok Build 2bdd1d6a, storage.rs::compute_workspace_hash and
// v2_consolidation.rs::validate_topic_path. A scope never inherits another
// scope's visibility ledger, even for an identically named topic.
const grokTopicLimit = 256 << 10

var grokWorkspace = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*-[0-9a-f]{8}$`)

func grokTopicVisible(ctx context.Context, path string) error {
	return checkGrokTopic(ctx, path, nil)
}

func readGrokTopic(path string) ([]byte, error) {
	info, err := localStat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > grokTopicLimit {
		return nil, errGrant
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errGrant
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) || !singleLink(f) {
		return nil, errGrant
	}
	data, err := io.ReadAll(io.LimitReader(f, info.Size()+1))
	if err != nil || int64(len(data)) != info.Size() {
		return nil, errGrant
	}
	if after, err := localStat(path); err != nil || !os.SameFile(info, after) || !info.ModTime().Equal(after.ModTime()) {
		return nil, errGrant
	}
	return data, nil
}

func validGrokTopicPath(path string) bool {
	if !safeBase(path) || filepath.Clean(path) != path || !grokTopicFile(Grant{Agent: "grok", ProjectKey: "scope"}, path) ||
		len("topics/")+len(filepath.Base(path)) > 240 || strings.Contains(filepath.Base(path), `\`) {
		return false
	}
	scope := filepath.Dir(filepath.Dir(path))
	if filepath.Base(filepath.Dir(scope)) == "memory-v2" {
		return filepath.Base(scope) == "global"
	}
	name := filepath.Base(scope)
	return len(name) <= 49 && grokWorkspace.MatchString(name)
}

// Called against the bytes actually returned to the user, not only at grant
// time. A changed file or a revoked topic invalidates even an old reference.
func grokTopicMatches(ctx context.Context, path string, data []byte) error {
	if len(data) == 0 {
		return errGrant
	}
	return checkGrokTopic(ctx, path, data)
}

func checkGrokTopic(ctx context.Context, path string, data []byte) error {
	if ctx.Err() != nil || !validGrokTopicPath(path) {
		return errGrant
	}
	state := filepath.Join(filepath.Dir(filepath.Dir(path)), "memory_state.sqlite")
	before, err := localStat(state)
	if err != nil || checkDatabase(state) != nil {
		return errGrant
	}
	err = localdb.ReadOnly(ctx, state, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "PRAGMA trusted_schema=OFF; PRAGMA query_only=ON"); err != nil {
			return errGrant
		}
		return checkGrokCommit(ctx, tx, path, data)
	})
	if err != nil || ctx.Err() != nil {
		return errGrant
	}
	after, err := localStat(state)
	if err != nil || !os.SameFile(before, after) || checkDatabase(state) != nil {
		return errGrant
	}
	return nil
}

// Version 4 is the first supported ledger. Reject partial migrations, views,
// and missing exclusion tables. Normalize Windows separators in both the
// exclusion lists and change log, as Grok does in v2.rs::excluded_paths_from_state.
const grokExclusions = `SELECT
 (SELECT count(*) FROM meta WHERE key='schema_version')=1
 AND (SELECT value FROM meta WHERE key='schema_version')='4'
 AND NOT EXISTS (
  SELECT 1 FROM (
   SELECT relative_path AS p FROM memory_v2_tombstones
   UNION ALL SELECT relative_path FROM memory_v2_hidden_observations
   UNION ALL SELECT relative_path FROM memory_v2_quarantined_paths
  ) WHERE typeof(p)<>'text' OR replace(p,char(92),'/')=?1 COLLATE NOCASE
 )`

// Normal consolidation stores the exact planned bytes and BLAKE3 digest.
// Batch Dream stores only the post-write digest. Both writers share the
// consolidation lock generation, including after recovery (batch_dream_recovery.rs).
const grokNormalChanges = `
 SELECT o.generation, o.status='completed' AND c.content_hash=?2 COLLATE BINARY
   AND typeof(c.content)='text' AND cast(c.content AS blob)=?3 AS valid
 FROM consolidation_topic_changes c LEFT JOIN consolidation_operations o USING(operation_id)
 WHERE replace(c.path,char(92),'/')=?1 COLLATE NOCASE`

const grokBatchChanges = `
 SELECT o.generation, o.status='completed' AND b.status='completed'
   AND b.generation=o.generation AND c.post_hash=?2 COLLATE BINARY AS valid
 FROM batch_dream_changes c LEFT JOIN consolidation_operations o USING(operation_id)
 LEFT JOIN batch_dream_batches b ON b.operation_id=c.operation_id
 WHERE replace(c.path,char(92),'/')=?1 COLLATE NOCASE`

func checkGrokCommit(ctx context.Context, tx *sql.Tx, path string, data []byte) error {
	rel := "topics/" + filepath.Base(path)
	var tables, normal, batch, invalid int
	err := tx.QueryRowContext(ctx, `SELECT
		count(*) FILTER (WHERE name IN ('meta','memory_v2_tombstones','memory_v2_hidden_observations',
			'memory_v2_quarantined_paths','consolidation_operations')),
		count(*) FILTER (WHERE name='consolidation_topic_changes'),
		count(*) FILTER (WHERE name IN ('batch_dream_changes','batch_dream_batches')),
		count(*) FILTER (WHERE type!='table' OR upper(sql) NOT LIKE 'CREATE TABLE %' OR name!=lower(name))
		FROM sqlite_schema WHERE lower(name) IN ('meta','memory_v2_tombstones','memory_v2_hidden_observations',
			'memory_v2_quarantined_paths','consolidation_operations','consolidation_topic_changes',
			'batch_dream_changes','batch_dream_batches')`).Scan(&tables, &normal, &batch, &invalid)
	if err != nil || invalid != 0 || tables != 5 || batch == 1 || normal+batch == 0 {
		return errGrant
	}
	var allowed bool
	if err := tx.QueryRowContext(ctx, grokExclusions, rel).Scan(&allowed); err != nil || !allowed {
		return errGrant
	}
	// Never open a tombstoned or quarantined topic for its contents just
	// to decide whether an inventory or grant should be allowed.
	if data == nil {
		data, err = readGrokTopic(path)
	}
	if err != nil || len(data) > grokTopicLimit || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return errGrant
	}
	// The lock generation increases with every lease. Check the newest
	// change, including deletes and pending changes, before matching bytes.
	var changes []string
	digest := blake3.Sum256(data)
	args := []any{rel, hex.EncodeToString(digest[:])}
	if normal == 1 {
		changes = append(changes, grokNormalChanges)
		args = append(args, data)
	}
	if batch == 2 {
		changes = append(changes, grokBatchChanges)
	}
	var valid bool
	err = tx.QueryRowContext(ctx, `WITH changes AS (`+strings.Join(changes, " UNION ALL ")+`)
		SELECT count(*)=1 AND coalesce(min(valid AND typeof(generation)='integer' AND generation>0),0) FROM changes
		WHERE typeof(generation)!='integer' OR generation<=0 OR generation=(SELECT max(generation) FROM changes)`, args...).Scan(&valid)
	if err != nil || !valid {
		return errGrant
	}
	return nil
}
