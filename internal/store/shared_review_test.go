package store

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestSharedConcurrentReplayAndOppositeDecisions(t *testing.T) {
	for _, mode := range []string{"same", "opposite", "different corrections"} {
		t.Run(mode, func(t *testing.T) {
			fx, p := sharedFixture(t)
			ctx := t.Context()
			clients := []*Store{fx.st, openNativeTestStore(t, fx.st.HomeDir())}
			old := fx.fact("alpha", "fact", "Previous statement", "")
			p.TargetID, p.TargetVersion = old.ID, SharedVersion(old)
			duplicate := p
			duplicate.Agent = "another client"
			duplicate.Evidence = strings.ToUpper(duplicate.Evidence)
			duplicate.Content = " USE   TULIPMARKER storage. "
			if mode == "different corrections" {
				duplicate.Content = "A separate correction."
			}
			type response struct {
				saved SharedProposal
				edit  EditResult
				err   error
			}
			run := func(fn func(int) response) []response {
				start := make(chan struct{})
				out := make([]response, len(clients))
				done := make(chan int, len(clients))
				for i := range clients {
					go func() { <-start; out[i] = fn(i); done <- i }()
				}
				close(start)
				for range clients {
					<-done
				}
				return out
			}
			inputs := []SharedProposal{p, duplicate}
			submitted := run(func(i int) response {
				saved, err := clients[i].SubmitShared(ctx, inputs[i])
				return response{saved: saved, err: err}
			})
			if submitted[0].err != nil || submitted[1].err != nil || (submitted[0].saved == submitted[1].saved) != (mode != "different corrections") {
				t.Fatalf("concurrent submissions: %+v", submitted)
			}
			decisions := run(func(i int) response {
				saved, edit, err := clients[i].DecideShared(ctx, submitted[i].saved, i == 0 || mode != "opposite", EditOptions{})
				return response{saved, edit, err}
			})
			applied, conflicts := 0, 0
			var final SharedProposal
			for _, r := range decisions {
				switch {
				case errors.Is(r.err, ErrSharedConflict):
					conflicts++
				case r.err != nil:
					t.Fatal("unexpected concurrent failure", r.err)
				default:
					if final.ID != "" && final != r.saved {
						t.Fatal("receipt changed", final, r.saved)
					}
					final = r.saved
					if r.edit.Changed {
						applied++
					}
				}
			}
			if (mode == "same" && conflicts != 0) || (mode != "same" && conflicts != 1) {
				t.Fatal("conflicts", conflicts)
			}
			want := 1
			if final.Status == SharedRejected {
				want = 0
			}
			if applied != want {
				t.Fatal("applied", applied, "want", want)
			}
			chain, err := fx.st.FactLineage(old.ID)
			if err != nil || len(chain) != 1+want {
				t.Fatal("unexpected versions", chain, err)
			}
		})
	}
}

func TestSharedApprovalRechecksPolicyProjectDuplicatesAndTombstones(t *testing.T) {
	for _, mode := range []string{"disabled", "archived", "reference", "forgotten", "duplicate", "deleted target", "rollback"} {
		t.Run(mode, func(t *testing.T) {
			fx, p := sharedFixture(t)
			st, ctx := fx.st, t.Context()
			target := fx.fact("alpha", "decision", "Target to replace", "")
			if mode == "deleted target" || mode == "rollback" || mode == "forgotten" {
				p.TargetID, p.TargetVersion = target.ID, SharedVersion(target)
			}
			saved := submitSuggestion(t, st, p)
			var err error
			switch mode {
			case "disabled":
				err = st.SetSharedEnabled(ctx, false)
			case "archived":
				_, err = st.db.Exec("UPDATE projects SET status='archived' WHERE project_key='alpha'")
			case "reference":
				_, err = st.db.Exec("UPDATE projects SET role='reference' WHERE project_key='alpha'")
			case "forgotten", "duplicate":
				prior := fx.fact("alpha", "fact", "use    TULIPMARKER storage.", "")
				if mode == "forgotten" {
					_, err = st.ForgetFact(prior.ID)
				}
			case "deleted target":
				_, err = st.ForgetFact(target.ID)
			case "rollback":
				_, err = st.db.Exec(`CREATE TRIGGER test_abort_decision BEFORE UPDATE OF status ON shared_proposals
                    WHEN new.status='accepted' BEGIN SELECT RAISE(ABORT,'simulated write failure'); END`)
			}
			if err != nil {
				t.Fatal(err)
			}
			if mode == "disabled" || mode == "archived" || mode == "reference" {
				if _, err := st.SubmitShared(ctx, p); err == nil {
					t.Fatal("disabled source accepted duplicate submission")
				}
			}
			_, edit, err := st.DecideShared(ctx, saved, true, EditOptions{TombstoneDays: 180, OverrideTombstone: true})
			if err == nil || edit.Changed {
				t.Fatal("invalid approval succeeded", edit)
			}
			switch mode {
			case "forgotten":
				var tomb ErrTombstoned
				if !errors.As(err, &tomb) {
					t.Fatal("tombstone", err)
				}
			case "duplicate":
				var dup ErrDuplicate
				if !errors.As(err, &dup) {
					t.Fatal("duplicate", err)
				}
			case "archived", "reference":
				if !errors.Is(err, ErrSharedUnavailable) {
					t.Fatal("project permission", err)
				}
			case "deleted target":
				if !errors.Is(err, ErrSharedConflict) {
					t.Fatal("target version", err)
				}
			case "rollback":
				if !strings.Contains(err.Error(), "simulated write failure") {
					t.Fatal(err)
				}
				if got, err := st.GetFact(target.ID); err != nil || got != target {
					t.Fatal("superseded despite failed approval", got, err)
				}
				if all, err := st.ListAllProjectFactsForExport("alpha"); err != nil || len(all) != 1 {
					t.Fatal("orphaned fact", all, err)
				}
			}
			if got, err := st.SharedByID(ctx, saved.ID); err != nil || got != saved {
				t.Fatal("failed approval changed candidate", got, err)
			}
			if receipt, edit, err := st.DecideShared(ctx, saved, false, EditOptions{}); err != nil || receipt.Status != SharedRejected || edit.Changed {
				t.Fatal("reviewer cannot dismiss stale suggestion", receipt, edit, err)
			}
		})
	}
}

