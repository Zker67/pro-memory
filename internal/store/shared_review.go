package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Zker67/pro-memory/internal/redact"
)

// Take SQLite's writer lock before reading permissions, the proposal or its
// target. A deferred read upgraded after another process commits can otherwise
// fail with SQLITE_BUSY_SNAPSHOT or act on stale authorization.
func (s *Store) sharedWriter(ctx context.Context, create bool) (*sql.Tx, error) {
	exists, err := s.hasShared(ctx)
	if err != nil {
		return nil, err
	}
	if !exists {
		if !create {
			return nil, sql.ErrNoRows
		}
		if _, err = s.db.ExecContext(ctx, sharedSchema); err != nil {
			return nil, err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE shared_proposals SET status=status WHERE 0`); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	return tx, nil
}

func authorizeSharedTx(tx *sql.Tx, p SharedProposal) error {
	if p.ProjectKey != "" {
		var allowed bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM projects WHERE project_key=?
              AND status='active' AND role IN ('project','hub'))`, p.ProjectKey).Scan(&allowed); err != nil {
			return err
		}
		if !allowed {
			return ErrSharedUnavailable
		}
	}
	return checkSharedPolicyTx(tx, p)
}

func sharedTargetTx(tx *sql.Tx, p SharedProposal, now int64) (Fact, error) {
	if p.TargetID == "" {
		return Fact{}, nil
	}
	var f Fact
	err := tx.QueryRow(`SELECT `+factColumns+` FROM facts WHERE id=?`, p.TargetID).Scan(factScanDest(&f)...)
	if !errors.Is(err, sql.ErrNoRows) && err != nil {
		return Fact{}, err
	}
	if f.Status != StatusActive || f.IsExpiredPlanned(now) || f.Scope != p.Scope || f.ProjectKey != p.factOwner() || SharedVersion(f) != p.TargetVersion {
		return Fact{}, ErrSharedConflict
	}
	if NormalizeContentHash(f.Content) == NormalizeContentHash(p.Content) {
		return Fact{}, ErrDuplicate{ID: f.ID}
	}
	return f, nil
}

func sharedByIDTx(tx *sql.Tx, id string) (SharedProposal, error) {
	return scanShared(tx.QueryRow(`SELECT `+sharedColumns+` FROM shared_proposals WHERE id=?`, id))
}

func sharedKey(p SharedProposal) string {
	return sharedDigest(p.Scope, p.ProjectKey, p.TargetID, p.TargetVersion, p.Category, NormalizeContentHash(p.Content), p.EvidenceHash)
}

// Keep a prior decision or valid pending citation across clients. A stale
// reference cannot block a new, authorized citation forever. Detaching the
// key retires its right to apply, but preserves the old review for dismissal.
func sharedReplayTx(tx *sql.Tx, key string, p SharedProposal, staleID string) (SharedProposal, error) {
	old, err := scanShared(tx.QueryRow(`SELECT `+sharedColumns+` FROM shared_proposals WHERE dedup_key=?`, key))
	if errors.Is(err, sql.ErrNoRows) {
		if staleID != "" {
			return SharedProposal{}, ErrSharedConflict
		}
		return SharedProposal{}, nil
	}
	if err != nil {
		return SharedProposal{}, err
	}
	if staleID != "" && staleID != old.ID {
		// Another reviewer may already have replaced this specific citation.
		// Return the winning receipt without retiring the newly selected source.
		prior, err := sharedByIDTx(tx, staleID)
		if errors.Is(err, sql.ErrNoRows) || err == nil && sharedKey(prior) != key {
			return SharedProposal{}, ErrSharedConflict
		}
		return old, err
	}
	if old.Status != SharedPending {
		return old, nil
	}
	err = checkSharedPolicyTx(tx, old)
	if err != nil && !errors.Is(err, ErrSharedUnavailable) && !errors.Is(err, ErrSharedConflict) {
		return SharedProposal{}, err
	}
	revised := old.NativeGrant != "" && old.NativeGrant == p.NativeGrant && old.NativeRef == p.NativeRef && old.SourceVersion != p.SourceVersion
	if err == nil && !revised && staleID == "" {
		return old, nil
	}
	_, err = tx.Exec(`UPDATE shared_proposals SET dedup_key=NULL WHERE id=? AND dedup_key=? AND status='pending'`, old.ID, key)
	return SharedProposal{}, err
}

