package tidy

import (
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/store"
)

func TestDismissedFindingsLeaveTheReportUntilTheyChange(t *testing.T) {
	fx := newFixture(t)
	opts := Options{ProjectKeys: []string{fx.proj.Key}}
	rep, err := Inspect(fx.st, opts)
	if err != nil {
		t.Fatal(err)
	}
	if rep.IssueCount() != 4 || rep.Dismissed != 0 {
		t.Fatalf("baseline: %d issues, %d dismissed", rep.IssueCount(), rep.Dismissed)
	}
	now := time.Now().Unix()
	dismiss := func(fp, kind string, until int64) {
		t.Helper()
		if err := fx.st.DismissFinding(fp, kind, until); err != nil {
			t.Fatal(err)
		}
	}
	clusterFP := Fingerprint(KindNearDuplicate, rep.NearDuplicates[0].Facts)
	dismiss(clusterFP, KindNearDuplicate, 0)
	dismiss(Fingerprint(KindExpiredPlanned, rep.ExpiredPlanned), KindExpiredPlanned, 0)
	dismiss(Fingerprint(KindLowAdoption, rep.LowAdoption), KindLowAdoption, now+3600)
	dismiss(Fingerprint(KindTooLong, []FactRef{rep.FormatIssues[0].Fact}), KindTooLong, 0)

	rep, err = Inspect(fx.st, opts)
	if err != nil {
		t.Fatal(err)
	}
	if rep.IssueCount() != 0 || rep.Dismissed != 4 {
		t.Fatalf("after dismissing: %d issues, %d dismissed (%+v)", rep.IssueCount(), rep.Dismissed, rep)
	}
	all, err := Inspect(fx.st, Options{ProjectKeys: opts.ProjectKeys, IncludeDismissed: true})
	if err != nil || all.IssueCount() != 4 || all.Dismissed != 0 {
		t.Fatalf("include dismissed: %d issues, %d dismissed, %v", all.IssueCount(), all.Dismissed, err)
	}

	// The low-adoption dismissal expires.
	later, err := Inspect(fx.st, Options{ProjectKeys: opts.ProjectKeys, Now: time.Now().Add(2 * time.Hour)})
	if err != nil || len(later.LowAdoption) != 1 {
		t.Fatalf("expired dismissal should return the finding: %+v %v", later.LowAdoption, err)
	}

	// Editing a clustered fact's text changes the fingerprint, so the cluster comes back.
	if _, err := fx.st.EditFact(fx.cluster[1], store.FactPatch{Content: ptr("Deploy the app behind Caddy reverse proxy on the VPS box")}, store.EditOptions{}); err != nil {
		t.Fatal(err)
	}
	rep, err = Inspect(fx.st, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.NearDuplicates) != 1 || Fingerprint(KindNearDuplicate, rep.NearDuplicates[0].Facts) == clusterFP {
		t.Fatalf("edited cluster should be reported again with a new fingerprint: %+v", rep.NearDuplicates)
	}
}

func TestFingerprintsAreOrderIndependentAndKindSpecific(t *testing.T) {
	a := FactRef{ID: "mem_a", Content: "one"}
	b := FactRef{ID: "mem_b", Content: "two"}
	if Fingerprint(KindNearDuplicate, []FactRef{a, b}) != Fingerprint(KindNearDuplicate, []FactRef{b, a}) {
		t.Fatal("fingerprint must not depend on order")
	}
	if Fingerprint(KindNearDuplicate, []FactRef{a}) == Fingerprint(KindTooLong, []FactRef{a}) {
		t.Fatal("fingerprint must depend on kind")
	}
	a2 := a
	a2.Content = "One  " // normalized-equal text keeps the fingerprint
	if Fingerprint(KindTooLong, []FactRef{a}) != Fingerprint(KindTooLong, []FactRef{a2}) {
		t.Fatal("normalized-equal text must keep the fingerprint")
	}
	// Renewing a plan changes its expiry, so a dismissal of the old expiry does not hide the next one.
	e1, e2 := FactRef{ID: "mem_p", Content: "plan", ExpiresAt: 100}, FactRef{ID: "mem_p", Content: "plan", ExpiresAt: 200}
	if Fingerprint(KindExpiredPlanned, []FactRef{e1}) == Fingerprint(KindExpiredPlanned, []FactRef{e2}) {
		t.Fatal("expired-plan fingerprint must include the expiry")
	}
	if Fingerprint(KindLowAdoption, []FactRef{e1}) != Fingerprint(KindLowAdoption, []FactRef{e2}) {
		t.Fatal("only expired-plan fingerprints include the expiry")
	}
	if DefaultDismissDays(KindLowAdoption) != 90 || DefaultDismissDays(KindNearDuplicate) != 0 {
		t.Fatal("default dismissal periods")
	}
	p := store.PruneAction{ProjectKey: "k", Reason: "missing_root", Action: "archive"}
	if RegistryFingerprint(p) == RegistryFingerprint(store.PruneAction{ProjectKey: "k", Reason: "ephemeral", Action: "remove"}) {
		t.Fatal("registry fingerprint must depend on the reason")
	}
}

func ptr(s string) *string { return &s }