func TestSharedAdditionHonorsForgetWindow(t *testing.T) {
	fx, p := sharedFixture(t)
	ctx, st := t.Context(), fx.st
	f := fx.fact("alpha", "fact", p.Content, "")
	if _, err := st.ForgetFact(f.ID); err != nil {
		t.Fatal(err)
	}
	saved := submitSuggestion(t, st, p)
	opts := EditOptions{TombstoneDays: 7, Now: time.Now().Unix(), OverrideTombstone: true}
	var tomb ErrTombstoned
	if _, _, err := st.DecideShared(ctx, saved, true, opts); !errors.As(err, &tomb) {
		t.Fatal("overrode tombstone", err)
	}
	opts.Now += 8 * 86400
	if _, res, err := st.DecideShared(ctx, saved, true, opts); err != nil || !res.Changed || res.Fact.ID == f.ID {
		t.Fatal("after window", res, err)
	}
}

func TestSharedPendingCanBeReplacedAfterRegrantOrRevision(t *testing.T) {
	fx, p := sharedFixture(t)
	ctx, st := t.Context(), fx.st
	grant := SharedGrant{ID: "source-1", ProjectKey: "alpha", Agent: p.Agent, Path: t.TempDir()}
	if _, err := st.PutSharedGrant(ctx, grant); err != nil {
		t.Fatal(err)
	}
	p.NativeGrant, p.NativeRef, p.SourceVersion = grant.ID, "nm1_example", "v1"
	old := submitSuggestion(t, st, p)
	if err := st.RemoveSharedGrant(ctx, grant.ID, grant.ProjectKey); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.DecideShared(ctx, old, true, EditOptions{}); !errors.Is(err, ErrSharedUnavailable) {
		t.Fatal("revoked grant allowed", err)
	}
	grant.ID = "source-2"
	if _, err := st.PutSharedGrant(ctx, grant); err != nil {
		t.Fatal(err)
	}
	p.NativeGrant = grant.ID
	fresh := submitSuggestion(t, st, p)
	p.SourceVersion = "v2"
	revised := submitSuggestion(t, st, p)
	if old.ID == fresh.ID || fresh.ID == revised.ID || submitSuggestion(t, st, p) != revised {
		t.Fatal("stale source reused or replay lost")
	}
	for _, stale := range []SharedProposal{old, fresh} {
		if _, _, err := st.DecideShared(ctx, stale, true, EditOptions{}); err == nil {
			t.Fatal("retired citation applied")
		}
		if _, _, err := st.DecideShared(ctx, stale, false, EditOptions{}); err != nil {
			t.Fatal("retired citation cannot be dismissed", err)
		}
	}
	if _, res, err := st.DecideShared(ctx, revised, true, EditOptions{}); err != nil || !res.Changed {
		t.Fatal("current revision", res, err)
	}
}

func TestSharedExpiredTargetRequiresNewReview(t *testing.T) {
	fx, p := sharedFixture(t)
	st, ctx := fx.st, t.Context()
	now := time.Now().Unix()
	f := fx.fact("alpha", CategoryPlanned, "A short-lived plan", "expires_at=?", now+600)
	p.TargetID, p.TargetVersion = f.ID, SharedVersion(f)
	saved := submitSuggestion(t, st, p)
	if _, _, err := st.DecideShared(ctx, saved, true, EditOptions{Now: f.ExpiresAt}); !errors.Is(err, ErrSharedConflict) {
		t.Fatal("plan expired while awaiting review", err)
	}
	expired := fx.fact("alpha", CategoryPlanned, "Expired plan", "expires_at=?", now-1)
	p.TargetID, p.TargetVersion = expired.ID, SharedVersion(expired)
	if _, err := st.SubmitShared(ctx, p); !errors.Is(err, ErrSharedConflict) {
		t.Fatal("accepted expired target", err)
	}
}

