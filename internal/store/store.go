package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"

	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/redact"
)

const (
	ScopeGlobal  = "global"
	ScopeProject = "project"

	StatusActive     = "active"
	StatusSuperseded = "superseded"
	StatusDeleted    = "deleted"

	currentSchemaVersion = 12

	CategoryPlanned = "planned"
	SourceManual    = "manual"
)

// factColumns is the single column list shared by every fact SELECT so new columns are scanned consistently.
const factColumns = `id, scope, project_key, category, content, tags, status, superseded_by, source, confidence, created_at, updated_at, recalled_count, used_count, last_recalled_at, verified_at, expires_at, deleted_at`

const fFactColumns = `f.id, f.scope, f.project_key, f.category, f.content, f.tags, f.status, f.superseded_by, f.source, f.confidence, f.created_at, f.updated_at, f.recalled_count, f.used_count, f.last_recalled_at, f.verified_at, f.expires_at, f.deleted_at`

func factScanDest(f *Fact) []any {
	return []any{
		&f.ID, &f.Scope, &f.ProjectKey, &f.Category, &f.Content, &f.Tags,
		&f.Status, &f.SupersededBy, &f.Source, &f.Confidence, &f.CreatedAt, &f.UpdatedAt,
		&f.RecalledCount, &f.UsedCount, &f.LastRecalledAt, &f.VerifiedAt, &f.ExpiresAt, &f.DeletedAt,
	}
}

type Fact struct {
	ID           string  `json:"id"`
	Scope        string  `json:"scope"`
	ProjectKey   string  `json:"project_key"`
	Category     string  `json:"category"`
	Content      string  `json:"content"`
	Tags         string  `json:"tags"`
	Status       string  `json:"status"`
	SupersededBy string  `json:"superseded_by,omitempty"`
	Source       string  `json:"source"`
	Confidence   float64 `json:"confidence"`
	CreatedAt    int64   `json:"created_at"`
	UpdatedAt    int64   `json:"updated_at"`
	// verified_at / expires_at / deleted_at travel with .pro-memory/facts.jsonl (omitempty keeps old rows byte-identical).
	VerifiedAt int64 `json:"verified_at,omitempty"`
	ExpiresAt  int64 `json:"expires_at,omitempty"`
	DeletedAt  int64 `json:"deleted_at,omitempty"`
	// Recall attribution counters are machine-local; ExportProjectToRepo zeroes them before marshaling.
	RecalledCount  int64   `json:"recalled_count,omitempty"`
	UsedCount      int64   `json:"used_count,omitempty"`
	LastRecalledAt int64   `json:"last_recalled_at,omitempty"`
	Score          float64 `json:"score,omitempty"`
	LexicalScore   float64 `json:"-"`
}

// IsExpiredPlanned reports whether a planned fact has passed its TTL at unix time now.
func (f Fact) IsExpiredPlanned(now int64) bool {
	return f.Category == CategoryPlanned && f.ExpiresAt > 0 && f.ExpiresAt <= now
}

type QueuedEvent struct {
	ID          int64  `json:"id"`
	Host        string `json:"host"`
	SessionID   string `json:"session_id"`
	ProjectKey  string `json:"project_key"`
	ProjectName string `json:"project_name"`
	ProjectRoot string `json:"project_root"`
	Role        string `json:"role"`
	Text        string `json:"text"`
	CreatedAt   int64  `json:"created_at"`
}

type Stats struct {
	GlobalActive    int64             `json:"global_active"`
	ProjectActive   int64             `json:"project_active"`
	SupersededCount int64             `json:"superseded_count"`
	DeletedCount    int64             `json:"deleted_count"`
	ProjectCount    int64             `json:"project_count"`
	PendingQueue    int64             `json:"pending_queue"`
	PendingSyncJobs int64             `json:"pending_sync_jobs"`
	PausedSyncJobs  int64             `json:"paused_sync_jobs"`
	ReviewSyncJobs  int64             `json:"review_sync_jobs"`
	ExpiredPlanned  int64             `json:"expired_planned"`
	RecallInjected  int64             `json:"recall_injected"`
	RecallUsed      int64             `json:"recall_used"`
	Watermarks      map[string]string `json:"watermarks"`
}

type Store struct {
	db           *sql.DB
	homeDir      string
	promptQueued bool
}

func Open(homeDir, dbPath string) (*Store, error) {
	return openStore(homeDir, dbPath, openNormal)
}

type openMode uint8

const (
	openNormal openMode = iota
	openHook
	openPrompt
)

// OpenForHook keeps the compatible v8 recall path available until a regular
// application open has backed up and upgraded the database.
func OpenForHook(homeDir, dbPath string) (*Store, error) {
	return openStore(homeDir, dbPath, openHook)
}

// A prompt normally has 150 ms for the entire invocation. Bound its
// single write independently from background jobs and Cursor tool claims.
func OpenForPrompt(homeDir, dbPath string) (*Store, error) {
	return OpenForPromptContext(context.Background(), homeDir, dbPath)
}

// Limit only concurrent connection initialization, never recall or a model call.
// Waiting for a slot is part of the original request deadline.
func OpenForPromptContext(ctx context.Context, homeDir, dbPath string) (*Store, error) {
	return OpenForPromptObserved(ctx, homeDir, dbPath, nil)
}

// OpenForPromptObserved marks the end of admission waiting separately from
// SQLite initialization. The observer runs while holding a slot and must not block.
func OpenForPromptObserved(ctx context.Context, homeDir, dbPath string, admitted func()) (*Store, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	release, queued, err := promptOpenSlot(ctx, dbPath)
	if err != nil {
		return nil, err
	}
	if release != nil {
		defer release()
	}
	if admitted != nil {
		admitted()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Even when the directory exists, MkdirAll probes it on each invocation
	// while other prompt processes are waiting for a Windows open slot.
	s, err := openStoreInDir(homeDir, dbPath, openPrompt)
	if err != nil && ctx.Err() == nil {
		var coded interface{ Code() int }
		if errors.As(err, &coded) && coded.Code()&255 == 14 { // SQLITE_CANTOPEN, including a missing parent
			s, err = openStore(homeDir, dbPath, openPrompt)
		}
	}
	if err != nil {
		return nil, err
	}
	s.promptQueued = queued
	return s, nil
}

func openStore(homeDir, dbPath string, mode openMode) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return nil, fmt.Errorf("create store dir: %w", err)
	}
	return openStoreInDir(homeDir, dbPath, mode)
}

func openStoreInDir(homeDir, dbPath string, mode openMode) (*Store, error) {
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", dbPath, err)
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db, homeDir: homeDir}
	if err := s.initSchema(mode); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// DataVersion is SQLite's data_version of the store's connection: it changes whenever another
// connection (another process, such as the CLI or a hook) commits to the database. The store keeps a
// single connection, so successive values are comparable.
func (s *Store) DataVersion() (int64, error) {
	var v int64
	err := s.db.QueryRow("PRAGMA data_version").Scan(&v)
	return v, err
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) HomeDir() string {
	return s.homeDir
}

