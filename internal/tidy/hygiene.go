// Package tidy implements zero-LLM memory hygiene checks and optional LLM-assisted slimming.
//
// The two-step "deterministic inspection first, model only for the small set that needs judgment"
// design follows lonelyman0108/kioku @ 4634f1a4607486d86089f41a53b243180bee4d25 (Apache-2.0):
// apps/server/src/memory/hygieneSweep.ts and apps/server/src/extraction/crossMemory.ts.
// See NOTICE at the repository root.
package tidy

import (
	"sort"
	"time"
	"unicode/utf8"

	"github.com/Zker67/pro-memory/internal/store"
)

const (
	// LowAdoptionMinRecalls is how many injections a fact needs before "never used" counts as a signal.
	LowAdoptionMinRecalls = store.LowAdoptionMinRecalls
	// TooLongRunes flags facts that stopped being atomic (consolidator targets <= 120).
	TooLongRunes = store.MaxFactRunes
	// maxTokenFanout skips very common tokens when building candidate pairs, bounding the pair search.
	maxTokenFanout   = 64
	maxFactsPerScope = 5000
)

type FactRef struct {
	ID         string `json:"id"`
	Scope      string `json:"scope"`
	ProjectKey string `json:"project_key,omitempty"`
	Category   string `json:"category"`
	Content    string `json:"content"`
	Recalled   int64  `json:"recalled,omitempty"`
	Used       int64  `json:"used,omitempty"`
	ExpiresAt  int64  `json:"expires_at,omitempty"`
	UpdatedAt  int64  `json:"updated_at"`
}

type DuplicateCluster struct {
	Facts []FactRef `json:"facts"`
}

type FormatIssue struct {
	Fact   FactRef `json:"fact"`
	Kind   string  `json:"kind"` // too_long
	Detail string  `json:"detail"`
}

type Report struct {
	ProjectKeys    []string            `json:"project_keys,omitempty"`
	IncludeGlobal  bool                `json:"include_global"`
	ActiveFacts    int                 `json:"active_facts"`
	NearDuplicates []DuplicateCluster  `json:"near_duplicates"`
	ExpiredPlanned []FactRef           `json:"expired_planned"`
	LowAdoption    []FactRef           `json:"low_adoption"`
	FormatIssues   []FormatIssue       `json:"format_issues"`
	RegistryIssues []store.PruneAction `json:"registry_issues,omitempty"`
	// Dismissed counts findings left out because the user ignored them (see IncludeDismissed).
	Dismissed int   `json:"dismissed,omitempty"`
	ElapsedMS int64 `json:"elapsed_ms"`
}

// IssueCount is the number of actionable findings (a cluster counts once).
func (r Report) IssueCount() int {
	return len(r.NearDuplicates) + len(r.ExpiredPlanned) + len(r.LowAdoption) + len(r.FormatIssues) + len(r.RegistryIssues)
}

type Options struct {
	// ProjectKeys limits the sweep; empty means every project that has active facts.
	ProjectKeys   []string
	IncludeGlobal bool
	// IncludeRegistry adds missing-root / ephemeral project registry findings.
	IncludeRegistry bool
	// IncludeDismissed keeps findings the user chose to ignore.
	IncludeDismissed bool
	Now              time.Time
}

func ref(f store.Fact) FactRef {
	return FactRef{
		ID: f.ID, Scope: f.Scope, ProjectKey: f.ProjectKey, Category: f.Category, Content: f.Content,
		Recalled: f.RecalledCount, Used: f.UsedCount, ExpiresAt: f.ExpiresAt, UpdatedAt: f.UpdatedAt,
	}
}

