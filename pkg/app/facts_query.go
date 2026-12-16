package app

import (
	"context"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/ops"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/tidy"
)

// Typed errors of the edit and restore workflows; match them with errors.As.
type (
	// ErrTombstoned: the text was forgotten recently in the same scope; ID is that deleted fact.
	ErrTombstoned = store.ErrTombstoned
	// ErrDuplicate: another active fact in the target scope holds the same text; ID is that fact.
	ErrDuplicate = store.ErrDuplicate
)

// ErrFactNotActive and ErrFactNotDeleted wrap state conflicts (match them with errors.Is).
var (
	ErrFactNotActive  = store.ErrFactNotActive
	ErrFactNotDeleted = store.ErrFactNotDeleted
)

// Fact list views, flags and sorts accepted by FactQuery.
const (
	ViewAll    = store.ViewAll
	ViewRecall = store.ViewRecall
	ViewTrash  = store.ViewTrash

	FlagExpired          = store.FlagExpired
	FlagLowAdoption      = store.FlagLowAdoption
	FlagNeverRecalled    = store.FlagNeverRecalled
	FlagVerifiedRecently = store.FlagVerifiedRecently

	SortUpdated   = store.SortUpdated
	SortCreated   = store.SortCreated
	SortRecalled  = store.SortRecalled
	SortUsed      = store.SortUsed
	SortAdoption  = store.SortAdoption
	SortLength    = store.SortLength
	SortDeleted   = store.SortDeleted
	SortRelevance = store.SortRelevance
)

// MaxFactRunes is the longest a hand-written fact may be.
const MaxFactRunes = store.MaxFactRunes

// FactQuery selects facts across scopes for the list views.
type FactQuery struct {
	View       string   // all | recall | trash ("" = all); the session-start documents are not facts
	Projects   []string // empty = every scope; GlobalKey stands for the global profile
	Realm      string   // "" = any; keeps project facts of that realm (global facts only when Projects has GlobalKey)
	Categories []string
	Flags      []string // expired | low_adoption | never_recalled | verified_recently (AND)
	Text       string   // literal substring of id, tags or content (as ExactSearch)
	Sort       string   // updated | created | recalled | used | adoption | length | deleted | relevance ("" = by view)
	Asc        bool
	Offset     int
	Limit      int // default 200, at most 1000
}

// FactPage is one page of QueryFacts.
type FactPage = store.FactPage

// NavCounts are the navigation counts; ByProject is keyed by project key, GlobalKey for the global profile.
type NavCounts = store.NavCounts

func (s *Service) storeQuery(q FactQuery) store.FactQuery {
	return store.FactQuery{
		View: q.View, Projects: q.Projects, Realm: q.Realm, Categories: q.Categories, Flags: q.Flags,
		Text: q.Text, Sort: q.Sort, Asc: q.Asc, Offset: q.Offset, Limit: q.Limit,
		TombstoneDays: s.Config().Sync.TombstoneDays,
	}
}

// QueryFacts lists one page of facts across scopes. A one-character ASCII Text fails with the same
// error as ExactSearch (see ExactQueryProblem).
func (s *Service) QueryFacts(ctx context.Context, q FactQuery) (FactPage, error) {
	return s.st.QueryFacts(ctx, s.storeQuery(q))
}

// NavCounts counts facts for the navigation rail; Offset, Limit, Sort, Categories, Flags and Text are
// ignored, and ByProject ignores Projects so every project shows its own count.
func (s *Service) NavCounts(ctx context.Context, q FactQuery) (NavCounts, error) {
	return s.st.CountFacts(ctx, s.storeQuery(q))
}

// FactEdit is a hand edit; nil fields are kept.
type FactEdit struct {
	Content    *string
	Category   *string
	Tags       *string
	ProjectKey *string // move the fact: a registered project key, or GlobalKey for the global profile
	// OverrideTombstone saves even when the text was forgotten recently (the tombstone is cleared).
	OverrideTombstone bool
}

// EditFact applies a hand edit. Category and tags change in place; a new text or owner writes a new
// fact that supersedes this one (keeping its recall counters), so FactLineage shows every version.
// It fails with ErrTombstoned, ErrDuplicate, ErrFactNotActive, or on empty or over-long text.
func (s *Service) EditFact(id string, e FactEdit) (Fact, error) {
	p := store.FactPatch{Content: e.Content, Category: e.Category, Tags: e.Tags}
	if e.ProjectKey != nil {
		key := strings.TrimSpace(*e.ProjectKey)
		scope := store.ScopeProject
		if key == "" || key == GlobalKey {
			scope, key = store.ScopeGlobal, ""
		}
		p.Scope, p.ProjectKey = &scope, &key
	}
	res, err := ops.EditFact(s.st, s.Config(), id, p, e.OverrideTombstone)
	return res.Fact, err
}

// RestoreFact brings a forgotten fact back; it fails with ErrDuplicate when the same text is active again.
func (s *Service) RestoreFact(id string) (Fact, error) { return ops.RestoreFact(s.st, s.Config(), id) }

// FactLineage lists every version linked to id by supersession (edits, merges), oldest first.
func (s *Service) FactLineage(id string) ([]Fact, error) { return s.st.FactLineage(id) }

// VerifyFacts verifies the facts (full ids) in one transaction.
func (s *Service) VerifyFacts(ids []string) ([]Fact, error) {
	return ops.VerifyFacts(s.st, s.Config(), ids)
}

// ForgetFacts forgets the facts (full ids) in one transaction.
func (s *Service) ForgetFacts(ids []string) ([]Fact, error) {
	return ops.ForgetFacts(s.st, s.Config(), ids)
}

// RestoreFacts restores the forgotten facts (full ids) in one transaction.
func (s *Service) RestoreFacts(ids []string) ([]Fact, error) {
	return ops.RestoreFacts(s.st, s.Config(), ids)
}

// Hygiene finding kinds.
const (
	FindingNearDuplicate  = tidy.KindNearDuplicate
	FindingExpiredPlanned = tidy.KindExpiredPlanned
	FindingLowAdoption    = tidy.KindLowAdoption
	FindingTooLong        = tidy.KindTooLong
	FindingRegistry       = tidy.KindRegistry
)

// FindingFingerprint identifies a fact finding of kind over facts (a near-duplicate cluster's facts, or
// the one fact of the other kinds).
func FindingFingerprint(kind string, facts []FactRef) string { return tidy.Fingerprint(kind, facts) }

// RegistryFingerprint identifies a project registry finding.
func RegistryFingerprint(a PruneAction) string { return tidy.RegistryFingerprint(a) }

// DismissFinding ignores a finding for days (days <= 0: the kind's default, 90 days for low adoption
// and for good otherwise). Inspect leaves it out until then, or until an involved fact changes.
func (s *Service) DismissFinding(fingerprint, kind string, days int) error {
	if days <= 0 {
		days = tidy.DefaultDismissDays(kind)
	}
	until := int64(0)
	if days > 0 {
		until = time.Now().Add(time.Duration(days) * 24 * time.Hour).Unix()
	}
	return s.st.DismissFinding(fingerprint, kind, until)
}

// UndismissFinding brings an ignored finding back.
func (s *Service) UndismissFinding(fingerprint string) error {
	return s.st.UndismissFinding(fingerprint)
}
