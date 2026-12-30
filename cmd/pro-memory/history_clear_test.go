package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/history"
	"github.com/Zker67/pro-memory/internal/native"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestLocalHistoryClearRequiresExplicitPreview(t *testing.T) {
	home, workspace := historyCLIFixture(t)
	ctx := t.Context()
	reader, err := history.New(home, workspace, "all")
	if err != nil {
		t.Fatal(err)
	}
	before, err := reader.List(ctx, history.ListInput{})
	if err != nil || before.Total != 3 {
		t.Fatal(err, before.Total)
	}
	var old string
	for _, session := range before.Sessions {
		if session.Agent == "codex" {
			old = session.Ref
		}
	}
	if old == "" {
		t.Fatal("missing fixture")
	}
	runLocal := func(args ...string) (string, error) {
		return captureStdout(t, func() error { return run(append([]string{"history-clear"}, args...)) })
	}
	for _, args := range [][]string{{}, {"--all"}, {"--agent", "codex"}, {"--confirm", "any"}, {"--agent", "codex", "--all", "--preview"}, {"--preview", "--all", "--confirm", "x"}, {"--agent", "codex", "--confirm", "wrong"}} {
		if _, err := runLocal(args...); err == nil {
			t.Fatal("missing explicit authorization", args)
		}
	}
	data, err := runLocal("--agent", "codex", "--preview", "--json")
	if err != nil || strings.Contains(data, home) || strings.Contains(data, "导出") {
		t.Fatal("unsafe preview", err, data)
	}
	var plan store.HistoryClearPlan
	if err := json.Unmarshal([]byte(data), &plan); err != nil || plan.Messages != 2 || plan.Sessions != 1 || plan.Token == "" {
		t.Fatal(err, data)
	}
	if _, err = runLocal("--all", "--confirm", plan.Token); !errors.Is(err, store.ErrHistoryClearChanged) {
		t.Fatal(err)
	}
	if p, err := reader.List(ctx, history.ListInput{}); err != nil || p.Total != 3 {
		t.Fatal("preview mutated data", err)
	}
	if _, err = runLocal("--agent", "codex", "--confirm", plan.Token); err != nil {
		t.Fatal(err)
	}
	if _, err = reader.Show(ctx, history.ShowInput{Session: old}); err == nil {
		t.Fatal("cleared transcript readable")
	}
	if p, err := reader.List(ctx, history.ListInput{}); err != nil || p.Total != 2 {
		t.Fatal("other sources affected", err, p.Total)
	}
	cfg, err := config.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	root := cfg.Collector.Roots["codex"]
	files, err := os.ReadDir(root)
	if err != nil || len(files) == 0 {
		t.Fatal("original source missing", err)
	}
	for _, f := range files {
		if !f.IsDir() {
			// Rewrite identical input with whitespace to force an incremental pass.
			file, err := os.OpenFile(filepath.Join(root, f.Name()), os.O_APPEND|os.O_WRONLY, 0600)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = file.WriteString("\n"); err != nil {
				t.Fatal(err)
			}
			if err = file.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	report, err := native.Scan(ctx, st, cfg, nil)
	if err != nil || report.Added != 0 || report.Errors != 0 {
		t.Fatal("re-entered collection", err, report)
	}
	if p, err := reader.List(ctx, history.ListInput{}); err != nil || p.Total != 2 {
		t.Fatal("restored history", err, p.Total)
	}
}
