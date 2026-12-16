package model

import (
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/pkg/app"
)

// Finding groups: what needs a person to decide one by one, and what can be handled in a batch.
const (
	GroupReview = "review"
	GroupBatch  = "batch"
)

// Finding is one thing the hygiene sweep found that waits for a decision.
type Finding struct {
	Kind        string // app.FindingNearDuplicate, …
	Fingerprint string
	Group       string
	Facts       []app.FactRef
	// Registry is the project registry finding, for app.FindingRegistry.
	Registry app.PruneAction
}

// Project is the project the finding is about ("" for the global profile or the registry).
func (f Finding) Project() string {
	if f.Kind == app.FindingRegistry {
		return f.Registry.ProjectKey
	}
	if len(f.Facts) > 0 {
		return f.Facts[0].ProjectKey
	}
	return ""
}

// GroupOf is the group a finding kind belongs to.
func GroupOf(kind string) string {
	switch kind {
	case app.FindingNearDuplicate, app.FindingTooLong:
		return GroupReview
	}
	return GroupBatch
}

// Pending is what waits for a decision: the hygiene findings not dismissed and the paused batches.
// The title bar's count, the memories page's foot and details, and the organize page all read it, so
// they always agree.
type Pending struct {
	Ready    bool
	Report   app.TidyReport
	Findings []Finding
	ByFact   map[string][]Finding
	Review   int
	Batch    int
	At       time.Time
	Err      string
}

// PendingCount is the number the title bar shows: findings plus paused batches.
func (m *Model) PendingCount() int {
	return len(m.Pending.Get().Findings) + int(m.SyncStatus.Get().PausedJobs)
}

// BuildPending turns a sweep report into findings.
func BuildPending(r app.TidyReport) Pending {
	p := Pending{Ready: true, Report: r, ByFact: map[string][]Finding{}, At: time.Now()}
	add := func(f Finding) {
		f.Group = GroupOf(f.Kind)
		if f.Fingerprint == "" {
			f.Fingerprint = app.FindingFingerprint(f.Kind, f.Facts)
		}
		p.Findings = append(p.Findings, f)
		for _, fr := range f.Facts {
			p.ByFact[fr.ID] = append(p.ByFact[fr.ID], f)
		}
		if f.Group == GroupReview {
			p.Review++
		} else {
			p.Batch++
		}
	}
	for _, c := range r.NearDuplicates {
		add(Finding{Kind: app.FindingNearDuplicate, Facts: c.Facts})
	}
	for _, fi := range r.FormatIssues {
		add(Finding{Kind: app.FindingTooLong, Facts: []app.FactRef{fi.Fact}})
	}
	for _, f := range r.ExpiredPlanned {
		add(Finding{Kind: app.FindingExpiredPlanned, Facts: []app.FactRef{f}})
	}
	for _, f := range r.LowAdoption {
		add(Finding{Kind: app.FindingLowAdoption, Facts: []app.FactRef{f}})
	}
	for _, a := range r.RegistryIssues {
		add(Finding{Kind: app.FindingRegistry, Registry: a, Fingerprint: app.RegistryFingerprint(a)})
	}
	return p
}

// WatchPending sweeps again (off the main thread) a moment after memory changes, and once now.
func (m *Model) WatchPending(c *ui.Context) {
	var cancel func()
	busy, again := false, false
	var run func()
	run = func() {
		if busy {
			again = true
			return
		}
		busy = true
		svc := m.Svc
		go func() {
			r, err := svc.Inspect(app.TidyScope{IncludeGlobal: true})
			c.Post(func() {
				busy = false
				if err != nil {
					old := m.Pending.Peek()
					old.Err = err.Error()
					m.Pending.Set(old)
				} else {
					m.Pending.Set(BuildPending(r))
				}
				if again {
					again = false
					run()
				}
			})
		}()
	}
	m.refreshPending = run
	ui.Watch(m.Revision.Get, func(_, _ int) {
		if cancel != nil {
			cancel()
		}
		cancel = c.After(1500*time.Millisecond, func() { cancel = nil; run() })
	})
	run()
}

// RefreshPending sweeps again now (after the user acted on a finding).
func (m *Model) RefreshPending() {
	if m.refreshPending != nil {
		m.refreshPending()
	}
}
