package store

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/project"
)

func autoSourceFixture(t *testing.T, fx *fixture, key string) (project.Identity, SharedGrant) {
	t.Helper()
	fx.project(key, "local")
	owner := project.Identity{Key: key, Root: filepath.Join(fx.st.HomeDir(), key)}
	g := SharedGrant{Agent: "claude", ProjectKey: key, Path: filepath.Join(owner.Root, "memory")}
	g.ID = NativeSourceID(g, "")
	return owner, g
}

func TestNativeSourceReadDoesNotCreateTables(t *testing.T) {
	st, ctx := newFixture(t).st, t.Context()
	reader, err := OpenHistoryReader(st.HomeDir(), filepath.Join(st.HomeDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if rows, err := reader.HiddenNativeSources(ctx); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if generations, err := reader.NativeSourceGenerations(ctx); err != nil || len(generations) != 0 {
		t.Fatal(generations, err)
	}
	var n int
	if err := st.db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name IN ('native_source_visibility','native_write_access','shared_grants')").Scan(&n); err != nil || n != 0 {
		t.Fatal("ordinary lookup installed native grant state", n, err)
	}
}

func TestNativeSourceHideRestoreRotatesOwnership(t *testing.T) {
	fx, ctx := newFixture(t), t.Context()
	st := fx.st
	owner, g := autoSourceFixture(t, fx, "alpha")
	other, _ := autoSourceFixture(t, fx, "beta")
	moved := project.Identity{Key: owner.Key, Root: other.Root}
	suffix, ok := strings.CutPrefix(g.ID, "na1_"+g.Agent+"_")
	if !ok || len(suffix) != 32 || strings.Trim(suffix, "0123456789abcdef") != "" {
		t.Fatal("unexpected discovery ID", g.ID)
	}
	for _, wrong := range []project.Identity{other, moved, {}} {
		if _, err := st.PinNativeSource(ctx, g, wrong); !errors.Is(err, ErrSharedUnavailable) {
			t.Fatal("pinned outside owner", err)
		}
		if err := st.HideNativeSource(ctx, g, wrong); !errors.Is(err, ErrSharedUnavailable) {
			t.Fatal("hidden outside owner", err)
		}
	}
	if err := st.HideNativeSource(ctx, g, owner); err != nil {
		t.Fatal(err)
	}
	if got, err := st.HiddenNativeSources(ctx); err != nil || len(got) != 1 || got[0] != g {
		t.Fatal(got, err)
	}
	versions, err := st.NativeSourceGenerations(ctx)
	epoch := versions[NativeSourceKey(g)]
	if err != nil || epoch == "" {
		t.Fatal("missing visibility generation", err)
	}
	fresh := g
	fresh.ID = NativeSourceID(g, epoch)
	for _, item := range []SharedGrant{g, fresh} {
		if _, err := st.PinNativeSource(ctx, item, owner); !errors.Is(err, ErrSharedUnavailable) {
			t.Fatal("hidden source reappeared", err)
		}
	}
	for _, wrong := range []project.Identity{other, moved, {}} {
		if err := st.RestoreNativeSource(ctx, g.ID, wrong); !errors.Is(err, ErrSharedUnavailable) {
			t.Fatal("restored outside owner", err)
		}
	}
	if err := st.RestoreNativeSource(ctx, g.ID, owner); err != nil {
		t.Fatal(err)
	}
	if _, saved, err := st.SharedSettings(ctx, owner.Key); err != nil || len(saved) != 0 {
		t.Fatal("restore saved a permanent grant", saved, err)
	}
	if _, err := st.PinNativeSource(ctx, g, owner); !errors.Is(err, ErrSharedUnavailable) {
		t.Fatal("old source ID resurrected", err)
	}
	fresh.Writable, fresh.WriteEpoch = true, "forged"
	pinned, err := st.PinNativeSource(ctx, fresh, owner)
	if err != nil || pinned.ID != fresh.ID || pinned.Writable || pinned.WriteEpoch != "" {
		t.Fatal(pinned, err)
	}
	if err := st.SetNativeWrite(ctx, pinned, true); err != nil {
		t.Fatal(err)
	}
	pinned, err = st.PinNativeSource(ctx, pinned, owner)
	if err != nil || !pinned.Writable || pinned.WriteEpoch == "" || pinned.WriteEpoch == fresh.WriteEpoch {
		t.Fatal("repeated pin lost write state", pinned, err)
	}
	if err := st.HideNativeSource(ctx, pinned, owner); err != nil {
		t.Fatal(err)
	}
	if err := st.RestoreNativeSource(ctx, pinned.ID, owner); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := st.db.QueryRow("SELECT count(*) FROM native_write_access").Scan(&n); err != nil || n != 0 {
		t.Fatal("write grant survived hiding", n, err)
	}
	if _, err := st.PinNativeSource(ctx, pinned, owner); !errors.Is(err, ErrSharedUnavailable) {
		t.Fatal("stale writable pin resurrected", err)
	}
}

func TestNativeSourceManualSelectionAndAtomicRollback(t *testing.T) {
	fx, ctx := newFixture(t), t.Context()
	st := fx.st
	alpha, a := autoSourceFixture(t, fx, "alpha")
	beta, b := autoSourceFixture(t, fx, "beta")
	if err := st.HideNativeSource(ctx, a, alpha); err != nil {
		t.Fatal(err)
	}
	if err := st.HideNativeSource(ctx, b, beta); err != nil {
		t.Fatal(err)
	}
	first, second := a, b
	first.ID, second.ID = "manual-1", "manual-2"
	roots := map[string]string{alpha.Key: alpha.Root, beta.Key: alpha.Root}
	if _, err := st.PutProjectGrants(ctx, []SharedGrant{first, second}, roots); !errors.Is(err, ErrSharedUnavailable) {
		t.Fatal("accepted stale batch root", err)
	}
	if got, err := st.HiddenNativeSources(ctx); err != nil || len(got) != 2 {
		t.Fatal("partially unhid failed batch", got, err)
	}
	roots[beta.Key] = beta.Root
	if _, err := st.PutProjectGrants(ctx, []SharedGrant{first, second}, roots); err != nil {
		t.Fatal(err)
	}
	if got, err := st.HiddenNativeSources(ctx); err != nil || len(got) != 0 {
		t.Fatal("manual batch remained hidden", got, err)
	}
	versions, err := st.NativeSourceGenerations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	a.ID = NativeSourceID(a, versions[NativeSourceKey(a)])
	if _, err := st.PinNativeSource(ctx, a, alpha); !errors.Is(err, ErrSharedUnavailable) {
		t.Fatal("discovery replaced manual grant", err)
	}
	if err := st.HideNativeSource(ctx, a, alpha); !errors.Is(err, ErrSharedUnavailable) {
		t.Fatal("stale discovery removed manual grant", err)
	}
	if err := st.SetNativeWrite(ctx, first, true); err != nil {
		t.Fatal(err)
	}
	if err := st.RemoveSharedGrant(ctx, first.ID, alpha.Key); err != nil {
		t.Fatal(err)
	}
	if got, err := st.HiddenNativeSources(ctx); err != nil || len(got) != 1 || got[0] != first {
		t.Fatal("removed manual source became discoverable", got, err)
	}
	first.ID = "manual-3"
	if rows, err := st.PutNativeSelection(ctx, []SharedGrant{first}, alpha); err != nil || len(rows) != 1 || rows[0] != first {
		t.Fatal("manual grant inherited prior authority", rows, err)
	}
	if rows, err := st.HiddenNativeSources(ctx); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}

func TestNativeSourceOneTimeLocalGuard(t *testing.T) {
	fx, ctx := newFixture(t), t.Context()
	st := fx.st
	owner, g := autoSourceFixture(t, fx, "alpha")
	var calls int
	apply := func() error { calls++; return nil }
	if err := st.GuardLocalNativeEdit(ctx, g, owner, apply); !errors.Is(err, ErrSharedUnavailable) {
		t.Fatal("unpersisted source accepted", err)
	}
	if _, err := st.PinNativeSource(ctx, g, owner); err != nil {
		t.Fatal(err)
	}
	if err := st.GuardLocalNativeEdit(ctx, g, owner, apply); err != nil || calls != 1 {
		t.Fatal(calls, err)
	}
	if err := st.GuardNativeEdit(ctx, g, owner, apply); !errors.Is(err, ErrSharedUnavailable) {
		t.Fatal("local action enabled permanent writes", err)
	}
	wrong := g
	wrong.Path += "-other"
	if err := st.GuardLocalNativeEdit(ctx, wrong, owner, apply); !errors.Is(err, ErrSharedUnavailable) {
		t.Fatal("pinned source changed path", err)
	}
	if _, err := st.db.Exec("UPDATE projects SET status='archived' WHERE project_key=?", owner.Key); err != nil {
		t.Fatal(err)
	}
	if err := st.GuardLocalNativeEdit(ctx, g, owner, apply); !errors.Is(err, ErrSharedUnavailable) || calls != 1 {
		t.Fatal("archived project accepted", calls, err)
	}
	global := SharedGrant{Agent: "hermes", Path: filepath.Join(st.HomeDir(), "memories")}
	global.ID = NativeSourceID(global, "")
	var none project.Identity
	if got, err := st.PinNativeSource(ctx, global, none); err != nil || got != global {
		t.Fatal(got, err)
	}
	if err := st.GuardLocalNativeEdit(ctx, global, none, apply); err != nil || calls != 2 {
		t.Fatal(calls, err)
	}
	if err := st.HideNativeSource(ctx, global, none); err != nil {
		t.Fatal(err)
	}
	if err := st.GuardLocalNativeEdit(ctx, global, none, apply); !errors.Is(err, ErrSharedUnavailable) || calls != 2 {
		t.Fatal("hidden source accepted", calls, err)
	}
	if err := st.RestoreNativeSource(ctx, global.ID, none); err != nil {
		t.Fatal(err)
	}
}