func (s *Store) initSchema(mode openMode) error {
	hook := mode != openNormal
	// Bound contention from the very first schema read. A prompt must not
	// inherit the longer wait used by sync jobs and Cursor tool claims.
	pragmas := "PRAGMA busy_timeout=300"
	if mode == openPrompt {
		pragmas = "PRAGMA busy_timeout=35; PRAGMA wal_autocheckpoint=0"
	}
	if _, err := s.db.Exec(pragmas); err != nil {
		return fmt.Errorf("set busy_timeout: %w", err)
	}
	// Fast path: skip all DDL statements when schema is already at currentSchemaVersion.
	var ver int
	if err := s.db.QueryRow(`PRAGMA user_version;`).Scan(&ver); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	if ver >= currentSchemaVersion || (hook && ver >= 8) {
		// SQLite's synchronous setting is connection-local. Keep the same WAL
		// policy as the schema initialization path for ephemeral prompt state.
		if mode == openPrompt {
			_, err := s.db.Exec("PRAGMA synchronous=NORMAL; PRAGMA busy_timeout=4")
			return err
		}
		if hook {
			_, err := s.db.Exec("PRAGMA synchronous = NORMAL")
			return err
		}
		// A newer binary already migrated this database: its additions are additive, so this one runs
		// as is and never stamps the version back down.
		return nil
	}
	if ver >= 9 {
		// Only normal openers migrating a preview may need to wait for a
		// large origin rebuild. Restore the usual budget before returning.
		if _, err := s.db.Exec("PRAGMA busy_timeout=30000"); err != nil {
			return err
		}
		defer s.db.Exec(pragmas)
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// Another process may have migrated the preview after our fast-path
		// read. Reserve the writer before choosing any non-idempotent DDL.
		if _, err := tx.Exec("UPDATE native_messages SET status=status WHERE 0"); err != nil {
			return err
		}
		if err := tx.QueryRow("PRAGMA user_version").Scan(&ver); err != nil {
			return err
		}
		switch ver {
		case 11:
			return finishHistoryMigration(tx)
		case 10:
			// The v10 preview already owns its messages. Add only presentation
			// state and its sparse index without invalidating delivery receipts.
			if _, err = tx.Exec(`ALTER TABLE native_origins ADD COLUMN hidden INTEGER NOT NULL DEFAULT 0;`); err != nil {
				return err
			}
			if _, err = tx.Exec(nativeSchema); err != nil {
				return err
			}
			return finishHistoryMigration(tx)
		case 9:
			// Upgrade the first native preview without resetting its collection
			// boundary or forgetting ownership of already consolidated messages.
			var haveSource bool
			if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('native_messages') WHERE name='body_source')`).Scan(&haveSource); err != nil {
				return err
			}
			if !haveSource {
				if _, err := tx.Exec(`ALTER TABLE native_messages ADD COLUMN body_source TEXT NOT NULL DEFAULT ''`); err != nil {
					return err
				}
			}
			if _, err := tx.Exec("ALTER TABLE native_origins RENAME TO native_origins_v9"); err != nil {
				return err
			}
			if _, err := tx.Exec(nativeSchema); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO native_origins(file_key,message_row)
			SELECT o.file_key,m.id FROM native_origins_v9 o JOIN native_messages m ON m.uid=o.uid;
			UPDATE native_messages SET body_source=(SELECT min(file_key) FROM native_origins WHERE message_row=native_messages.id HAVING count(*)=1)
			 WHERE body_source='' AND (SELECT count(*) FROM native_origins WHERE message_row=native_messages.id)=1;
			DROP TABLE native_origins_v9`); err != nil {
				return err
			}
			return finishHistoryMigration(tx)
		default:
			if ver >= currentSchemaVersion {
				return nil
			}
			return fmt.Errorf("schema changed during native migration to version %d", ver)
		}
	}
	legacy, err := s.needsNativeUpgrade(ver)
	if err != nil {
		return err
	}
	if legacy && ver == 0 {
		// Another opener can commit the complete schema between reading the
		// version and looking for legacy tables. Reclassify that database.
		var now int
		if err := s.db.QueryRow("PRAGMA user_version").Scan(&now); err != nil {
			return err
		}
		if now != ver {
			return s.initSchema(mode)
		}
	}
	if legacy {
		if hook {
			return errors.New("upgrade required before recall")
		}
		unlock, err := s.lockNativeUpgrade()
		if err != nil {
			return err
		}
		defer unlock()
		var current int
		if err := s.db.QueryRow("PRAGMA user_version").Scan(&current); err != nil {
			return err
		}
		if current >= currentSchemaVersion {
			return nil
		}
		if current != ver {
			return fmt.Errorf("schema changed during legacy migration from %d to %d", ver, current)
		}
		if err := s.BackupBeforeNative(); err != nil {
			return fmt.Errorf("backup before native migration: %w", err)
		}
	}

	stmts := []string{
		nativeSchema,
		historySchema,
		`CREATE TABLE IF NOT EXISTS projects (
			project_key TEXT PRIMARY KEY,
			name        TEXT NOT NULL,
			root        TEXT NOT NULL,
			role        TEXT NOT NULL DEFAULT 'project',
			aliases     TEXT NOT NULL DEFAULT '',
			summary     TEXT NOT NULL DEFAULT '',
			parent_key  TEXT NOT NULL DEFAULT '',
			status      TEXT NOT NULL DEFAULT 'active',
			realm       TEXT NOT NULL DEFAULT '',
			updated_at  INTEGER NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS facts (
			id            TEXT PRIMARY KEY,
			scope         TEXT NOT NULL CHECK (scope IN ('global', 'project')),
			project_key   TEXT NOT NULL DEFAULT '',
			category      TEXT NOT NULL DEFAULT 'fact',
			content       TEXT NOT NULL,
			tags          TEXT NOT NULL DEFAULT '',
			status        TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'superseded', 'deleted')),
			superseded_by TEXT NOT NULL DEFAULT '',
			source        TEXT NOT NULL DEFAULT '',
			confidence    REAL NOT NULL DEFAULT 0.8,
			created_at    INTEGER NOT NULL,
			updated_at    INTEGER NOT NULL,
			recalled_count   INTEGER NOT NULL DEFAULT 0,
			used_count       INTEGER NOT NULL DEFAULT 0,
			last_recalled_at INTEGER NOT NULL DEFAULT 0,
			verified_at      INTEGER NOT NULL DEFAULT 0,
			expires_at       INTEGER NOT NULL DEFAULT 0,
			content_hash     TEXT NOT NULL DEFAULT '',
			deleted_at       INTEGER NOT NULL DEFAULT 0
		);`,
		`CREATE INDEX IF NOT EXISTS idx_facts_scope_project_status ON facts(scope, project_key, status, updated_at DESC);`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS facts_fts USING fts5(
			content,
			tags,
			category,
			content='facts',
			content_rowid='rowid',
			tokenize='trigram case_sensitive 0'
		);`,
		`CREATE TRIGGER IF NOT EXISTS facts_ai AFTER INSERT ON facts BEGIN
			INSERT INTO facts_fts(rowid, content, tags, category) VALUES (new.rowid, new.content, new.tags, new.category);
		END;`,
		`CREATE TRIGGER IF NOT EXISTS facts_ad AFTER DELETE ON facts BEGIN
			INSERT INTO facts_fts(facts_fts, rowid, content, tags, category) VALUES ('delete', old.rowid, old.content, old.tags, old.category);
		END;`,
		// v6: only re-index FTS when text columns change, so attribution counters / verified_at updates stay cheap.
		`DROP TRIGGER IF EXISTS facts_au;`,
		`CREATE TRIGGER IF NOT EXISTS facts_au AFTER UPDATE OF content, tags, category ON facts BEGIN
			INSERT INTO facts_fts(facts_fts, rowid, content, tags, category) VALUES ('delete', old.rowid, old.content, old.tags, old.category);
			INSERT INTO facts_fts(rowid, content, tags, category) VALUES (new.rowid, new.content, new.tags, new.category);
		END;`,
		`CREATE TABLE IF NOT EXISTS watermarks (
			source     TEXT PRIMARY KEY,
			cursor     TEXT NOT NULL,
			updated_at INTEGER NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS capture_queue (
			id           INTEGER PRIMARY KEY AUTOINCREMENT,
			host         TEXT NOT NULL,
			session_id   TEXT NOT NULL DEFAULT '',
			project_key  TEXT NOT NULL DEFAULT '',
			project_name TEXT NOT NULL DEFAULT '',
			project_root TEXT NOT NULL DEFAULT '',
			role         TEXT NOT NULL DEFAULT 'user',
			text         TEXT NOT NULL,
			created_at   INTEGER NOT NULL,
			processed    INTEGER NOT NULL DEFAULT 0
		);`,
		`CREATE INDEX IF NOT EXISTS idx_capture_queue_pending ON capture_queue(processed, id);`,
		`CREATE TABLE IF NOT EXISTS sync_jobs (
			id INTEGER PRIMARY KEY,
			source TEXT NOT NULL,
			messages BLOB NOT NULL,
			failures INTEGER NOT NULL DEFAULT 0,
			retry_at INTEGER NOT NULL DEFAULT 0
		);`,
		`CREATE INDEX IF NOT EXISTS idx_sync_jobs_due ON sync_jobs(retry_at, id);`,
		`CREATE TABLE IF NOT EXISTS inject_state (
			session_id        TEXT PRIMARY KEY,
			last_prompt_hash  TEXT NOT NULL DEFAULT '',
			injected_fact_ids TEXT NOT NULL DEFAULT '',
			attributed_fact_ids TEXT NOT NULL DEFAULT '',
			used_fact_ids     TEXT NOT NULL DEFAULT '',
			session_started   INTEGER NOT NULL DEFAULT 0,
			updated_at        INTEGER NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS synced_files (
			path      TEXT PRIMARY KEY,
			sha256    TEXT NOT NULL,
			synced_at INTEGER NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS pending_deliveries (
			session_id    TEXT NOT NULL,
			generation_id TEXT NOT NULL,
			host          TEXT NOT NULL,
			project_key   TEXT NOT NULL DEFAULT '',
			fact_ids      TEXT NOT NULL DEFAULT '',
			context_text  TEXT NOT NULL,
			created_at    INTEGER NOT NULL,
			expires_at    INTEGER NOT NULL,
			PRIMARY KEY (session_id, generation_id)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_pending_deliveries_expires ON pending_deliveries(expires_at);`,
		// v8: hygiene findings the user chose to ignore (until = 0 means for good).
		`CREATE TABLE IF NOT EXISTS hygiene_dismissals (
			fingerprint  TEXT PRIMARY KEY,
			kind         TEXT NOT NULL,
			dismissed_at INTEGER NOT NULL,
			until        INTEGER NOT NULL DEFAULT 0
		);`,
	}
	if err := s.configureJournal(mode); err != nil {
		return fmt.Errorf("configure store: %w", err)
	}
	const tombstones = `CREATE INDEX IF NOT EXISTS idx_facts_tombstone ON facts(scope, project_key, status, content_hash);`
	if ver == 0 && !legacy {
		// An empty store needs one durable commit, not one per table and
		// trigger. A concurrent first caller may have completed it by now.
		created, err := s.bootstrap(stmts, tombstones)
		if err != nil || created {
			if err == nil && mode == openPrompt {
				_, err = s.db.Exec("PRAGMA busy_timeout=4")
			}
			return err
		}
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("init schema: %w", err)
		}
	}
	// Migrate v1/v2 databases incrementally without breaking existing data.
	_, _ = s.db.Exec(`ALTER TABLE inject_state ADD COLUMN injected_fact_ids TEXT NOT NULL DEFAULT '';`)
	_, _ = s.db.Exec(`ALTER TABLE projects ADD COLUMN role TEXT NOT NULL DEFAULT 'project';`)
	_, _ = s.db.Exec(`ALTER TABLE projects ADD COLUMN aliases TEXT NOT NULL DEFAULT '';`)
	_, _ = s.db.Exec(`ALTER TABLE projects ADD COLUMN summary TEXT NOT NULL DEFAULT '';`)
	_, _ = s.db.Exec(`ALTER TABLE projects ADD COLUMN parent_key TEXT NOT NULL DEFAULT '';`)
	_, _ = s.db.Exec(`ALTER TABLE projects ADD COLUMN status TEXT NOT NULL DEFAULT 'active';`)
	// v6: recall attribution, planned TTL, verification and deletion tombstones, project realms.
	for _, col := range []string{
		`recalled_count INTEGER NOT NULL DEFAULT 0`,
		`used_count INTEGER NOT NULL DEFAULT 0`,
		`last_recalled_at INTEGER NOT NULL DEFAULT 0`,
		`verified_at INTEGER NOT NULL DEFAULT 0`,
		`expires_at INTEGER NOT NULL DEFAULT 0`,
		`content_hash TEXT NOT NULL DEFAULT ''`,
		`deleted_at INTEGER NOT NULL DEFAULT 0`,
	} {
		_, _ = s.db.Exec(`ALTER TABLE facts ADD COLUMN ` + col + `;`)
	}
	_, _ = s.db.Exec(`ALTER TABLE projects ADD COLUMN realm TEXT NOT NULL DEFAULT '';`)
	// v7: per-session attribution ledger so a session consolidated in several batches is counted once.
	_, _ = s.db.Exec(`ALTER TABLE inject_state ADD COLUMN attributed_fact_ids TEXT NOT NULL DEFAULT '';`)
	_, _ = s.db.Exec(`ALTER TABLE inject_state ADD COLUMN used_fact_ids TEXT NOT NULL DEFAULT '';`)
	if _, err := s.db.Exec(tombstones); err != nil {
		return fmt.Errorf("init schema: %w", err)
	}
	if err := s.backfillV6(); err != nil {
		return err
	}
	if legacy {
		if _, err := s.db.Exec(`INSERT OR IGNORE INTO watermarks(source,cursor,updated_at)
			VALUES('native_cutover',unixepoch(),unixepoch())`); err != nil {
			return fmt.Errorf("record native cutover: %w", err)
		}
	}
	if _, err := s.db.Exec(fmt.Sprintf(`PRAGMA user_version = %d;`, currentSchemaVersion)); err != nil {
		return fmt.Errorf("set user_version: %w", err)
	}
	return nil
}

func sqliteBusy(err error) bool {
	var coded interface{ Code() int }
	return errors.As(err, &coded) && (coded.Code()&255 == 5 || coded.Code()&255 == 6)
}

// Simultaneous first openers can both hold a shared lock when switching
// to WAL. SQLite avoids a lock upgrade deadlock by skipping busy_timeout.
// Retry only that pragma and only within the initialization budget.
func (s *Store) configureJournal(mode openMode) error {
	budget := 300 * time.Millisecond
	if mode == openPrompt {
		budget = 35 * time.Millisecond
	}
	end := time.Now().Add(budget)
	for delay := time.Millisecond; ; delay = min(delay*2, 8*time.Millisecond) {
		_, err := s.db.Exec("PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL")
		if err == nil || !sqliteBusy(err) || time.Until(end) <= delay {
			return err
		}
		time.Sleep(delay)
	}
}

// Reserve the writer before rechecking the version. A partially initialized
// unversioned store still needs the normal compatibility checks and backfills.
func (s *Store) bootstrap(stmts []string, tombstones string) (bool, error) {
	ctx := context.Background()
	c, err := s.db.Conn(ctx)
	if err != nil {
		return false, err
	}
	defer c.Close()
	if _, err = c.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return false, err
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = c.ExecContext(ctx, "ROLLBACK")
		}
	}()
	var version int
	if err = c.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return false, err
	}
	if version >= currentSchemaVersion {
		return true, nil
	}
	if version != 0 {
		return false, errors.New("schema changed during initial open")
	}
	var existing bool
	if err = c.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table')").Scan(&existing); err != nil || existing {
		return false, err
	}
	for _, stmt := range stmts {
		if _, err = c.ExecContext(ctx, stmt); err != nil {
			return false, fmt.Errorf("initialize empty store: %w", err)
		}
	}
	if _, err = c.ExecContext(ctx, tombstones); err != nil {
		return false, err
	}
	if _, err = c.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version=%d", currentSchemaVersion)); err != nil {
		return false, err
	}
	_, err = c.ExecContext(ctx, "COMMIT")
	committed = err == nil
	return committed, err
}

// backfillV6 fills content_hash for pre-v6 rows and stamps deleted_at on existing tombstones.
// Runs only on the migration path; the narrowed facts_au trigger keeps it from touching FTS.
func (s *Store) backfillV6() error {
	rows, err := s.db.Query(`SELECT id, content FROM facts WHERE content_hash = ''`)
	if err != nil {
		return fmt.Errorf("backfill content_hash: %w", err)
	}
	type pending struct{ id, hash string }
	var todo []pending
	for rows.Next() {
		var id, content string
		if err := rows.Scan(&id, &content); err != nil {
			rows.Close()
			return fmt.Errorf("backfill content_hash: %w", err)
		}
		todo = append(todo, pending{id: id, hash: NormalizeContentHash(content)})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("backfill content_hash: %w", err)
	}
	if len(todo) > 0 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		for _, p := range todo {
			if _, err := tx.Exec(`UPDATE facts SET content_hash = ? WHERE id = ?`, p.hash, p.id); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("backfill content_hash: %w", err)
			}
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	if _, err := s.db.Exec(`UPDATE facts SET deleted_at = updated_at WHERE status = 'deleted' AND deleted_at = 0`); err != nil {
		return fmt.Errorf("backfill deleted_at: %w", err)
	}
	return nil
}

// NormalizeContentHash fingerprints fact text after trimming, folding whitespace and lowercasing,
// so cosmetic re-phrasings of spacing/case still hit the same deletion tombstone.
func NormalizeContentHash(content string) string {
	norm := strings.ToLower(strings.Join(strings.Fields(content), " "))
	if norm == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(norm))
	return hex.EncodeToString(sum[:16])
}

// UpsertProject registers or refreshes a project using lightweight generic cold-start metadata
// without overwriting user-curated role, aliases, summary, parent_key, or status.
func (s *Store) UpsertProject(id project.Identity) error {
	return s.upsertProjectIdentity(id)
}

func (s *Store) ListProjects() ([]project.Identity, error) {
	rows, err := s.db.Query(`SELECT project_key, name, root FROM projects ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []project.Identity
	for rows.Next() {
		var p project.Identity
		if err := rows.Scan(&p.Key, &p.Name, &p.Root); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) AddFact(f Fact) (Fact, error) {
	return s.addFact(f, nil, "")
}

func (s *Store) addFact(f Fact, batch *ExtractionBatch, quote string) (Fact, error) {
	f.Content = strings.TrimSpace(redact.Sanitize(f.Content))
	if f.Content == "" {
		return Fact{}, errors.New("fact content cannot be empty")
	}
	if f.Scope != ScopeGlobal && f.Scope != ScopeProject {
		return Fact{}, fmt.Errorf("invalid scope %q", f.Scope)
	}
	if f.Scope == ScopeGlobal {
		f.ProjectKey = ""
	} else if f.ProjectKey == "" {
		return Fact{}, errors.New("project_key is required for project-scoped fact")
	}
	if f.Category == "" {
		f.Category = "fact"
	}
	if f.Confidence <= 0 || f.Confidence > 1 {
		f.Confidence = 0.8
	}

	// Deduplicate exact active match within same scope + project.
	var existingID string
	err := s.db.QueryRow(`
		SELECT id FROM facts
		WHERE scope = ? AND project_key = ? AND status = 'active' AND lower(trim(content)) = lower(trim(?))
		LIMIT 1
	`, f.Scope, f.ProjectKey, f.Content).Scan(&existingID)
	if err == nil && existingID != "" {
		now := time.Now().Unix()
		// Re-mentioning an existing plan refreshes its TTL instead of letting the original deadline expire it.
		_, _ = s.db.Exec(`UPDATE facts SET updated_at = ?, tags = CASE WHEN ? != '' THEN ? ELSE tags END,
			expires_at = CASE WHEN ? > expires_at AND expires_at > 0 THEN ? ELSE expires_at END WHERE id = ?`,
			now, f.Tags, f.Tags, f.ExpiresAt, f.ExpiresAt, existingID)
		return s.GetFact(existingID)
	}

	now := time.Now().Unix()
	if f.ID == "" {
		f.ID = "mem_" + uuid.NewString()[:12]
	}
	f.Status = StatusActive
	if f.CreatedAt == 0 {
		f.CreatedAt = now
	}
	f.UpdatedAt = now
	hash := NormalizeContentHash(f.Content)

	// A repeated mention above keeps its original provenance. Only a fresh
	// fact may acquire the current transcript as its source.
	exec := s.db.Exec
	var tx *sql.Tx
	if batch != nil && len(batch.turns) != 0 && (f.Scope == ScopeGlobal || f.ProjectKey == batch.project) {
		tx, err = s.db.Begin()
		if err != nil {
			return Fact{}, err
		}
		defer tx.Rollback()
		exec = tx.Exec
	}
	_, err = exec(`
		INSERT INTO facts(id, scope, project_key, category, content, tags, status, superseded_by, source, confidence, created_at, updated_at, verified_at, expires_at, content_hash)
		VALUES (?, ?, ?, ?, ?, ?, ?, '', ?, ?, ?, ?, ?, ?, ?)
	`, f.ID, f.Scope, f.ProjectKey, f.Category, f.Content, f.Tags, f.Status, f.Source, f.Confidence, f.CreatedAt, f.UpdatedAt, f.VerifiedAt, f.ExpiresAt, hash)
	if err != nil {
		return Fact{}, fmt.Errorf("insert fact: %w", err)
	}
	if tx != nil {
		if err := batch.link(tx, f, quote); err != nil {
			return Fact{}, fmt.Errorf("link fact input: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return Fact{}, err
		}
	}
	// An explicit manual re-add overrides any earlier deletion tombstone of the same text.
	if f.Source == SourceManual {
		_ = s.ClearTombstones(f.Scope, f.ProjectKey, f.Content)
	}
	return f, nil
}

// PlannedExpiry returns the default expires_at for a new fact, or 0 when no TTL applies.
func PlannedExpiry(category string, ttlDays int, now int64) int64 {
	if category != CategoryPlanned || ttlDays <= 0 {
		return 0
	}
	return now + int64(ttlDays)*86400
}

// FindMatchingTombstone reports whether text normalized-equal to content was deleted in the same
// (scope, project_key) within the last tombstoneDays, so background consolidation cannot resurrect it.
func (s *Store) FindMatchingTombstone(scope, projectKey, content string, tombstoneDays int) (string, bool) {
	if tombstoneDays <= 0 {
		return "", false
	}
	if scope == ScopeGlobal {
		projectKey = ""
	}
	hash := NormalizeContentHash(redact.Sanitize(content))
	if hash == "" {
		return "", false
	}
	cutoff := time.Now().Unix() - int64(tombstoneDays)*86400
	var id string
	err := s.db.QueryRow(`
		SELECT id FROM facts
		WHERE scope = ? AND project_key = ? AND status = 'deleted' AND content_hash = ? AND deleted_at >= ?
		ORDER BY deleted_at DESC LIMIT 1
	`, scope, projectKey, hash, cutoff).Scan(&id)
	if err != nil {
		return "", false
	}
	return id, true
}

// ClearTombstones drops the fingerprint from deleted rows matching content so a later automatic
// consolidation of that text is no longer blocked. The deleted rows themselves are kept for history.
func (s *Store) ClearTombstones(scope, projectKey, content string) error {
	if scope == ScopeGlobal {
		projectKey = ""
	}
	hash := NormalizeContentHash(content)
	if hash == "" {
		return nil
	}
	_, err := s.db.Exec(`UPDATE facts SET content_hash = '' WHERE scope = ? AND project_key = ? AND status = 'deleted' AND content_hash = ?`, scope, projectKey, hash)
	return err
}

// ListRecentTombstones returns recently deleted facts for the given scope/project (newest first),
// used to tell the consolidator which conclusions the user has explicitly rejected.
func (s *Store) ListRecentTombstones(projectKey string, tombstoneDays, limit int) ([]Fact, error) {
	if tombstoneDays <= 0 || limit <= 0 {
		return nil, nil
	}
	cutoff := time.Now().Unix() - int64(tombstoneDays)*86400
	rows, err := s.db.Query(`
		SELECT `+factColumns+`
		FROM facts
		WHERE status = 'deleted' AND content_hash != '' AND deleted_at >= ?
		  AND (scope = 'global' OR (scope = 'project' AND project_key = ?))
		ORDER BY deleted_at DESC, id ASC
		LIMIT ?
	`, cutoff, projectKey, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanFacts(rows)
}

// maxAttributedPerBatch caps how many facts one consolidation batch may bump.
const maxAttributedPerBatch = 24

// RecordRecallAttribution bumps recall counters for facts injected into a consolidated session batch.
// usedIDs are intersected with injectedIDs so hallucinated IDs from the model are ignored.
// updated_at is deliberately left untouched so stats never churn .pro-memory/facts.jsonl or recency ranking.
// Ported from lonelyman0108/kioku apps/server/src/extraction/recallAttribution.ts @ 4634f1a (Apache-2.0).
// It does not deduplicate across batches; the consolidator uses RecordSessionRecallAttribution.
func (s *Store) RecordRecallAttribution(injectedIDs, usedIDs []string) (injected, used int, err error) {
	inj := mergeUniqueIDs(injectedIDs)
	if len(inj) > maxAttributedPerBatch {
		inj = inj[:maxAttributedPerBatch]
	}
	if len(inj) == 0 {
		return 0, 0, nil
	}
	injSet := make(map[string]bool, len(inj))
	for _, id := range inj {
		injSet[id] = true
	}
	var usedList []string
	for _, id := range mergeUniqueIDs(usedIDs) {
		if injSet[id] {
			usedList = append(usedList, id)
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, 0, err
	}
	n, err := bumpRecallCounters(tx, inj, usedList)
	if err != nil {
		_ = tx.Rollback()
		return 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return n, len(usedList), nil
}

// RecordSessionRecallAttribution attributes one consolidation batch with a per-session ledger: a fact
// bumps recalled_count at most once per session and used_count at most once per session, so a long
// session consolidated across several batches is never re-counted. Only candidateIDs (the facts shown to
// the model) that were actually injected into a listed session are considered; usedIDs outside them are ignored.
func (s *Store) RecordSessionRecallAttribution(sessionIDs, candidateIDs, usedIDs []string) (recalled, used int, err error) {
	cands := mergeUniqueIDs(candidateIDs)
	if len(cands) > maxAttributedPerBatch {
		cands = cands[:maxAttributedPerBatch]
	}
	if len(cands) == 0 {
		return 0, 0, nil
	}
	usedSet := make(map[string]bool)
	for _, id := range mergeUniqueIDs(usedIDs) {
		usedSet[id] = true
	}
	type ledger struct {
		sid              string
		attributed, used map[string]bool
		changed          bool
	}
	var ledgers []*ledger
	recalledSet, usedNewSet := make(map[string]bool), make(map[string]bool)
	var recalledList, usedList []string
	for _, sid := range mergeUniqueIDs(sessionIDs) {
		injected := s.GetInjectedFactIDs(sid)
		if len(injected) == 0 {
			continue
		}
		var attrCSV, usedCSV string
		_ = s.db.QueryRow(`SELECT attributed_fact_ids, used_fact_ids FROM inject_state WHERE session_id = ?`, sid).Scan(&attrCSV, &usedCSV)
		l := &ledger{sid: sid, attributed: splitIDSet(attrCSV), used: splitIDSet(usedCSV)}
		for _, id := range cands {
			if !injected[id] {
				continue
			}
			if !l.attributed[id] {
				l.attributed[id], l.changed = true, true
				if !recalledSet[id] {
					recalledSet[id] = true
					recalledList = append(recalledList, id)
				}
			}
			if usedSet[id] && !l.used[id] {
				l.used[id], l.changed = true, true
				if !usedNewSet[id] {
					usedNewSet[id] = true
					usedList = append(usedList, id)
				}
			}
		}
		if l.changed {
			// The ledger only needs ids still in the (capped) injected list.
			for id := range l.attributed {
				if !injected[id] {
					delete(l.attributed, id)
				}
			}
			for id := range l.used {
				if !injected[id] {
					delete(l.used, id)
				}
			}
			ledgers = append(ledgers, l)
		}
	}
	if len(ledgers) == 0 {
		return 0, 0, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, 0, err
	}
	recalled, err = bumpRecallCounters(tx, recalledList, usedList)
	if err == nil {
		for _, l := range ledgers {
			if _, err = tx.Exec(`UPDATE inject_state SET attributed_fact_ids = ?, used_fact_ids = ? WHERE session_id = ?`,
				joinIDSet(l.attributed), joinIDSet(l.used), l.sid); err != nil {
				break
			}
		}
	}
	if err != nil {
		_ = tx.Rollback()
		return 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return recalled, len(usedList), nil
}

// bumpRecallCounters adds one recall to recalledIDs (stamping last_recalled_at) and one use to usedIDs.
// It returns how many facts had their recall counted.
func bumpRecallCounters(tx *sql.Tx, recalledIDs, usedIDs []string) (int, error) {
	n := int64(0)
	if len(recalledIDs) > 0 {
		args := []any{time.Now().Unix()}
		for _, id := range recalledIDs {
			args = append(args, id)
		}
		res, err := tx.Exec(`UPDATE facts SET recalled_count = recalled_count + 1, last_recalled_at = ? WHERE id IN (`+placeholders(len(recalledIDs))+`)`, args...)
		if err != nil {
			return 0, err
		}
		n, _ = res.RowsAffected()
	}
	if len(usedIDs) > 0 {
		args := make([]any, 0, len(usedIDs))
		for _, id := range usedIDs {
			args = append(args, id)
		}
		if _, err := tx.Exec(`UPDATE facts SET used_count = used_count + 1 WHERE id IN (`+placeholders(len(usedIDs))+`)`, args...); err != nil {
			return 0, err
		}
	}
	return int(n), nil
}

func splitIDSet(csv string) map[string]bool {
	out := make(map[string]bool)
	for _, id := range strings.Split(csv, ",") {
		if t := strings.TrimSpace(id); t != "" {
			out[t] = true
		}
	}
	return out
}

func joinIDSet(set map[string]bool) string {
	ids := make([]string, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return strings.Join(ids, ",")
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

const factIDOrPrefixSQL = `(id = ? OR id LIKE ? ` + exactSearchLikeEscapeSQL + `)`

// VerifyFact stamps verified_at on active facts matching idOrPrefix; planned facts are also
// extended to now+extendDays. updated_at is bumped so the verification syncs across machines.
func (s *Store) VerifyFact(idOrPrefix string, extendDays int) ([]Fact, error) {
	idOrPrefix = strings.TrimSpace(idOrPrefix)
	if idOrPrefix == "" {
		return nil, errors.New("fact id cannot be empty")
	}
	now := time.Now().Unix()
	newExpiry := int64(0)
	if extendDays > 0 {
		newExpiry = now + int64(extendDays)*86400
	}
	_, err := s.db.Exec(`
		UPDATE facts
		SET verified_at = ?, updated_at = ?,
		    expires_at = CASE WHEN category = 'planned' AND ? > 0 THEN ? ELSE expires_at END
		WHERE status = 'active' AND `+factIDOrPrefixSQL, now, now, newExpiry, newExpiry, idOrPrefix, EscapeLike(idOrPrefix)+"%")
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT `+factColumns+` FROM facts WHERE status = 'active' AND verified_at = ? AND `+factIDOrPrefixSQL+` ORDER BY id`, now, idOrPrefix, EscapeLike(idOrPrefix)+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanFacts(rows)
}

// CountExpiredPlanned counts active planned facts past their TTL (projectKey "" = all projects).
func (s *Store) CountExpiredPlanned(projectKey string) (int64, error) {
	now := time.Now().Unix()
	var n int64
	var err error
	if projectKey == "" {
		err = s.db.QueryRow(`SELECT COUNT(*) FROM facts WHERE status = 'active' AND category = 'planned' AND expires_at > 0 AND expires_at <= ?`, now).Scan(&n)
	} else {
		err = s.db.QueryRow(`SELECT COUNT(*) FROM facts WHERE status = 'active' AND category = 'planned' AND expires_at > 0 AND expires_at <= ? AND (scope = 'global' OR project_key = ?)`, now, projectKey).Scan(&n)
	}
	return n, err
}

func (s *Store) GetFact(id string) (Fact, error) {
	var f Fact
	err := s.db.QueryRow(`
		SELECT `+factColumns+`
		FROM facts WHERE id = ?
	`, id).Scan(factScanDest(&f)...)
	return f, err
}

func (s *Store) SupersedeFact(oldID, newID string) error {
	now := time.Now().Unix()
	res, err := s.db.Exec(`
		UPDATE facts SET status = 'superseded', superseded_by = ?, updated_at = ?
		WHERE id = ? AND status = 'active'
	`, newID, now, oldID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("active fact %q not found", oldID)
	}
	return nil
}

func (s *Store) ForgetFact(idOrPrefix string) (int64, error) {
	forgotten, err := s.ForgetMatchingFacts(idOrPrefix)
	return int64(len(forgotten)), err
}

// ForgetMatchingFacts marks every active fact matching the id or prefix as deleted and returns them,
// so callers can refresh the notes of each fact's own project.
func (s *Store) ForgetMatchingFacts(idOrPrefix string) ([]Fact, error) {
	idOrPrefix = strings.TrimSpace(idOrPrefix)
	if idOrPrefix == "" {
		return nil, errors.New("fact id cannot be empty")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.Query(`SELECT `+factColumns+` FROM facts WHERE status = 'active' AND `+factIDOrPrefixSQL+` ORDER BY id`, idOrPrefix, EscapeLike(idOrPrefix)+"%")
	if err != nil {
		return nil, err
	}
	matched, err := scanFacts(rows)
	rows.Close()
	if err != nil || len(matched) == 0 {
		return nil, err
	}
	now := time.Now().Unix()
	ids := make([]any, 0, len(matched)+2)
	ids = append(ids, now, now)
	for _, f := range matched {
		ids = append(ids, f.ID)
	}
	// content_hash is already populated on insert/migration; deleted_at starts the tombstone window.
	if _, err := tx.Exec(`UPDATE facts SET status = 'deleted', updated_at = ?, deleted_at = ? WHERE status = 'active' AND id IN (`+placeholders(len(matched))+`)`, ids...); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	for i := range matched {
		matched[i].Status, matched[i].UpdatedAt, matched[i].DeletedAt = StatusDeleted, now, now
	}
	return matched, nil
}

func (s *Store) ListFacts(scope, projectKey, status string, limit int) ([]Fact, error) {
	if limit <= 0 {
		limit = 50
	}
	var where []string
	var args []any
	if scope != "" {
		where = append(where, "scope = ?")
		args = append(args, scope)
	}
	if scope == ScopeProject && projectKey != "" {
		where = append(where, "project_key = ?")
		args = append(args, projectKey)
	} else if scope == "" && projectKey != "" {
		where = append(where, "(scope = 'global' OR project_key = ?)")
		args = append(args, projectKey)
	}
	if status != "" {
		where = append(where, "status = ?")
		args = append(args, status)
	}
	query := `SELECT ` + factColumns + ` FROM facts`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY updated_at DESC LIMIT ?"
	args = append(args, limit)

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanFacts(rows)
}

// Search performs millisecond local hybrid retrieval strictly isolated to global + projectKey.
func (s *Store) Search(ctx context.Context, projectKey, query string, limit int) ([]Fact, error) {
	if limit <= 0 {
		limit = 3
	}
	tokens := extractQueryTokens(query)
	if len(tokens) == 0 {
		return nil, nil
	}

	candidates := make(map[string]Fact)

	// 1) FTS5 trigram lookup for tokens with >= 3 runes.
	var ftsTerms []string
	for _, tok := range tokens {
		if len([]rune(tok)) >= 3 {
			escaped := strings.ReplaceAll(tok, `"`, `""`)
			ftsTerms = append(ftsTerms, `"`+escaped+`"`)
		}
	}
	if len(ftsTerms) > 0 {
		ftsQuery := strings.Join(ftsTerms, " OR ")
		rows, err := s.db.QueryContext(ctx, `
			SELECT `+fFactColumns+`, bm25(facts_fts)
			FROM facts_fts
			JOIN facts f ON f.rowid = facts_fts.rowid
			WHERE facts_fts MATCH ?
			  AND f.status = 'active'
			  AND (f.scope = 'global' OR (f.scope = 'project' AND f.project_key = ?))
			LIMIT ?
		`, ftsQuery, projectKey, limit*5)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var f Fact
				var rank float64
				if scanErr := rows.Scan(append(factScanDest(&f), &rank)...); scanErr == nil {
					// bm25 is negative when better; invert into positive score.
					f.Score = -rank
					candidates[f.ID] = f
				}
			}
		}
	}

	// 2) Short-token / CJK 2-char fallback via parameterized LIKE (keeps recall high on Chinese/short terms).
	if len(candidates) < limit {
		var likeClauses []string
		var args []any
		args = append(args, projectKey)
		maxLikeTokens := 6
		if len(tokens) < maxLikeTokens {
			maxLikeTokens = len(tokens)
		}
		for _, tok := range tokens[:maxLikeTokens] {
			likeClauses = append(likeClauses, "(lower(content) LIKE ? OR lower(tags) LIKE ?)")
			pat := "%" + strings.ToLower(tok) + "%"
			args = append(args, pat, pat)
		}
		if len(likeClauses) > 0 {
			sqlStr := `
				SELECT ` + factColumns + `
				FROM facts
				WHERE status = 'active'
				  AND (scope = 'global' OR (scope = 'project' AND project_key = ?))
				  AND (` + strings.Join(likeClauses, " OR ") + `)
				ORDER BY updated_at DESC
				LIMIT ?
			`
			args = append(args, limit*5)
			rows, err := s.db.QueryContext(ctx, sqlStr, args...)
			if err == nil {
				defer rows.Close()
				if list, scanErr := scanFacts(rows); scanErr == nil {
					for _, f := range list {
						if _, exists := candidates[f.ID]; !exists {
							candidates[f.ID] = f
						}
					}
				}
			}
		}
	}

	// 3) Re-rank by deduplicated lexical relevance + project locality bonus + recency tie-breaker.
	// Locality and recency only affect ranking order; LexicalScore stays pure for min_score gating.
	return rankCandidateFacts(candidates, tokens, projectKey, nil, limit), nil
}

var genericASCIITokens = map[string]bool{
	"code": true, "file": true, "files": true, "test": true, "tests": true,
	"fix": true, "bug": true, "issue": true, "issues": true, "project": true,
	"config": true, "update": true, "change": true, "check": true, "run": true,
	"build": true, "push": true, "commit": true, "deploy": true, "error": true,
	"help": true, "add": true, "use": true, "make": true, "get": true,
	"set": true, "new": true, "old": true, "data": true, "list": true,
	"view": true, "page": true, "info": true, "note": true, "notes": true,
	"docs": true, "doc": true, "read": true, "write": true, "work": true,
	"task": true, "plan": true, "mode": true, "type": true, "name": true,
	"path": true, "text": true, "line": true, "lines": true, "item": true,
	"items": true, "start": true, "stop": true, "open": true, "close": true,
	"show": true, "sync": true, "auto": true, "default": true, "local": true,
	"global": true, "status": true, "prompt": true, "memory": true, "agent": true,
	"agents": true,
}

var genericCJKTokens = map[string]bool{
	"项目": true, "文件": true, "代码": true, "问题": true, "功能": true,
	"内容": true, "方式": true, "方案": true, "机制": true, "系统": true,
	"优化": true, "修改": true, "调整": true, "实现": true, "处理": true,
	"测试": true, "配置": true, "设置": true, "使用": true, "检查": true,
	"部署": true, "推送": true, "提交": true, "更新": true, "状态": true,
	"信息": true, "数据": true, "结果": true, "逻辑": true, "流程": true,
	"规则": true, "记录": true, "页面": true, "界面": true, "服务": true,
	"接口": true, "版本": true, "环境": true, "目录": true, "路径": true,
	"说明": true, "文档": true, "任务": true, "计划": true, "工作": true,
	"情况": true, "时候": true, "地方": true, "原因": true, "效果": true,
	"部分": true, "全部": true, "其他": true, "相关": true, "当前": true,
	"默认": true, "自动": true, "本地": true, "全局": true, "问题点": true,
}

func rankCandidateFacts(candidates map[string]Fact, tokens []string, primaryProjectKey string, extraSet map[string]bool, limit int) []Fact {
	now := float64(time.Now().Unix())
	ranked := make([]Fact, 0, len(candidates))

	// Sort query tokens longest-first once so substring bigrams never double-count a longer matched phrase.
	orderedTokens := make([]string, len(tokens))
	copy(orderedTokens, tokens)
	sort.SliceStable(orderedTokens, func(i, j int) bool {
		ri := len([]rune(orderedTokens[i]))
		rj := len([]rune(orderedTokens[j]))
		if ri != rj {
			return ri > rj
		}
		return orderedTokens[i] < orderedTokens[j]
	})

	for _, f := range candidates {
		lower := strings.ToLower(f.Content + " " + f.Tags)
		bm25Score := f.Score
		if bm25Score < 0 {
			bm25Score = 0
		}

		var matched []string
		lexical := 0.0
		specificHits := 0
		for _, tok := range orderedTokens {
			lowTok := strings.ToLower(tok)
			if !strings.Contains(lower, lowTok) {
				continue
			}
			covered := false
			for _, prev := range matched {
				if strings.Contains(prev, lowTok) {
					covered = true
					break
				}
			}
			if covered {
				continue
			}
			matched = append(matched, lowTok)
			w, isSpecific := tokenRelevanceWeight(lowTok)
			lexical += w
			if isSpecific {
				specificHits++
			}
		}

		if len(matched) == 0 && bm25Score == 0 {
			continue
		}
		// Allow a bounded BM25 bonus only when at least one specific token matched,
		// preventing small-corpus BM25 inflation from letting generic words bypass min_score.
		if bm25Score > 0 && specificHits > 0 {
			bonus := bm25Score * 0.25
			if bonus > 0.6 {
				bonus = 0.6
			}
			lexical += bonus
		}

		score := lexical
		if f.Scope == ScopeProject && f.ProjectKey == primaryProjectKey {
			score += 1.5
		} else if f.Scope == ScopeProject && extraSet != nil && extraSet[f.ProjectKey] {
			score += 1.3
		}
		ageDays := (now - float64(f.UpdatedAt)) / 86400.0
		if ageDays < 0 {
			ageDays = 0
		}
		score += 1.0 / (1.0 + ageDays/30.0)
		// Expired plans stay searchable but rank below fresh facts until verified or retired.
		if f.IsExpiredPlanned(int64(now)) {
			score -= 1.0
		}

		f.LexicalScore = lexical
		f.Score = score
		ranked = append(ranked, f)
	}

	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].Score != ranked[j].Score {
			return ranked[i].Score > ranked[j].Score
		}
		return ranked[i].UpdatedAt > ranked[j].UpdatedAt
	})
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}
	return ranked
}

func tokenRelevanceWeight(lowTok string) (weight float64, specific bool) {
	if isASCIIIdentifier(lowTok) {
		if genericASCIITokens[lowTok] {
			return 1.0, false
		}
		return 2.4, true
	}
	if genericCJKTokens[lowTok] {
		return 0.5, false
	}
	if len([]rune(lowTok)) >= 3 {
		return 1.8, true
	}
	return 1.2, true
}

func (s *Store) GetWatermark(source string) (string, error) {
	cursor, _, err := s.GetWatermarkWithTime(source)
	return cursor, err
}

func (s *Store) GetWatermarkWithTime(source string) (string, int64, error) {
	var cursor string
	var updatedAt int64
	err := s.db.QueryRow(`SELECT cursor, updated_at FROM watermarks WHERE source = ?`, source).Scan(&cursor, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, nil
	}
	return cursor, updatedAt, err
}

func (s *Store) GetFileHash(path string) (string, error) {
	var hash string
	err := s.db.QueryRow(`SELECT sha256 FROM synced_files WHERE path = ?`, filepath.Clean(path)).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return hash, err
}

func (s *Store) SetFileHash(path, hash string) error {
	now := time.Now().Unix()
	_, err := s.db.Exec(`
		INSERT INTO synced_files(path, sha256, synced_at)
		VALUES (?, ?, ?)
		ON CONFLICT(path) DO UPDATE SET sha256 = excluded.sha256, synced_at = excluded.synced_at
	`, filepath.Clean(path), hash, now)
	return err
}

// UpsertFactFromSync merges a fact imported from a repo-synced .pro-memory/facts.jsonl file
// using deterministic last-write-wins by updated_at so cross-machine merges stay convergent.
func (s *Store) UpsertFactFromSync(f Fact) (bool, error) {
	f.ID = strings.TrimSpace(f.ID)
	f.Content = strings.TrimSpace(redact.Sanitize(f.Content))
	if f.ID == "" || f.Content == "" {
		return false, nil
	}
	if f.Scope != ScopeGlobal && f.Scope != ScopeProject {
		f.Scope = ScopeProject
	}
	if f.Status != StatusActive && f.Status != StatusSuperseded && f.Status != StatusDeleted {
		f.Status = StatusActive
	}
	if f.Category == "" {
		f.Category = "fact"
	}
	if f.Confidence <= 0 || f.Confidence > 1 {
		f.Confidence = 0.8
	}
	now := time.Now().Unix()
	if f.CreatedAt == 0 {
		f.CreatedAt = now
	}
	if f.UpdatedAt == 0 {
		f.UpdatedAt = f.CreatedAt
	}

	if f.Status == StatusDeleted && f.DeletedAt == 0 {
		f.DeletedAt = f.UpdatedAt
	}
	hash := NormalizeContentHash(f.Content)

	var existingUpdated int64
	err := s.db.QueryRow(`SELECT updated_at FROM facts WHERE id = ?`, f.ID).Scan(&existingUpdated)
	if errors.Is(err, sql.ErrNoRows) {
		_, insErr := s.db.Exec(`
			INSERT INTO facts(id, scope, project_key, category, content, tags, status, superseded_by, source, confidence, created_at, updated_at, verified_at, expires_at, deleted_at, content_hash)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, f.ID, f.Scope, f.ProjectKey, f.Category, f.Content, f.Tags, f.Status, f.SupersededBy, f.Source, f.Confidence, f.CreatedAt, f.UpdatedAt, f.VerifiedAt, f.ExpiresAt, f.DeletedAt, hash)
		return insErr == nil, insErr
	}
	if err != nil {
		return false, err
	}
	if f.UpdatedAt <= existingUpdated {
		return false, nil
	}
	// Local recall counters are intentionally not overwritten by repo sync.
	_, updErr := s.db.Exec(`
		UPDATE facts
		SET scope = ?, project_key = ?, category = ?, content = ?, tags = ?, status = ?, superseded_by = ?, source = ?, confidence = ?, updated_at = ?,
		    verified_at = ?, expires_at = ?, deleted_at = ?, content_hash = ?
		WHERE id = ?
	`, f.Scope, f.ProjectKey, f.Category, f.Content, f.Tags, f.Status, f.SupersededBy, f.Source, f.Confidence, f.UpdatedAt, f.VerifiedAt, f.ExpiresAt, f.DeletedAt, hash, f.ID)
	return updErr == nil, updErr
}

// ListAllProjectFactsForExport returns all facts for projectKey ordered deterministically by ID
// so git diffs on .pro-memory/facts.jsonl stay minimal and merge-friendly.
func (s *Store) ListAllProjectFactsForExport(projectKey string) ([]Fact, error) {
	rows, err := s.db.Query(`
		SELECT `+factColumns+`
		FROM facts
		WHERE scope = 'project' AND project_key = ?
		ORDER BY id ASC
	`, projectKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanFacts(rows)
}

func (s *Store) SetWatermark(source, cursor string) error {
	now := time.Now().Unix()
	_, err := s.db.Exec(`
		INSERT INTO watermarks(source, cursor, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(source) DO UPDATE SET cursor = excluded.cursor, updated_at = excluded.updated_at
	`, source, cursor, now)
	return err
}

// TryClaimSpawnWindow atomically checks whether key is outside windowSec and records now as the new cursor
// inside a BEGIN IMMEDIATE transaction, preventing concurrent hooks from spawning duplicate background workers.
func (s *Store) TryClaimSpawnWindow(key string, now int64, windowSec int) (bool, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return true, nil
	}
	conn, err := s.db.Conn(context.Background())
	if err != nil {
		return false, err
	}
	defer conn.Close()

	if _, err := conn.ExecContext(context.Background(), `BEGIN IMMEDIATE`); err != nil {
		return false, err
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
		}
	}()

	if windowSec > 0 {
		var prev string
		err := conn.QueryRowContext(context.Background(), `SELECT cursor FROM watermarks WHERE source = ?`, key).Scan(&prev)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
		if err == nil && prev != "" {
			if lastTs, parseErr := strconv.ParseInt(prev, 10, 64); parseErr == nil && now-lastTs < int64(windowSec) {
				if _, cErr := conn.ExecContext(context.Background(), `COMMIT`); cErr == nil {
					committed = true
				}
				return false, nil
			}
		}
	}

	if _, err := conn.ExecContext(context.Background(), `
		INSERT INTO watermarks(source, cursor, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(source) DO UPDATE SET cursor = excluded.cursor, updated_at = excluded.updated_at
	`, key, strconv.FormatInt(now, 10), now); err != nil {
		return false, err
	}
	if _, err := conn.ExecContext(context.Background(), `COMMIT`); err != nil {
		return false, err
	}
	committed = true
	return true, nil
}

func (s *Store) DeleteWatermark(source string) error {
	_, err := s.db.Exec(`DELETE FROM watermarks WHERE source = ?`, source)
	return err
}

func (s *Store) EnqueueCapture(ev QueuedEvent) error {
	text := strings.TrimSpace(redact.Sanitize(ev.Text))
	if text == "" {
		return nil
	}
	if ev.CreatedAt == 0 {
		ev.CreatedAt = time.Now().Unix()
	}
	if ev.Role == "" {
		ev.Role = "user"
	}
	_, err := s.db.Exec(`
		INSERT INTO capture_queue(host, session_id, project_key, project_name, project_root, role, text, created_at, processed)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0)
	`, ev.Host, ev.SessionID, ev.ProjectKey, ev.ProjectName, ev.ProjectRoot, ev.Role, text, ev.CreatedAt)
	return err
}

func (s *Store) PopPendingCaptures(limit int) ([]QueuedEvent, error) {
	return s.PopPendingCapturesWithGrace(limit, 0)
}

func (s *Store) PopPendingCapturesWithGrace(limit int, idleGraceSec int) ([]QueuedEvent, error) {
	if limit <= 0 {
		limit = 50
	}
	var (
		rows *sql.Rows
		err  error
	)
	if idleGraceSec > 0 {
		cutoff := time.Now().Unix() - int64(idleGraceSec)
		rows, err = s.db.Query(`
			SELECT id, host, session_id, project_key, project_name, project_root, role, text, created_at
			FROM capture_queue
			WHERE processed = 0 AND created_at <= ?
			ORDER BY id ASC
			LIMIT ?
		`, cutoff, limit)
	} else {
		rows, err = s.db.Query(`
			SELECT id, host, session_id, project_key, project_name, project_root, role, text, created_at
			FROM capture_queue
			WHERE processed = 0
			ORDER BY id ASC
			LIMIT ?
		`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []QueuedEvent
	for rows.Next() {
		var ev QueuedEvent
		if err := rows.Scan(&ev.ID, &ev.Host, &ev.SessionID, &ev.ProjectKey, &ev.ProjectName, &ev.ProjectRoot, &ev.Role, &ev.Text, &ev.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

func (s *Store) MarkCapturesProcessed(ids []int64) error {
	return s.StageSyncJobs(nil, ids, 0)
}

// CheckAndMarkPrompt uses a conditional upsert to admit just one concurrent
// submission without holding the writer across a read and a second statement.
func (s *Store) CheckAndMarkPrompt(sessionID, promptHash string) (bool, error) {
	if sessionID == "" || promptHash == "" {
		return true, nil
	}
	result, err := s.db.Exec(`INSERT INTO inject_state(session_id,last_prompt_hash,injected_fact_ids,session_started,updated_at)
 VALUES(?,?,'',0,?)
 ON CONFLICT(session_id) DO UPDATE SET last_prompt_hash=excluded.last_prompt_hash,updated_at=excluded.updated_at
 WHERE last_prompt_hash<>excluded.last_prompt_hash`, sessionID, promptHash, time.Now().Unix())
	if err != nil {
		return true, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

// GetInjectedFactIDs returns the set of fact IDs already injected in this session.
func (s *Store) GetInjectedFactIDs(sessionID string) map[string]bool {
	out := make(map[string]bool)
	if sessionID == "" {
		return out
	}
	var csv string
	if err := s.db.QueryRow(`SELECT injected_fact_ids FROM inject_state WHERE session_id = ?`, sessionID).Scan(&csv); err != nil || csv == "" {
		return out
	}
	for _, id := range strings.Split(csv, ",") {
		if t := strings.TrimSpace(id); t != "" {
			out[t] = true
		}
	}
	return out
}

// RecordInjectedFactIDs appends newly injected fact IDs to this session's dedup state.
func (s *Store) RecordInjectedFactIDs(sessionID string, newIDs []string) error {
	if sessionID == "" || len(newIDs) == 0 {
		return nil
	}
	seen := s.GetInjectedFactIDs(sessionID)
	for _, id := range newIDs {
		if t := strings.TrimSpace(id); t != "" {
			seen[t] = true
		}
	}
	merged := make([]string, 0, len(seen))
	for id := range seen {
		merged = append(merged, id)
	}
	sort.Strings(merged)
	// Cap stored list to keep row tiny.
	if len(merged) > 64 {
		merged = merged[len(merged)-64:]
	}
	now := time.Now().Unix()
	_, err := s.db.Exec(`
		INSERT INTO inject_state(session_id, last_prompt_hash, injected_fact_ids, session_started, updated_at)
		VALUES (?, '', ?, 0, ?)
		ON CONFLICT(session_id) DO UPDATE SET injected_fact_ids = excluded.injected_fact_ids, updated_at = excluded.updated_at
	`, sessionID, strings.Join(merged, ","), now)
	return err
}

// GetStagedFactIDs returns the set of fact IDs currently staged (not yet claimed or expired)
// for (sessionID, generationID) without marking them as permanently injected.
func (s *Store) GetStagedFactIDs(sessionID, generationID string) map[string]bool {
	out := make(map[string]bool)
	sessionID = strings.TrimSpace(sessionID)
	generationID = strings.TrimSpace(generationID)
	if sessionID == "" || generationID == "" {
		return out
	}
	now := time.Now().Unix()
	var factCSV string
	err := s.db.QueryRow(`
		SELECT fact_ids
		FROM pending_deliveries
		WHERE session_id = ? AND generation_id = ? AND expires_at > ?
	`, sessionID, generationID, now).Scan(&factCSV)
	if err != nil || strings.TrimSpace(factCSV) == "" {
		return out
	}
	for _, id := range strings.Split(factCSV, ",") {
		if t := strings.TrimSpace(id); t != "" {
			out[t] = true
		}
	}
	return out
}

// StagePendingDelivery stores recalled cards keyed by (sessionID, generationID) for deferred
// first-tool delivery (used by Cursor where beforeSubmitPrompt cannot inject context directly).
// When another prompt is submitted within the same (sessionID, generationID) before the staged
// cards are claimed, facts and context lines are atomically merged and deduplicated instead of overwritten.
// Staging NEVER marks fact IDs as injected; they are only recorded upon atomic claim.
func (s *Store) StagePendingDelivery(sessionID, generationID, host, projectKey string, factIDs []string, contextText string, ttl time.Duration) error {
	sessionID = strings.TrimSpace(sessionID)
	generationID = strings.TrimSpace(generationID)
	contextText = strings.TrimSpace(contextText)
	if sessionID == "" || generationID == "" || contextText == "" {
		return nil
	}
	if ttl <= 0 {
		ttl = 30 * time.Minute
	}
	now := time.Now().Unix()
	expiresAt := now + int64(ttl.Seconds())
	if expiresAt <= now {
		expiresAt = now + 1
	}

	conn, err := s.db.Conn(context.Background())
	if err != nil {
		return err
	}
	defer conn.Close()

	if _, err := conn.ExecContext(context.Background(), `BEGIN IMMEDIATE`); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
		}
	}()

	_, _ = conn.ExecContext(context.Background(), `DELETE FROM pending_deliveries WHERE expires_at <= ?`, now)

	var existingFactCSV, existingContext string
	err = conn.QueryRowContext(context.Background(), `
		SELECT fact_ids, context_text
		FROM pending_deliveries
		WHERE session_id = ? AND generation_id = ? AND expires_at > ?
	`, sessionID, generationID, now).Scan(&existingFactCSV, &existingContext)

	mergedIDs := mergeUniqueIDs(strings.Split(existingFactCSV, ","), factIDs)
	mergedContext := contextText
	if err == nil && strings.TrimSpace(existingContext) != "" {
		mergedContext = mergePendingContextText(existingContext, contextText)
	} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	if errors.Is(err, sql.ErrNoRows) {
		_, err = conn.ExecContext(context.Background(), `
			INSERT INTO pending_deliveries(session_id, generation_id, host, project_key, fact_ids, context_text, created_at, expires_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		`, sessionID, generationID, host, projectKey, strings.Join(mergedIDs, ","), mergedContext, now, expiresAt)
	} else {
		_, err = conn.ExecContext(context.Background(), `
			UPDATE pending_deliveries
			SET host = ?, project_key = ?, fact_ids = ?, context_text = ?, created_at = ?, expires_at = ?
			WHERE session_id = ? AND generation_id = ?
		`, host, projectKey, strings.Join(mergedIDs, ","), mergedContext, now, expiresAt, sessionID, generationID)
	}
	if err != nil {
		return err
	}
	if _, err := conn.ExecContext(context.Background(), `COMMIT`); err != nil {
		return err
	}
	committed = true
	return nil
}

func mergeUniqueIDs(lists ...[]string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, list := range lists {
		for _, id := range list {
			t := strings.TrimSpace(id)
			if t != "" && !seen[t] {
				seen[t] = true
				out = append(out, t)
			}
		}
	}
	return out
}

func parseWrappedContext(text string) (header string, lines []string, wrapped bool) {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, redact.InjectOpenTag) || !strings.HasSuffix(trimmed, redact.InjectCloseTag) {
		return "", nil, false
	}
	inner := strings.TrimPrefix(trimmed, redact.InjectOpenTag)
	inner = strings.TrimSuffix(inner, redact.InjectCloseTag)
	inner = strings.TrimSpace(strings.ReplaceAll(inner, "\r\n", "\n"))
	if inner == "" {
		return "", nil, false
	}
	rawLines := strings.Split(inner, "\n")
	header = strings.TrimSpace(rawLines[0])
	for _, ln := range rawLines[1:] {
		t := strings.TrimSpace(ln)
		if t != "" {
			lines = append(lines, t)
		}
	}
	return header, lines, true
}

func mergePendingContextText(existing, incoming string) string {
	existing = strings.TrimSpace(existing)
	incoming = strings.TrimSpace(incoming)
	if existing == "" {
		return incoming
	}
	if incoming == "" || existing == incoming {
		return existing
	}
	h1, l1, ok1 := parseWrappedContext(existing)
	h2, l2, ok2 := parseWrappedContext(incoming)
	if !ok1 || !ok2 {
		if strings.Contains(existing, incoming) {
			return existing
		}
		return existing + "\n\n" + incoming
	}

	// Pick the stricter header (cross-project warning beats single-project header) and preserve /planned note if either has it.
	header := h1
	if strings.Contains(h2, "ref:/ref-project:") && !strings.Contains(h1, "ref:/ref-project:") {
		header = h2
	} else if len(h2) > len(h1) && !strings.Contains(h1, "ref:/ref-project:") {
		header = h2
	}
	const plannedNote = " Note: entries tagged /planned are agreed-but-not-yet-implemented plans — do NOT assume they already exist in code."
	if (strings.Contains(h1, "entries tagged /planned") || strings.Contains(h2, "entries tagged /planned")) &&
		!strings.Contains(header, "entries tagged /planned") {
		header += plannedNote
	}

	var mergedLines []string
	seen := make(map[string]bool, len(l1)+len(l2))
	for _, ln := range append(l1, l2...) {
		if !seen[ln] {
			seen[ln] = true
			mergedLines = append(mergedLines, ln)
		}
	}
	return redact.InjectOpenTag + "\n" + header + "\n" + strings.Join(mergedLines, "\n") + "\n" + redact.InjectCloseTag
}

// ClaimPendingDelivery atomically claims and deletes the staged delivery for (sessionID, generationID)
// inside a BEGIN IMMEDIATE transaction, recording the delivered fact IDs into inject_state in the
// same transaction so parallel tool hooks can never deliver the same turn's cards twice.
func (s *Store) ClaimPendingDelivery(ctx context.Context, sessionID, generationID string) (string, bool, error) {
	sessionID = strings.TrimSpace(sessionID)
	generationID = strings.TrimSpace(generationID)
	if sessionID == "" || generationID == "" {
		return "", false, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	conn, err := s.db.Conn(ctx)
	if err != nil {
		return "", false, err
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return "", false, err
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
		}
	}()

	now := time.Now().Unix()
	_, _ = conn.ExecContext(ctx, `DELETE FROM pending_deliveries WHERE expires_at <= ?`, now)

	matchedGen := generationID
	var factCSV, contextText string
	err = conn.QueryRowContext(ctx, `
		SELECT fact_ids, context_text
		FROM pending_deliveries
		WHERE session_id = ? AND generation_id = ? AND expires_at > ?
	`, sessionID, generationID, now).Scan(&factCSV, &contextText)
	if errors.Is(err, sql.ErrNoRows) && generationID == sessionID {
		// Cursor's postToolUse / postToolUseFailure payloads populate generation_id with conversation_id
		// rather than the per-turn UUID sent in beforeSubmitPrompt. Fall back atomically to the latest
		// staged delivery for the same conversation_id inside this BEGIN IMMEDIATE transaction.
		err = conn.QueryRowContext(ctx, `
			SELECT generation_id, fact_ids, context_text
			FROM pending_deliveries
			WHERE session_id = ? AND expires_at > ?
			ORDER BY created_at DESC, rowid DESC
			LIMIT 1
		`, sessionID, now).Scan(&matchedGen, &factCSV, &contextText)
	}
	if errors.Is(err, sql.ErrNoRows) {
		if _, cErr := conn.ExecContext(ctx, `COMMIT`); cErr == nil {
			committed = true
		}
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}

	res, err := conn.ExecContext(ctx, `DELETE FROM pending_deliveries WHERE session_id = ? AND generation_id = ?`, sessionID, matchedGen)
	if err != nil {
		return "", false, err
	}
	if affected, aErr := res.RowsAffected(); aErr == nil && affected == 0 {
		if _, cErr := conn.ExecContext(ctx, `COMMIT`); cErr == nil {
			committed = true
		}
		return "", false, nil
	}

	// Atomically record delivered fact IDs into inject_state within the same transaction.
	if strings.TrimSpace(factCSV) != "" {
		var existingCSV string
		_ = conn.QueryRowContext(ctx, `SELECT injected_fact_ids FROM inject_state WHERE session_id = ?`, sessionID).Scan(&existingCSV)
		seen := make(map[string]bool)
		for _, id := range strings.Split(existingCSV, ",") {
			if t := strings.TrimSpace(id); t != "" {
				seen[t] = true
			}
		}
		for _, id := range strings.Split(factCSV, ",") {
			if t := strings.TrimSpace(id); t != "" {
				seen[t] = true
			}
		}
		merged := make([]string, 0, len(seen))
		for id := range seen {
			merged = append(merged, id)
		}
		sort.Strings(merged)
		if len(merged) > 64 {
			merged = merged[len(merged)-64:]
		}
		if _, err := conn.ExecContext(ctx, `
			INSERT INTO inject_state(session_id, last_prompt_hash, injected_fact_ids, session_started, updated_at)
			VALUES (?, '', ?, 0, ?)
			ON CONFLICT(session_id) DO UPDATE SET injected_fact_ids = excluded.injected_fact_ids, updated_at = excluded.updated_at
		`, sessionID, strings.Join(merged, ","), now); err != nil {
			return "", false, err
		}
	}

	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return "", false, err
	}
	committed = true
	return contextText, true, nil
}

// ClaimSessionHeaderDelivery atomically marks inject_state.session_started = 1 for sessionID inside a
// BEGIN IMMEDIATE transaction, returning true at most once per session so parallel tool hooks cannot
// deliver fallback static session headers more than once.
func (s *Store) ClaimSessionHeaderDelivery(ctx context.Context, sessionID string) (bool, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return false, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	conn, err := s.db.Conn(ctx)
	if err != nil {
		return false, err
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return false, err
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
		}
	}()

	var started int
	err = conn.QueryRowContext(ctx, `SELECT session_started FROM inject_state WHERE session_id = ?`, sessionID).Scan(&started)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if err == nil && started != 0 {
		if _, cErr := conn.ExecContext(ctx, `COMMIT`); cErr == nil {
			committed = true
		}
		return false, nil
	}

	now := time.Now().Unix()
	if _, err := conn.ExecContext(ctx, `
		INSERT INTO inject_state(session_id, last_prompt_hash, injected_fact_ids, session_started, updated_at)
		VALUES (?, '', '', 1, ?)
		ON CONFLICT(session_id) DO UPDATE SET session_started = 1, updated_at = excluded.updated_at
	`, sessionID, now); err != nil {
		return false, err
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return false, err
	}
	committed = true
	return true, nil
}

// ClearPendingDelivery deletes undelivered staged cards for a turn (or whole session if generationID is empty)
// without marking their fact IDs as injected, so undelivered facts remain eligible in future turns.
func (s *Store) ClearPendingDelivery(sessionID, generationID string) error {
	now := time.Now().Unix()
	_, _ = s.db.Exec(`DELETE FROM pending_deliveries WHERE expires_at <= ?`, now)
	sessionID = strings.TrimSpace(sessionID)
	generationID = strings.TrimSpace(generationID)
	if sessionID == "" {
		return nil
	}
	if generationID != "" && generationID != sessionID {
		_, err := s.db.Exec(`DELETE FROM pending_deliveries WHERE session_id = ? AND generation_id = ?`, sessionID, generationID)
		return err
	}
	_, err := s.db.Exec(`DELETE FROM pending_deliveries WHERE session_id = ?`, sessionID)
	return err
}

// PendingDeliveryCount returns the number of currently staged (non-expired) deferred deliveries.
func (s *Store) PendingDeliveryCount() (int64, error) {
	now := time.Now().Unix()
	var n int64
	err := s.db.QueryRow(`SELECT COUNT(*) FROM pending_deliveries WHERE expires_at > ?`, now).Scan(&n)
	return n, err
}

func (s *Store) PendingCaptureCount() (int64, error) {
	var n int64
	err := s.db.QueryRow(`SELECT COUNT(*) FROM capture_queue WHERE processed = 0`).Scan(&n)
	return n, err
}

func (s *Store) PendingMatureCaptureCount(idleGraceSec int) (int64, error) {
	if idleGraceSec <= 0 {
		return s.PendingCaptureCount()
	}
	cutoff := time.Now().Unix() - int64(idleGraceSec)
	var n int64
	err := s.db.QueryRow(`SELECT COUNT(*) FROM capture_queue WHERE processed = 0 AND created_at <= ?`, cutoff).Scan(&n)
	return n, err
}

func (s *Store) ActiveGlobalCount() (int64, error) {
	var count int64
	err := s.db.QueryRow(`SELECT count(*) FROM facts WHERE scope='global' AND status='active'`).Scan(&count)
	return count, err
}

func (s *Store) Stats(projectKey string) (Stats, error) {
	st := Stats{Watermarks: make(map[string]string)}
	st.GlobalActive, _ = s.ActiveGlobalCount()
	if projectKey != "" {
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM facts WHERE scope = 'project' AND project_key = ? AND status = 'active'`, projectKey).Scan(&st.ProjectActive)
	} else {
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM facts WHERE scope = 'project' AND status = 'active'`).Scan(&st.ProjectActive)
	}
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM facts WHERE status = 'superseded'`).Scan(&st.SupersededCount)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM facts WHERE status = 'deleted'`).Scan(&st.DeletedCount)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM projects`).Scan(&st.ProjectCount)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM native_messages WHERE status='pending'`).Scan(&st.PendingQueue)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM sync_jobs WHERE retry_at >= 0`).Scan(&st.PendingSyncJobs)
	_ = s.db.QueryRow(`SELECT COUNT(*), COUNT(CASE WHEN retry_at=? THEN 1 END) FROM sync_jobs WHERE retry_at < 0`, SyncJobNeedsReview).Scan(&st.PausedSyncJobs, &st.ReviewSyncJobs)
	st.ExpiredPlanned, _ = s.CountExpiredPlanned(projectKey)
	if projectKey != "" {
		_ = s.db.QueryRow(`SELECT COALESCE(SUM(recalled_count), 0), COALESCE(SUM(used_count), 0) FROM facts WHERE status = 'active' AND (scope = 'global' OR project_key = ?)`, projectKey).Scan(&st.RecallInjected, &st.RecallUsed)
	} else {
		_ = s.db.QueryRow(`SELECT COALESCE(SUM(recalled_count), 0), COALESCE(SUM(used_count), 0) FROM facts WHERE status = 'active'`).Scan(&st.RecallInjected, &st.RecallUsed)
	}

	rows, err := s.db.Query(`SELECT source, cursor FROM watermarks`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var src, cur string
			if rows.Scan(&src, &cur) == nil {
				st.Watermarks[src] = cur
			}
		}
	}
	return st, nil
}

func scanFacts(rows *sql.Rows) ([]Fact, error) {
	var out []Fact
	for rows.Next() {
		var f Fact
		if err := rows.Scan(factScanDest(&f)...); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

var stopWords = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "that": true, "this": true,
	"from": true, "have": true, "what": true, "how": true, "why": true, "can": true,
	"you": true, "please": true, "ok": true, "okay": true, "yes": true, "no": true,
	"are": true, "was": true, "were": true, "will": true, "would": true, "should": true,
	"could": true, "about": true, "into": true, "just": true, "also": true, "then": true,
	"than": true, "them": true, "they": true, "their": true, "there": true, "here": true,
	"codeg": true, "session": true, "http": true, "https": true,
}

// Multi-character Chinese filler/function phrases stripped before slicing real content words.
// Ordered longer-first so compound colloquial phrases split cleanly.
var cjkStopPhrases = []string{
	"我觉得", "我认为", "不知道", "有没有", "能不能", "是不是", "为什么", "怎么样", "什么时候",
	"不好意思", "顺便问下", "帮我看下", "帮我看看", "看一下", "看下", "试一下",
	"我们", "你们", "他们", "自己", "其实", "就是", "然后", "但是", "因为", "所以", "如果",
	"还有", "以及", "或者", "已经", "可以", "需要", "应该", "比较", "一下", "怎么", "什么",
	"哪里", "不是", "不会", "不要", "没有", "目前", "现在", "之前", "之后", "这个", "那个",
	"这些", "那些", "这里", "那里", "还是", "而且", "不过", "比如", "大概", "可能", "好像",
	"觉得", "知道", "明白", "希望", "想要", "打算", "准备", "开始", "继续", "完成", "做好",
	"一下吧", "了吧", "吗呢", "的话", "之类的", "一样", "这么", "那么", "非常", "特别",
	"帮我", "给我", "让我", "跟我", "好的", "可以的", "没问题", "谢谢", "收到", "稍等",
}

// Single-character Chinese particles/pronouns/connectors treated as split boundaries.
var cjkSplitChars = map[rune]bool{
	'的': true, '了': true, '吗': true, '呢': true, '吧': true, '啊': true, '呀': true, '嘛': true,
	'哦': true, '嗯': true, '和': true, '与': true, '跟': true, '把': true, '被': true, '在': true,
	'对': true, '从': true, '向': true, '给': true, '让': true, '就': true, '都': true, '也': true,
	'还': true, '很': true, '太': true, '更': true, '最': true, '只': true, '才': true, '又': true,
	'再': true, '要': true, '会': true, '能': true, '想': true, '看': true, '说': true, '做': true,
	'用': true, '去': true, '来': true, '是': true, '有': true, '我': true, '你': true, '他': true,
	'她': true, '它': true, '这': true, '那': true, '个': true, '些': true, '着': true, '过': true,
	'得': true, '地': true, '而': true, '且': true, '或': true, '但': true, '却': true, '并': true,
	'不': true, '没': true, '别': true, '挺': true,
}

func extractQueryTokens(query string) []string {
	query = strings.TrimSpace(redact.StripInjected(query))
	if query == "" {
		return nil
	}

	const maxTokens = 16
	seen := make(map[string]bool)
	var techTokens []string
	var cjkTokens []string

	addTech := func(tok string) {
		tok = strings.Trim(strings.ToLower(strings.TrimSpace(tok)), "._-")
		if len(tok) < 2 || stopWords[tok] || isPureNumberOrBullet(tok) || seen[tok] {
			return
		}
		seen[tok] = true
		techTokens = append(techTokens, tok)
	}
	addCJK := func(tok string) {
		tok = strings.TrimSpace(tok)
		if len([]rune(tok)) < 2 || seen[tok] {
			return
		}
		seen[tok] = true
		cjkTokens = append(cjkTokens, tok)
	}

	// Pass 1: Extract ALL English/code/CLI/model/path identifiers first so Chinese chatter never crowds them out.
	var asciiBuf []rune
	flushASCII := func() {
		if len(asciiBuf) >= 2 {
			addTech(string(asciiBuf))
		}
		asciiBuf = asciiBuf[:0]
	}
	for _, r := range query {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			asciiBuf = append(asciiBuf, r)
		} else {
			flushASCII()
		}
	}
	flushASCII()

	// Pass 2: Strip multi-char Chinese colloquial fillers, then split on particles/punctuation
	// so real Chinese content words remain intact.
	cjkInput := query
	for _, phrase := range cjkStopPhrases {
		if strings.Contains(cjkInput, phrase) {
			cjkInput = strings.ReplaceAll(cjkInput, phrase, " ")
		}
	}

	var seg []rune
	flushCJK := func() {
		n := len(seg)
		if n >= 2 {
			if n <= 4 {
				addCJK(string(seg))
			}
			// Emit overlapping 2-char bigrams (stride 1) for 3+ char segments so 2-char nouns are never split across boundaries.
			if n >= 3 {
				for i := 0; i <= n-2 && len(cjkTokens) < maxTokens; i++ {
					addCJK(string(seg[i : i+2]))
				}
			}
		}
		seg = seg[:0]
	}

	for _, r := range cjkInput {
		if unicode.Is(unicode.Han, r) && !cjkSplitChars[r] {
			seg = append(seg, r)
		} else {
			flushCJK()
		}
	}
	flushCJK()

	// Merge: technical/English tokens always take priority, then clean Chinese content terms.
	out := make([]string, 0, maxTokens)
	out = append(out, techTokens...)
	for _, tok := range cjkTokens {
		if len(out) >= maxTokens {
			break
		}
		out = append(out, tok)
	}
	if len(out) > maxTokens {
		out = out[:maxTokens]
	}
	return out
}

func isPureNumberOrBullet(s string) bool {
	hasLetter := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			hasLetter = true
			break
		}
	}
	// Keep 4-digit ports (e.g., 8080, 5432), drop short numbering/bullets like "1", "2.", "10".
	if !hasLetter && len(s) < 4 {
		return true
	}
	return false
}

// ListProjectKeysWithActiveFacts returns every project_key holding at least one active fact (sorted).
func (s *Store) ListProjectKeysWithActiveFacts() ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT project_key FROM facts WHERE scope = 'project' AND status = 'active' AND project_key != '' ORDER BY project_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}
