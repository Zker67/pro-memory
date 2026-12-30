package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/redact"
)

// AdoptNative commits a trusted local conclusion and its citation together.
// No external suggestion is approved and no native file is written.
func (s *Store) AdoptNative(ctx context.Context, owner project.Identity, p SharedProposal, o EditOptions, recheck func(context.Context, SharedGrant) error) (Fact, error) {
	if recheck == nil || owner.Key == "" || owner.Key == ScopeGlobal || owner.Root == "" || owner.Key != p.ProjectKey ||
		p.Scope != ScopeProject && p.Scope != ScopeGlobal || !IsFactCategory(p.Category) ||
		p.NativeGrant == "" || p.NativeRef == "" || p.Agent == "" || p.SourceVersion == "" ||
		p.EvidenceHash == "" || p.EvidenceHash != NormalizeContentHash(p.Evidence) ||
		p.TargetID != "" || p.TargetVersion != "" || p.Session != "" || p.MessageID != 0 ||
		strings.TrimSpace(p.Content) == "" || utf8.RuneCountInString(p.Content) > MaxFactRunes || redact.Sanitize(p.Content) != p.Content {
		return Fact{}, ErrSharedConflict
	}
	tx, err := s.sharedWriter(ctx, true)
	if err != nil {
		return Fact{}, err
	}
	defer tx.Rollback()
	// A concurrent revocation or registry change after the preview wins.
	var root string
	g := SharedGrant{ID: p.NativeGrant, Agent: p.Agent}
	err = tx.QueryRowContext(ctx, `SELECT p.root,g.path,g.project_key FROM projects p JOIN shared_grants g
		ON g.id=? AND g.agent=? AND g.project_key IN ('',p.project_key)
		WHERE p.project_key=? AND p.status='active' AND p.role IN ('project','hub')`,
		p.NativeGrant, p.Agent, owner.Key).Scan(&root, &g.Path, &g.ProjectKey)
	if errors.Is(err, sql.ErrNoRows) || err == nil && project.RootID(root) != project.RootID(owner.Root) {
		return Fact{}, ErrSharedUnavailable
	}
	if err != nil {
		return Fact{}, err
	}
	if err = recheckAdoption(ctx, g, recheck); err != nil {
		return Fact{}, err
	}
	o.Now = time.Now().Unix()
	result, err := applySharedTx(tx, p, o)
	if err != nil {
		return Fact{}, err
	}
	// Keep only the reference and hashes. A local citation must not claim
	// a deduplication key used by the external review queue.
	p.ID, p.Status, p.FactID = "sp_"+uuid.NewString(), SharedAccepted, result.Fact.ID
	p.CreatedAt, p.UpdatedAt = o.Now, o.Now
	p.Evidence, p.OldContent = "", ""
	if err = insertSharedTx(ctx, tx, nil, p); err != nil {
		return Fact{}, err
	}
	if err = tx.Commit(); err != nil {
		return Fact{}, err
	}
	return result.Fact, nil
}

// The read-only callback receives the transaction's current grant, never the
// transaction or a store handle. A blocked filesystem call must not keep the
// writer locked, even on filesystems without cancellable reads.
func recheckAdoption(ctx context.Context, g SharedGrant, recheck func(context.Context, SharedGrant) error) error {
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- recheck(ctx, g) }()
	select {
	case err := <-done:
		if err != nil {
			return err
		}
		return ctx.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}
