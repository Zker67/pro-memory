package store

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Zker67/pro-memory/internal/redact"
)

// SourceManualEdit marks the row a hand edit wrote in place of the one it supersedes.
const SourceManualEdit = "manual_edit"

// maxLineageDepth bounds lineage walks so corrupted superseded_by cycles cannot loop forever.
const maxLineageDepth = 50

// ErrFactNotActive is returned when a fact to edit, verify or forget is no longer active
// (superseded or deleted meanwhile, for instance by a concurrent edit or consolidation).
var ErrFactNotActive = errors.New("fact is not active")

// ErrFactNotDeleted is returned when a fact to restore is not in the trash.
var ErrFactNotDeleted = errors.New("fact is not deleted")

// ErrTombstoned is returned when the text being written was deleted in the same scope within the
// tombstone window; ID is that deleted fact. Callers may restore it, or write anyway with override.
type ErrTombstoned struct{ ID string }

func (e ErrTombstoned) Error() string {
	return fmt.Sprintf("the same text was forgotten recently (fact %s); restore it or save anyway", e.ID)
}

// ErrDuplicate is returned when another active fact in the target scope already holds the same text.
type ErrDuplicate struct{ ID string }

func (e ErrDuplicate) Error() string {
	return fmt.Sprintf("an active fact with the same text already exists (fact %s)", e.ID)
}

// FactPatch is a hand edit of a fact; nil fields are kept. Scope/ProjectKey move the fact: set Scope to
// ScopeGlobal (ProjectKey ignored) or ScopeProject with a registered ProjectKey.
type FactPatch struct {
	Content    *string
	Category   *string
	Tags       *string
	Scope      *string
	ProjectKey *string
}

// EditOptions carries the configuration an edit needs.
type EditOptions struct {
	PlannedTTLDays int
	TombstoneDays  int
	// OverrideTombstone writes even when the text matches a recent tombstone, clearing that tombstone.
	OverrideTombstone bool
	Now               int64
}

// EditResult tells what an edit wrote. Changed is false when the patch matched the fact already;
// Superseded is true when a new row (Fact) replaced Old.
type EditResult struct {
	Fact       Fact
	Old        Fact
	Changed    bool
	Superseded bool
}

func getFactTx(tx *sql.Tx, id string) (Fact, error) {
	var f Fact
	err := tx.QueryRow(`SELECT `+factColumns+` FROM facts WHERE id = ?`, id).Scan(factScanDest(&f)...)
	if errors.Is(err, sql.ErrNoRows) {
		return Fact{}, fmt.Errorf("fact %q not found", id)
	}
	return f, err
}

