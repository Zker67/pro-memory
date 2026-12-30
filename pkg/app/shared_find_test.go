package app

import (
	"path/filepath"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestWorkbenchExactHistoryProjection(t *testing.T) {
	svc, root := openTest(t)
	ctx := t.Context()
	cfg := svc.Config()
	source := filepath.Join(root, "source")
	cfg.Collector.Roots = map[string]string{"codex": source}
	if err := config.Save(svc.Home(), cfg); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"alpha", "beta"} {
		m := store.NativeMessage{UID: dir, Host: "codex", Root: source, Session: "same", CWD: filepath.Join(root, dir), Role: "user", Body: dir, TS: 100, Status: "history"}
		if _, _, err := svc.st.CommitNative(ctx, store.NativeFile{Key: dir, Stamp: "ok"}, []store.NativeMessage{m}); err != nil {
			t.Fatal(err)
		}
	}
	ref := store.HistoryRef("codex", source, "same", filepath.Join(root, "beta"))
	for _, indexed := range []bool{false, true} {
		if indexed {
			if err := svc.st.RefreshHistoryIndex(ctx); err != nil {
				t.Fatal(err)
			}
		}
		row, err := svc.HistoryByRef(ctx, ref)
		if err != nil || HistoryReference(row) != ref {
			t.Fatalf("projection indexed=%t %v", indexed, err)
		}
		page, err := svc.Transcript(ctx, row, "", 0, 0, 10)
		if err != nil || len(page.Messages) != 1 || page.Messages[0].Body != "beta" {
			t.Fatalf("projection crossed: %v", err)
		}
	}
	cfg.Collector.Roots["codex"] = filepath.Join(root, "another-account")
	if err := config.Save(svc.Home(), cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.HistoryByRef(ctx, ref); err == nil {
		t.Fatal("resolved revoked session")
	}
}