// SubmitShared records an immutable review item. Replay of the same evidence
// and conclusion, including from another client, cannot reopen a decision.
func (s *Store) SubmitShared(ctx context.Context, p SharedProposal) (SharedProposal, error) {
	return s.submitShared(ctx, p, "")
}

// ReplaceStaleShared is for the trusted service after it has checked a file
// or history reference outside the write transaction. The old receipt is a
// compare-and-swap guard, never permission to change the conclusion or scope.
func (s *Store) ReplaceStaleShared(ctx context.Context, p SharedProposal, oldID string) (SharedProposal, error) {
	if oldID == "" {
		return SharedProposal{}, ErrSharedConflict
	}
	return s.submitShared(ctx, p, oldID)
}

func (s *Store) submitShared(ctx context.Context, p SharedProposal, staleID string) (SharedProposal, error) {
	p.Content = strings.TrimSpace(redact.Sanitize(p.Content))
	p.Evidence = strings.TrimSpace(redact.Sanitize(p.Evidence))
	p.Agent = strings.TrimSpace(redact.Sanitize(p.Agent))
	if p.Scope != ScopeGlobal && p.Scope != ScopeProject || p.Scope == ScopeProject && strings.TrimSpace(p.ProjectKey) == "" ||
		!IsFactCategory(p.Category) || p.Content == "" || utf8.RuneCountInString(p.Content) > MaxFactRunes ||
		(p.TargetID == "") != (p.TargetVersion == "") {
		return SharedProposal{}, errors.New("invalid memory suggestion or target version")
	}
	if p.EvidenceHash == "" {
		p.EvidenceHash = NormalizeContentHash(p.Evidence)
	}
	if p.EvidenceHash == "" {
		return SharedProposal{}, errors.New("suggestion evidence is required")
	}
	key := sharedKey(p)
	p.Status, p.FactID, p.OldContent = SharedPending, "", ""
	tx, err := s.sharedWriter(ctx, true)
	if err != nil {
		return SharedProposal{}, err
	}
	defer tx.Rollback()
	if err = authorizeSharedTx(tx, p); err != nil {
		return SharedProposal{}, err
	}
	existing, err := sharedReplayTx(tx, key, p, staleID)
	if err != nil || (existing.ID != "" && existing.Status != SharedPending) {
		return existing, err
	}
	p.CreatedAt = time.Now().Unix()
	target, err := sharedTargetTx(tx, p, p.CreatedAt)
	if err != nil {
		return SharedProposal{}, err
	}
	if existing.ID != "" {
		return existing, nil
	}
	p.ID = "sp_" + uuid.NewString()
	p.OldContent = redact.Sanitize(target.Content)
	p.UpdatedAt = p.CreatedAt
	if err = insertSharedTx(ctx, tx, key, p); err != nil {
		return SharedProposal{}, err
	}
	if err = tx.Commit(); err != nil {
		return SharedProposal{}, err
	}
	return p, nil
}

func insertSharedTx(ctx context.Context, tx *sql.Tx, key any, p SharedProposal) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO shared_proposals (dedup_key,`+sharedColumns+`) VALUES (
        ?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, key, p.ID, p.Status, p.Scope, p.ProjectKey, p.Category, p.Content, p.TargetID, p.TargetVersion, p.OldContent,
		p.Agent, p.Evidence, p.EvidenceHash, p.NativeGrant, p.NativeRef, p.Session, p.SourceVersion, p.FactID, p.MessageID, p.CreatedAt, p.UpdatedAt)
	return err
}