func activeDuplicateTx(tx *sql.Tx, scope, projectKey, content, excludeID string) (string, error) {
	var id string
	err := tx.QueryRow(`
		SELECT id FROM facts
		WHERE scope = ? AND project_key = ? AND status = 'active' AND id != ? AND lower(trim(content)) = lower(trim(?))
		LIMIT 1`, scope, projectKey, excludeID, content).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

func tombstoneTx(tx *sql.Tx, scope, projectKey, content string, days int, now int64) (string, error) {
	hash := NormalizeContentHash(content)
	if days <= 0 || hash == "" {
		return "", nil
	}
	var id string
	err := tx.QueryRow(`
		SELECT id FROM facts
		WHERE scope = ? AND project_key = ? AND status = 'deleted' AND content_hash = ? AND deleted_at >= ?
		ORDER BY deleted_at DESC LIMIT 1`, scope, projectKey, hash, now-int64(days)*86400).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// EditFact applies a hand edit. Category and tag changes update the row in place; a new text or a new
// owner writes a new row (source manual_edit) that supersedes the old one and carries its recall
// counters and verification over, so the lineage keeps every version.
func (s *Store) EditFact(id string, p FactPatch, o EditOptions) (EditResult, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return EditResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	old, err := getFactTx(tx, strings.TrimSpace(id))
	if err != nil {
		return EditResult{}, err
	}
	res, err := editFactTx(tx, old, p, o, SourceManualEdit)
	if err != nil {
		return EditResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return EditResult{}, err
	}
	return res, nil
}

// The caller loads old and commits the transaction. A reviewed correction
// and its decision must commit together, using the same lineage as hand edits.
func editFactTx(tx *sql.Tx, old Fact, p FactPatch, o EditOptions, source string) (EditResult, error) {
	now := o.Now
	if now <= 0 {
		now = time.Now().Unix()
	}
	if old.Status != StatusActive {
		return EditResult{}, fmt.Errorf("%w: %s is %s", ErrFactNotActive, old.ID, old.Status)
	}

	nf := old
	if p.Content != nil {
		nf.Content = strings.TrimSpace(redact.Sanitize(*p.Content))
		if nf.Content == "" {
			return EditResult{}, errors.New("fact content cannot be empty")
		}
	}
	if p.Category != nil {
		nf.Category = strings.TrimSpace(*p.Category)
		if !IsFactCategory(nf.Category) {
			return EditResult{}, fmt.Errorf("unknown category %q", nf.Category)
		}
	}
	if p.Tags != nil {
		nf.Tags = normalizeTags(*p.Tags)
	}
	if p.Scope != nil {
		switch *p.Scope {
		case ScopeGlobal:
			nf.Scope, nf.ProjectKey = ScopeGlobal, ""
		case ScopeProject:
			key := ""
			if p.ProjectKey != nil {
				key = strings.TrimSpace(*p.ProjectKey)
			}
			if key == "" {
				return EditResult{}, errors.New("project_key is required to move a fact into a project")
			}
			var exists int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM projects WHERE project_key = ?`, key).Scan(&exists); err != nil {
				return EditResult{}, err
			}
			if exists == 0 {
				return EditResult{}, fmt.Errorf("project %q is not registered", key)
			}
			nf.Scope, nf.ProjectKey = ScopeProject, key
		default:
			return EditResult{}, fmt.Errorf("invalid scope %q", *p.Scope)
		}
	}

	contentChanged := nf.Content != old.Content
	ownerChanged := nf.Scope != old.Scope || nf.ProjectKey != old.ProjectKey
	if contentChanged && utf8.RuneCountInString(nf.Content) > MaxFactRunes {
		return EditResult{}, fmt.Errorf("fact content is %d characters; keep it within %d (split it into several facts)", utf8.RuneCountInString(nf.Content), MaxFactRunes)
	}
	// Planned facts get a TTL when they become planned and lose it when they stop being planned.
	if nf.Category != old.Category {
		switch {
		case nf.Category == CategoryPlanned && nf.ExpiresAt == 0:
			nf.ExpiresAt = PlannedExpiry(CategoryPlanned, o.PlannedTTLDays, now)
		case nf.Category != CategoryPlanned:
			nf.ExpiresAt = 0
		}
	}

	if !contentChanged && !ownerChanged {
		if nf.Category == old.Category && nf.Tags == old.Tags {
			return EditResult{Fact: old, Old: old}, nil
		}
		if _, err := tx.Exec(`UPDATE facts SET category = ?, tags = ?, expires_at = ?, updated_at = ? WHERE id = ? AND status = 'active'`,
			nf.Category, nf.Tags, nf.ExpiresAt, now, old.ID); err != nil {
			return EditResult{}, err
		}
		nf.UpdatedAt = now
		return EditResult{Fact: nf, Old: old, Changed: true}, nil
	}

	dup, err := activeDuplicateTx(tx, nf.Scope, nf.ProjectKey, nf.Content, old.ID)
	if err != nil {
		return EditResult{}, err
	}
	if dup != "" {
		return EditResult{}, ErrDuplicate{ID: dup}
	}
	tomb, err := tombstoneTx(tx, nf.Scope, nf.ProjectKey, nf.Content, o.TombstoneDays, now)
	if err != nil {
		return EditResult{}, err
	}
	if tomb != "" && !o.OverrideTombstone {
		return EditResult{}, ErrTombstoned{ID: tomb}
	}
	hash := NormalizeContentHash(nf.Content)
	if tomb != "" {
		if _, err := tx.Exec(`UPDATE facts SET content_hash = '' WHERE scope = ? AND project_key = ? AND status = 'deleted' AND content_hash = ?`,
			nf.Scope, nf.ProjectKey, hash); err != nil {
			return EditResult{}, err
		}
	}

	nf.ID = "mem_" + uuid.NewString()[:12]
	nf.Status = StatusActive
	nf.SupersededBy = ""
	nf.Source = source
	nf.CreatedAt, nf.UpdatedAt, nf.DeletedAt = now, now, 0
	if _, err := tx.Exec(`
		INSERT INTO facts(id, scope, project_key, category, content, tags, status, superseded_by, source, confidence, created_at, updated_at,
			recalled_count, used_count, last_recalled_at, verified_at, expires_at, content_hash, deleted_at)
		VALUES (?, ?, ?, ?, ?, ?, 'active', '', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)`,
		nf.ID, nf.Scope, nf.ProjectKey, nf.Category, nf.Content, nf.Tags, nf.Source, nf.Confidence, nf.CreatedAt, nf.UpdatedAt,
		nf.RecalledCount, nf.UsedCount, nf.LastRecalledAt, nf.VerifiedAt, nf.ExpiresAt, hash); err != nil {
		return EditResult{}, fmt.Errorf("insert edited fact: %w", err)
	}
	res, err := tx.Exec(`UPDATE facts SET status = 'superseded', superseded_by = ?, updated_at = ? WHERE id = ? AND status = 'active'`, nf.ID, now, old.ID)
	if err != nil {
		return EditResult{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return EditResult{}, fmt.Errorf("%w: %s changed meanwhile", ErrFactNotActive, old.ID)
	}
	old.Status, old.SupersededBy, old.UpdatedAt = StatusSuperseded, nf.ID, now
	return EditResult{Fact: nf, Old: old, Changed: true, Superseded: true}, nil
}

func normalizeTags(tags string) string {
	var out []string
	seen := map[string]bool{}
	for _, t := range strings.Split(tags, ",") {
		t = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(t), "#"))
		if t == "" || seen[strings.ToLower(t)] {
			continue
		}
		seen[strings.ToLower(t)] = true
		out = append(out, t)
	}
	return strings.Join(out, ",")
}

// restoreTx brings a deleted fact back to active, re-arming its content fingerprint.
func restoreTx(tx *sql.Tx, id string, now int64) (Fact, error) {
	f, err := getFactTx(tx, id)
	if err != nil {
		return Fact{}, err
	}
	if f.Status != StatusDeleted {
		return Fact{}, fmt.Errorf("%w: %s is %s", ErrFactNotDeleted, f.ID, f.Status)
	}
	dup, err := activeDuplicateTx(tx, f.Scope, f.ProjectKey, f.Content, f.ID)
	if err != nil {
		return Fact{}, err
	}
	if dup != "" {
		return Fact{}, ErrDuplicate{ID: dup}
	}
	hash := NormalizeContentHash(f.Content)
	if _, err := tx.Exec(`UPDATE facts SET status = 'active', deleted_at = 0, content_hash = ?, updated_at = ? WHERE id = ? AND status = 'deleted'`,
		hash, now, f.ID); err != nil {
		return Fact{}, err
	}
	f.Status, f.DeletedAt, f.UpdatedAt = StatusActive, 0, now
	return f, nil
}

// RestoreFact moves a deleted fact back to active. It fails with ErrDuplicate when the same text is
// active again in its scope.
func (s *Store) RestoreFact(id string) (Fact, error) {
	out, err := s.RestoreFactsByID([]string{id})
	if err != nil {
		return Fact{}, err
	}
	return out[0], nil
}

func uniqueIDs(ids []string) ([]string, error) {
	out := distinct(ids)
	if len(out) == 0 {
		return nil, errors.New("no fact ids given")
	}
	return out, nil
}

// RestoreFactsByID restores every deleted fact in ids (full ids only) in one transaction; any failure
// rolls the whole batch back.
func (s *Store) RestoreFactsByID(ids []string) ([]Fact, error) {
	ids, err := uniqueIDs(ids)
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	out := make([]Fact, 0, len(ids))
	for _, id := range ids {
		f, err := restoreTx(tx, id, now)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, tx.Commit()
}

// ForgetFactsByID tombstones every active fact in ids (full ids only) in one transaction.
func (s *Store) ForgetFactsByID(ids []string) ([]Fact, error) {
	ids, err := uniqueIDs(ids)
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	out := make([]Fact, 0, len(ids))
	for _, id := range ids {
		f, err := getFactTx(tx, id)
		if err != nil {
			return nil, err
		}
		if f.Status != StatusActive {
			return nil, fmt.Errorf("%w: %s is %s", ErrFactNotActive, f.ID, f.Status)
		}
		if _, err := tx.Exec(`UPDATE facts SET status = 'deleted', updated_at = ?, deleted_at = ? WHERE id = ?`, now, now, f.ID); err != nil {
			return nil, err
		}
		f.Status, f.UpdatedAt, f.DeletedAt = StatusDeleted, now, now
		out = append(out, f)
	}
	return out, tx.Commit()
}

// VerifyFactsByID stamps verified_at on every active fact in ids (full ids only) in one transaction;
// planned facts are extended to now+extendDays (extendDays <= 0 keeps their expiry).
func (s *Store) VerifyFactsByID(ids []string, extendDays int) ([]Fact, error) {
	ids, err := uniqueIDs(ids)
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	newExpiry := int64(0)
	if extendDays > 0 {
		newExpiry = now + int64(extendDays)*86400
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	out := make([]Fact, 0, len(ids))
	for _, id := range ids {
		f, err := getFactTx(tx, id)
		if err != nil {
			return nil, err
		}
		if f.Status != StatusActive {
			return nil, fmt.Errorf("%w: %s is %s", ErrFactNotActive, f.ID, f.Status)
		}
		if f.Category == CategoryPlanned && newExpiry > 0 {
			f.ExpiresAt = newExpiry
		}
		if _, err := tx.Exec(`UPDATE facts SET verified_at = ?, updated_at = ?, expires_at = ? WHERE id = ?`, now, now, f.ExpiresAt, f.ID); err != nil {
			return nil, err
		}
		f.VerifiedAt, f.UpdatedAt = now, now
		out = append(out, f)
	}
	return out, tx.Commit()
}

// ResolveFactID turns an id or a unique id prefix into a full id among facts in status ("" for any).
func (s *Store) ResolveFactID(idOrPrefix, status string) (string, error) {
	idOrPrefix = strings.TrimSpace(idOrPrefix)
	if idOrPrefix == "" {
		return "", errors.New("fact id cannot be empty")
	}
	var exact string
	if err := s.db.QueryRow(`SELECT id FROM facts WHERE id = ?`, idOrPrefix).Scan(&exact); err == nil {
		return exact, nil
	}
	q := `SELECT id FROM facts WHERE id LIKE ? ` + exactSearchLikeEscapeSQL
	args := []any{EscapeLike(idOrPrefix) + "%"}
	if status != "" {
		q += ` AND status = ?`
		args = append(args, status)
	}
	rows, err := s.db.Query(q+` LIMIT 2`, args...)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return "", err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	switch len(ids) {
	case 0:
		return "", fmt.Errorf("no fact matching %q", idOrPrefix)
	case 1:
		return ids[0], nil
	}
	return "", fmt.Errorf("%q matches several facts; give more of the id", idOrPrefix)
}

// FactLineage returns every version related to id through superseded_by, oldest first: the rows it
// replaced (merges may fan in) and the rows that replaced it. The walk stops after maxLineageDepth
// steps so a corrupted cycle cannot loop.
func (s *Store) FactLineage(id string) ([]Fact, error) {
	start, err := s.GetFact(strings.TrimSpace(id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("fact %q not found", id)
	}
	if err != nil {
		return nil, err
	}
	seen := map[string]Fact{start.ID: start}
	// Forward: follow superseded_by to the newest version.
	frontier := []string{start.ID}
	cur := start
	for depth := 0; depth < maxLineageDepth && cur.SupersededBy != ""; depth++ {
		if _, ok := seen[cur.SupersededBy]; ok {
			break
		}
		next, err := s.GetFact(cur.SupersededBy)
		if err != nil {
			break // the successor was never synced to this machine
		}
		seen[next.ID] = next
		frontier = append(frontier, next.ID)
		cur = next
	}
	// Backward from every version on that chain: rows whose superseded_by points into the frontier,
	// so the facts merged into a later version show up too.
	for depth := 0; depth < maxLineageDepth && len(frontier) > 0; depth++ {
		args := make([]any, len(frontier))
		for i, f := range frontier {
			args[i] = f
		}
		rows, err := s.db.Query(`SELECT `+factColumns+` FROM facts WHERE superseded_by IN (`+placeholders(len(frontier))+`)`, args...)
		if err != nil {
			return nil, err
		}
		prev, err := scanFacts(rows)
		rows.Close()
		if err != nil {
			return nil, err
		}
		frontier = frontier[:0]
		for _, f := range prev {
			if _, ok := seen[f.ID]; ok {
				continue
			}
			seen[f.ID] = f
			frontier = append(frontier, f.ID)
		}
	}
	out := make([]Fact, 0, len(seen))
	for _, f := range seen {
		out = append(out, f)
	}
	// Order by supersession first (hops to the newest version), so versions written in the same second
	// still read oldest first; then by creation time.
	hops := make(map[string]int, len(out))
	for _, f := range out {
		n, cur := 0, f
		for n < maxLineageDepth && cur.SupersededBy != "" {
			next, ok := seen[cur.SupersededBy]
			if !ok {
				break
			}
			n++
			cur = next
		}
		hops[f.ID] = n
	}
	sort.Slice(out, func(i, j int) bool {
		if hops[out[i].ID] != hops[out[j].ID] {
			return hops[out[i].ID] > hops[out[j].ID]
		}
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		if out[i].UpdatedAt != out[j].UpdatedAt {
			return out[i].UpdatedAt < out[j].UpdatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}
