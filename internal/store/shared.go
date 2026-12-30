package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
)

const (
	SourceReviewed = "reviewed"
	SharedPending  = "pending"
	SharedAccepted = "accepted"
	SharedRejected = "rejected"
)

var (
	ErrSharedConflict    = errors.New("suggestion or target changed; review again")
	ErrSharedUnavailable = errors.New("suggestion project is unavailable or read-only")
)

// SharedProposal is local review material. ProjectKey records where the
// suggestion originated, even when an accepted fact will have global scope.
// Evidence, source references and old text never travel with the fact.
type SharedProposal struct {
	ID            string `json:"id"`
	Status        string `json:"status"`
	Scope         string `json:"scope"`
	ProjectKey    string `json:"project_key"`
	Category      string `json:"category"`
	Content       string `json:"content"`
	TargetID      string `json:"target_id,omitempty"`
	TargetVersion string `json:"target_version,omitempty"`
	OldContent    string `json:"old_content,omitempty"`
	Agent         string `json:"agent"`
	Evidence      string `json:"evidence"`
	EvidenceHash  string `json:"evidence_hash"`
	NativeGrant   string `json:"native_grant,omitempty"`
	NativeRef     string `json:"native_ref,omitempty"`
	Session       string `json:"session,omitempty"`
	SourceVersion string `json:"source_version,omitempty"`
	FactID        string `json:"fact_id,omitempty"`
	MessageID     int64  `json:"message_id,omitempty"`
	CreatedAt     int64  `json:"created_at"`
	UpdatedAt     int64  `json:"updated_at"`
}

// Do not install review storage on Open or from a read-only query. Only
// accepted changes enter facts and thus its FTS triggers, exports and hooks.
const sharedSchema = `CREATE TABLE IF NOT EXISTS shared_proposals (
    id TEXT PRIMARY KEY,
    dedup_key TEXT UNIQUE,
    status TEXT NOT NULL CHECK(status IN ('pending','accepted','rejected')),
    scope TEXT NOT NULL CHECK(scope IN ('global','project')),
    project_key TEXT NOT NULL, category TEXT NOT NULL, content TEXT NOT NULL,
    target_id TEXT NOT NULL, target_version TEXT NOT NULL, old_content TEXT NOT NULL,
    agent TEXT NOT NULL, evidence TEXT NOT NULL, evidence_hash TEXT NOT NULL,
    native_grant TEXT NOT NULL, native_ref TEXT NOT NULL, session TEXT NOT NULL,
    source_version TEXT NOT NULL, fact_id TEXT NOT NULL, message_id INTEGER NOT NULL,
    created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL,
    CHECK ((status='accepted')=(fact_id<>''))
);
CREATE INDEX IF NOT EXISTS shared_project_status ON shared_proposals(project_key,status,created_at DESC);
CREATE INDEX IF NOT EXISTS shared_status ON shared_proposals(status,created_at DESC);`

const sharedColumns = `id,status,scope,project_key,category,content,target_id,target_version,old_content,
    agent,evidence,evidence_hash,native_grant,native_ref,session,source_version,fact_id,message_id,created_at,updated_at`

func scanShared(row interface{ Scan(...any) error }) (SharedProposal, error) {
	var p SharedProposal
	err := row.Scan(&p.ID, &p.Status, &p.Scope, &p.ProjectKey, &p.Category, &p.Content, &p.TargetID, &p.TargetVersion, &p.OldContent,
		&p.Agent, &p.Evidence, &p.EvidenceHash, &p.NativeGrant, &p.NativeRef, &p.Session, &p.SourceVersion, &p.FactID, &p.MessageID, &p.CreatedAt, &p.UpdatedAt)
	return p, err
}

func sharedDigest(values ...any) string {
	raw, _ := json.Marshal(values)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// SharedVersion detects even same-second metadata edits, without invalidating
// an open review when another client merely recalls the fact.
func SharedVersion(f Fact) string {
	return sharedDigest(f.ID, f.Scope, f.ProjectKey, f.Category, f.Content, f.Tags, f.Status, f.SupersededBy,
		f.Source, f.Confidence, f.CreatedAt, f.UpdatedAt, f.VerifiedAt, f.ExpiresAt, f.DeletedAt)
}

func (p SharedProposal) factOwner() string {
	if p.Scope == ScopeGlobal {
		return ""
	}
	return p.ProjectKey
}

func (s *Store) hasShared(ctx context.Context) (bool, error) {
	var ok bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='shared_proposals')`).Scan(&ok)
	return ok, err
}

func (s *Store) SharedByID(ctx context.Context, id string) (SharedProposal, error) {
	if ok, err := s.hasShared(ctx); err != nil || !ok {
		if err == nil {
			err = sql.ErrNoRows
		}
		return SharedProposal{}, err
	}
	return scanShared(s.db.QueryRowContext(ctx, `SELECT `+sharedColumns+` FROM shared_proposals WHERE id=?`, id))
}

// ListShared pages only the review queue. Count and items share one snapshot.
func (s *Store) ListShared(ctx context.Context, status, projectKey string, limit, offset int) ([]SharedProposal, int, error) {
	if ok, err := s.hasShared(ctx); err != nil || !ok {
		return nil, 0, err
	}
	var filters []string
	var args []any
	if status != "" && status != "all" {
		filters = append(filters, "status=?")
		args = append(args, status)
	}
	if projectKey != "" {
		filters = append(filters, "project_key=?")
		args = append(args, projectKey)
	}
	from := " FROM shared_proposals"
	if len(filters) > 0 {
		from += " WHERE " + strings.Join(filters, " AND ")
	}
	if limit <= 0 {
		limit = 50
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	var total int
	if err = tx.QueryRowContext(ctx, "SELECT count(*)"+from, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+sharedColumns+from+" ORDER BY created_at DESC, rowid DESC LIMIT ? OFFSET ?", append(args, min(limit, 200), max(offset, 0))...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []SharedProposal
	for rows.Next() {
		p, err := scanShared(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, p)
	}
	return out, total, rows.Err()
}