func TestSharedReplaceStaleRequiresSameKeyAndReceipt(t *testing.T) {
	fx, p := sharedFixture(t)
	ctx, st := t.Context(), fx.st
	other := openNativeTestStore(t, st.HomeDir())
	old := submitSuggestion(t, st, p)
	different := p
	different.Content = "A different conclusion"
	if _, err := st.ReplaceStaleShared(ctx, different, old.ID); !errors.Is(err, ErrSharedConflict) {
		t.Fatal("replaced with a different key", err)
	}
	otherKey := submitSuggestion(t, st, different)
	p.Agent = "another source"
	if got := submitSuggestion(t, st, p); got != old {
		t.Fatal("skipped a valid pending source", got)
	}
	for _, id := range []string{"", "unknown", otherKey.ID} {
		if _, err := st.ReplaceStaleShared(ctx, p, id); !errors.Is(err, ErrSharedConflict) {
			t.Fatal("unrelated receipt replaced pending item", id, err)
		}
	}
	fresh, err := st.ReplaceStaleShared(ctx, p, old.ID)
	if err != nil || fresh.ID == old.ID || fresh.Agent != p.Agent || fresh.Status != SharedPending {
		t.Fatal("no fresh citation", fresh, err)
	}
	p.Agent = "late reviewer"
	if got, err := other.ReplaceStaleShared(ctx, p, old.ID); err != nil || got != fresh {
		t.Fatal("late reviewer retired the winning source", got, err)
	}
	if _, _, err := st.DecideShared(ctx, old, true, EditOptions{}); !errors.Is(err, ErrSharedConflict) {
		t.Fatal("retired receipt applied", err)
	}
	done, res, err := st.DecideShared(ctx, fresh, true, EditOptions{})
	if err != nil || !res.Changed {
		t.Fatal(done, res, err)
	}
	if got, err := other.ReplaceStaleShared(ctx, p, fresh.ID); err != nil || got != done {
		t.Fatal("replacement reopened a terminal decision", got, err)
	}
	if list, n, err := other.ListShared(ctx, "", "alpha", 10, 0); err != nil || n != 3 || len(list) != 3 {
		t.Fatal("lost prior review or duplicated receipt", list, n, err)
	}
}

func TestSharedApprovalRechecksHistoryInWriterTransaction(t *testing.T) {
	fx, p := sharedFixture(t)
	ctx, st := t.Context(), fx.st
	p.Agent, p.Session, p.MessageID = "codex", "h1_example", 1
	if _, err := st.db.Exec(`INSERT INTO native_messages(id,uid,host,root,session,ts,cwd,role,body)
        VALUES(1,'one','codex','grant','thread',12,'project','user',?)`, p.Evidence); err != nil {
		t.Fatal(err)
	}
	thread := HistoryThread{Host: "codex", root: "grant", Session: "thread", Project: "project", projectFilter: "project"}
	roots := map[string]string{"codex": "grant"}
	_, version, err := st.AgentPrompt(ctx, roots, thread, p.MessageID)
	if err != nil {
		t.Fatal(err)
	}
	p.SourceVersion = version
	saved := submitSuggestion(t, st, p)
	if _, err := st.db.Exec("UPDATE native_messages SET revision=revision+1 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.DecideShared(ctx, saved, true, EditOptions{}); !errors.Is(err, ErrSharedConflict) {
		t.Fatal("stale history version accepted", err)
	}
	_, p.SourceVersion, err = st.AgentPrompt(ctx, roots, thread, p.MessageID)
	if err != nil {
		t.Fatal(err)
	}
	fresh := submitSuggestion(t, st, p)
	if fresh.ID == saved.ID {
		t.Fatal("stale receipt blocked a new history version")
	}
	if _, err := st.db.Exec("UPDATE native_messages SET status='withdrawn' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.DecideShared(ctx, fresh, true, EditOptions{}); !errors.Is(err, ErrSharedUnavailable) {
		t.Fatal("withdrawn history approved", err)
	}
	if _, err := st.db.Exec("UPDATE native_messages SET status='history',role='assistant' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.DecideShared(ctx, fresh, true, EditOptions{}); !errors.Is(err, ErrSharedUnavailable) {
		t.Fatal("assistant evidence accepted as user's own words", err)
	}
	if got, err := st.ListAllProjectFactsForExport("alpha"); err != nil || len(got) > 0 {
		t.Fatal("invalid evidence produced a fact", got, err)
	}
}
