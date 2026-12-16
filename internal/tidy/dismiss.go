package tidy

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strconv"
	"strings"

	"github.com/Zker67/pro-memory/internal/store"
)

// Finding kinds, as fingerprinted and stored in hygiene_dismissals.
const (
	KindNearDuplicate  = "near_duplicate"
	KindExpiredPlanned = "expired_planned"
	KindLowAdoption    = "low_adoption"
	KindTooLong        = "too_long"
	KindRegistry       = "registry"
)

// DefaultDismissDays is how long ignoring a finding of kind lasts by default: low adoption comes back
// after 90 days (the fact may simply not have been needed yet); every other kind is ignored for good
// (0). Editing an involved fact changes the fingerprint, so the finding returns anyway.
func DefaultDismissDays(kind string) int {
	if kind == KindLowAdoption {
		return 90
	}
	return 0
}

// Fingerprint identifies a fact finding: its kind plus every involved fact's id and normalized content
// hash (and, for expired plans, the expiry, so renewing a plan re-arms the finding).
func Fingerprint(kind string, facts []FactRef) string {
	parts := make([]string, 0, len(facts))
	for _, f := range facts {
		p := f.ID + ":" + store.NormalizeContentHash(f.Content)
		if kind == KindExpiredPlanned {
			p += ":" + strconv.FormatInt(f.ExpiresAt, 10)
		}
		parts = append(parts, p)
	}
	sort.Strings(parts)
	return digest(kind, parts)
}

// RegistryFingerprint identifies a project registry finding.
func RegistryFingerprint(a store.PruneAction) string {
	return digest(KindRegistry, []string{a.ProjectKey, a.Reason, a.Action})
}

func digest(kind string, parts []string) string {
	sum := sha256.Sum256([]byte(kind + "\n" + strings.Join(parts, "\n")))
	return kind + ":" + hex.EncodeToString(sum[:12])
}

// filterDismissed drops dismissed findings from rep and returns how many it dropped.
func filterDismissed(rep *Report, dismissed map[string]store.Dismissal) int {
	if len(dismissed) == 0 {
		return 0
	}
	n := 0
	keepRefs := func(kind string, refs []FactRef) []FactRef {
		out := refs[:0]
		for _, r := range refs {
			if _, ok := dismissed[Fingerprint(kind, []FactRef{r})]; ok {
				n++
				continue
			}
			out = append(out, r)
		}
		return out
	}
	clusters := rep.NearDuplicates[:0]
	for _, c := range rep.NearDuplicates {
		if _, ok := dismissed[Fingerprint(KindNearDuplicate, c.Facts)]; ok {
			n++
			continue
		}
		clusters = append(clusters, c)
	}
	rep.NearDuplicates = clusters
	rep.ExpiredPlanned = keepRefs(KindExpiredPlanned, rep.ExpiredPlanned)
	rep.LowAdoption = keepRefs(KindLowAdoption, rep.LowAdoption)
	issues := rep.FormatIssues[:0]
	for _, fi := range rep.FormatIssues {
		if _, ok := dismissed[Fingerprint(fi.Kind, []FactRef{fi.Fact})]; ok {
			n++
			continue
		}
		issues = append(issues, fi)
	}
	rep.FormatIssues = issues
	actions := rep.RegistryIssues[:0]
	for _, a := range rep.RegistryIssues {
		if _, ok := dismissed[RegistryFingerprint(a)]; ok {
			n++
			continue
		}
		actions = append(actions, a)
	}
	rep.RegistryIssues = actions
	return n
}
