package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/project"
)

func TestAdoptNativeRechecksAuthorityAndRollsBackWithoutCitation(t *testing.T) {
	ctx := t.Context()
	fx, p := sharedFixture(t)
	st := fx.st
	owner := project.Identity{Key: p.ProjectKey, Root: filepath.Join(st.HomeDir(), p.ProjectKey)}
	g, err := st.PutSharedGrant(ctx, SharedGrant{ID: "grant1", Agent: p.Agent, Path: filepath.Join(owner.Root, "MEMORY.md"), ProjectKey: p.ProjectKey})
	if err != nil {
		t.Fatal(err)
	}
	p.NativeGrant, p.NativeRef, p.SourceVersion = g.ID, "ref", "version"
	p.EvidenceHash = NormalizeContentHash(p.Evidence)
	verify := func(ctx context.Context, live SharedGrant) error {
		if live.ID != p.NativeGrant || live.Agent != p.Agent || live.Path != g.Path || live.ProjectKey != p.ProjectKey {
			return ErrSharedConflict
		}
		return nil
	}
	if _, err = st.db.Exec(sharedSchema); err != nil {
		t.Fatal(err)
	}
	if _, err = st.db.Exec(`CREATE TRIGGER no_citation BEFORE INSERT ON shared_proposals
		BEGIN SELECT RAISE(ABORT,'simulated storage failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err = st.AdoptNative(ctx, owner, p, EditOptions{}, verify); err == nil {
		t.Fatal("created fact despite citation error")
	}
	var n int
	if err = st.db.QueryRow("SELECT COUNT(*) FROM facts").Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if _, err = st.db.Exec("DROP TRIGGER no_citation"); err != nil {
		t.Fatal(err)
	}
	stale := owner
	stale.Root = t.TempDir()
	if _, err = st.AdoptNative(ctx, stale, p, EditOptions{}, verify); !errors.Is(err, ErrSharedUnavailable) {
		t.Fatal("registry root was not rechecked", err)
	}
	if err = st.RemoveSharedGrant(ctx, g.ID, p.ProjectKey); err != nil {
		t.Fatal(err)
	}
	g.ID = "grant2"
	if _, err = st.PutSharedGrant(ctx, g); err != nil {
		t.Fatal(err)
	}
	if _, err = st.AdoptNative(ctx, owner, p, EditOptions{}, verify); !errors.Is(err, ErrSharedUnavailable) {
		t.Fatal("revoked reference revived", err)
	}
	p.NativeGrant = g.ID
	if _, err = st.AdoptNative(ctx, owner, p, EditOptions{}, nil); err == nil {
		t.Fatal("adoption skipped the live check")
	}
	resume := make(chan struct{})
	defer close(resume)
	blocked := func(context.Context, SharedGrant) error {
		select {
		case <-resume:
		case <-time.After(5 * time.Second):
			return errors.New("blocked source outlived the writer budget")
		}
		return nil
	}
	if _, err = st.AdoptNative(ctx, owner, p, EditOptions{}, blocked); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("writer did not time out", err)
	}
	if _, err = st.AdoptNative(ctx, owner, p, EditOptions{}, verify); err != nil {
		t.Fatal(err)
	}
}