// DecideShared commits the decision with its fact mutation. A repeated decision
// returns the original receipt and no new change. Opposite decisions conflict.
func (s *Store) DecideShared(ctx context.Context, p SharedProposal, accept bool, o EditOptions) (SharedProposal, EditResult, error) {
	tx, err := s.sharedWriter(ctx, false)
	if err != nil {
		return SharedProposal{}, EditResult{}, err
	}
	defer tx.Rollback()
	saved, err := sharedByIDTx(tx, p.ID)
	if err != nil {
		return SharedProposal{}, EditResult{}, err
	}
	decision := SharedRejected
	if accept {
		decision = SharedAccepted
	}
	if saved.Status == decision {
		return saved, EditResult{}, nil
	}
	// A stale or modified preview cannot approve different material. Always
	// apply the stored values, never a caller's patch or a manual override.
	if saved.Status != SharedPending || saved != p {
		return SharedProposal{}, EditResult{}, ErrSharedConflict
	}
	if o.Now <= 0 {
		o.Now = time.Now().Unix()
	}
	var result EditResult
	if accept {
		if err = authorizeSharedTx(tx, saved); err != nil {
			return SharedProposal{}, EditResult{}, err
		}
		result, err = applySharedTx(tx, saved, o)
		if err != nil {
			return SharedProposal{}, EditResult{}, err
		}
		saved.FactID = result.Fact.ID
	}
	saved.Status, saved.UpdatedAt = decision, o.Now
	res, err := tx.ExecContext(ctx, `UPDATE shared_proposals SET status=?,fact_id=?,updated_at=?
        WHERE id=? AND status='pending' AND (dedup_key IS NOT NULL OR ?='rejected')`, saved.Status, saved.FactID, saved.UpdatedAt, saved.ID, decision)
	if err != nil {
		return SharedProposal{}, EditResult{}, err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		if err == nil {
			err = ErrSharedConflict
		}
		return SharedProposal{}, EditResult{}, err
	}
	if err = tx.Commit(); err != nil {
		return SharedProposal{}, EditResult{}, err
	}
	return saved, result, nil
}

func applySharedTx(tx *sql.Tx, p SharedProposal, o EditOptions) (EditResult, error) {
	owner := p.factOwner()
	old, err := sharedTargetTx(tx, p, o.Now)
	if err != nil {
		return EditResult{}, err
	}
	// Case and whitespace changes do not turn the same conclusion into new
	// evidence. Do not refresh an existing fact's TTL or touch its metadata.
	hash := NormalizeContentHash(p.Content)
	var dup string
	err = tx.QueryRow(`SELECT id FROM facts WHERE scope=? AND project_key=? AND status='active'
        AND content_hash=? LIMIT 1`, p.Scope, owner, hash).Scan(&dup)
	if err == nil {
		return EditResult{}, ErrDuplicate{ID: dup}
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return EditResult{}, err
	}
	if old.ID != "" {
		o.OverrideTombstone = false
		return editFactTx(tx, old, FactPatch{Content: &p.Content, Category: &p.Category}, o, SourceReviewed)
	}
	tomb, err := tombstoneTx(tx, p.Scope, owner, p.Content, o.TombstoneDays, o.Now)
	if err != nil {
		return EditResult{}, err
	}
	if tomb != "" {
		return EditResult{}, ErrTombstoned{ID: tomb}
	}
	f := Fact{ID: "mem_" + uuid.NewString()[:12], Scope: p.Scope, ProjectKey: owner, Category: p.Category, Content: p.Content,
		Source: SourceReviewed, Status: StatusActive, Confidence: 1, CreatedAt: o.Now, UpdatedAt: o.Now, ExpiresAt: PlannedExpiry(p.Category, o.PlannedTTLDays, o.Now)}
	_, err = tx.Exec(`INSERT INTO facts(id,scope,project_key,category,content,source,status,confidence,created_at,updated_at,expires_at,content_hash)
        VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, f.ID, f.Scope, f.ProjectKey, f.Category, f.Content, f.Source, f.Status, f.Confidence, f.CreatedAt, f.UpdatedAt, f.ExpiresAt, hash)
	if err != nil {
		return EditResult{}, err
	}
	return EditResult{Fact: f, Changed: true}, nil
}