// Inspect runs the deterministic, zero-LLM hygiene sweep. It never writes.
func Inspect(st *store.Store, opts Options) (Report, error) {
	started := time.Now()
	now := opts.Now
	if now.IsZero() {
		now = started
	}
	rep := Report{ProjectKeys: opts.ProjectKeys, IncludeGlobal: opts.IncludeGlobal}

	var groups [][]store.Fact
	if opts.IncludeGlobal {
		g, err := st.ListFacts(store.ScopeGlobal, "", store.StatusActive, maxFactsPerScope)
		if err != nil {
			return rep, err
		}
		groups = append(groups, g)
	}
	keys := opts.ProjectKeys
	if len(keys) == 0 {
		all, err := st.ListProjectKeysWithActiveFacts()
		if err != nil {
			return rep, err
		}
		keys = all
	}
	for _, k := range keys {
		p, err := st.ListFacts(store.ScopeProject, k, store.StatusActive, maxFactsPerScope)
		if err != nil {
			return rep, err
		}
		groups = append(groups, p)
	}

	nowUnix := now.Unix()
	for _, facts := range groups {
		rep.ActiveFacts += len(facts)
		// Deterministic order so reports (and tidy prompts) are stable.
		sort.Slice(facts, func(i, j int) bool { return facts[i].ID < facts[j].ID })
		rep.NearDuplicates = append(rep.NearDuplicates, nearDuplicateClusters(facts)...)
		for _, f := range facts {
			if f.IsExpiredPlanned(nowUnix) {
				rep.ExpiredPlanned = append(rep.ExpiredPlanned, ref(f))
			}
			if f.RecalledCount >= LowAdoptionMinRecalls && f.UsedCount == 0 {
				rep.LowAdoption = append(rep.LowAdoption, ref(f))
			}
			if n := utf8.RuneCountInString(f.Content); n > TooLongRunes {
				rep.FormatIssues = append(rep.FormatIssues, FormatIssue{Fact: ref(f), Kind: "too_long", Detail: "content exceeds 240 characters; split or shorten it"})
			}
		}
	}
	if opts.IncludeRegistry {
		actions, err := st.PruneProjects(true)
		if err != nil {
			return rep, err
		}
		rep.RegistryIssues = actions
	}
	if !opts.IncludeDismissed {
		dismissed, err := st.ActiveDismissals(nowUnix)
		if err != nil {
			return rep, err
		}
		rep.Dismissed = filterDismissed(&rep, dismissed)
	}
	rep.ElapsedMS = time.Since(started).Milliseconds()
	return rep, nil
}

// nearDuplicateClusters groups paraphrases inside one scope via union-find. Candidate pairs come from an
// inverted token index (skipping very common tokens) so large projects avoid a full O(N^2) comparison.
func nearDuplicateClusters(facts []store.Fact) []DuplicateCluster {
	n := len(facts)
	if n < 2 {
		return nil
	}
	toks := make([]map[string]bool, n)
	index := make(map[string][]int)
	for i, f := range facts {
		toks[i] = store.DedupTokens(f.Content)
		for t := range toks[i] {
			index[t] = append(index[t], i)
		}
	}
	parent := make([]int, n)
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	checked := make(map[[2]int]bool)
	for i := 0; i < n; i++ {
		for t := range toks[i] {
			posting := index[t]
			if len(posting) > maxTokenFanout {
				continue
			}
			for _, j := range posting {
				if j <= i {
					continue
				}
				pair := [2]int{i, j}
				if checked[pair] {
					continue
				}
				checked[pair] = true
				if store.IsNearDuplicate(toks[i], toks[j]) {
					if ri, rj := find(i), find(j); ri != rj {
						parent[rj] = ri
					}
				}
			}
		}
	}
	members := make(map[int][]int)
	for i := 0; i < n; i++ {
		r := find(i)
		members[r] = append(members[r], i)
	}
	var out []DuplicateCluster
	for _, idxs := range members {
		if len(idxs) < 2 {
			continue
		}
		var c DuplicateCluster
		for _, i := range idxs {
			c.Facts = append(c.Facts, ref(facts[i]))
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Facts[0].ID < out[j].Facts[0].ID })
	return out
}
