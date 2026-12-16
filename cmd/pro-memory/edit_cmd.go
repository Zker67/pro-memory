package main

import (
	"errors"
	"flag"
	"fmt"
	"strings"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/ops"
	"github.com/Zker67/pro-memory/internal/store"
)

func cmdEdit(homeDir string, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("edit", flag.ContinueOnError)
	content := fs.String("content", "", "New text (a new fact supersedes the old one)")
	category := fs.String("category", "", "New category: preference|decision|pitfall|workflow|planned|fact")
	tags := fs.String("tags", "", "New comma-separated tags (replaces the old ones; \"\" clears them)")
	target := fs.String("project", "", "Move the fact: a registered project key, name, alias or directory, or \"global\"")
	force := fs.Bool("force", false, "Save even when the text was forgotten recently (clears that tombstone)")
	asJSON := fs.Bool("json", false, "Output JSON")
	if err := fs.Parse(reorderFlagsBeforePositional(args, map[string]bool{"force": true, "json": true})); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: pro-memory edit [--content <text>] [--category <c>] [--tags <t>] [--project <key|global>] [--force] <fact-id-or-prefix>")
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })

	st, err := store.Open(homeDir, config.StateDBPath(homeDir))
	if err != nil {
		return err
	}
	defer st.Close()

	var p store.FactPatch
	if set["content"] {
		p.Content = content
	}
	if set["category"] {
		p.Category = category
	}
	if set["tags"] {
		p.Tags = tags
	}
	if set["project"] {
		scope, key := store.ScopeGlobal, ""
		if t := strings.TrimSpace(*target); t != "" && !strings.EqualFold(t, store.ScopeGlobal) {
			rec, err := st.ResolveRegisteredProject(t)
			if err != nil {
				return fmt.Errorf("project %q is not registered: %w", t, err)
			}
			scope, key = store.ScopeProject, rec.Key
		}
		p.Scope, p.ProjectKey = &scope, &key
	}
	if p.Content == nil && p.Category == nil && p.Tags == nil && p.Scope == nil {
		return errors.New("nothing to edit: give --content, --category, --tags or --project")
	}

	res, err := ops.EditFact(st, cfg, fs.Arg(0), p, *force)
	var tomb store.ErrTombstoned
	var dup store.ErrDuplicate
	switch {
	case errors.As(err, &tomb):
		return fmt.Errorf("%w (run `pro-memory restore %s`, or pass --force to save anyway)", err, tomb.ID)
	case errors.As(err, &dup):
		return fmt.Errorf("%w (edit or forget %s instead)", err, dup.ID)
	case err != nil:
		return err
	}
	if *asJSON {
		printJSON(res)
		return nil
	}
	switch {
	case res.Superseded:
		fmt.Printf("Saved [%s] (%s/%s), superseding [%s]: %s\n", res.Fact.ID, res.Fact.Scope, res.Fact.Category, res.Old.ID, res.Fact.Content)
	case !res.Changed:
		fmt.Printf("Unchanged [%s].\n", res.Fact.ID)
	default:
		fmt.Printf("Updated [%s] (%s/%s): %s\n", res.Fact.ID, res.Fact.Scope, res.Fact.Category, res.Fact.Content)
	}
	return nil
}

func cmdRestore(homeDir string, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: pro-memory restore <fact-id-or-prefix>")
	}
	st, err := store.Open(homeDir, config.StateDBPath(homeDir))
	if err != nil {
		return err
	}
	defer st.Close()

	f, err := ops.RestoreFact(st, cfg, fs.Arg(0))
	var dup store.ErrDuplicate
	if errors.As(err, &dup) {
		return fmt.Errorf("%w (that fact is already active)", err)
	}
	if err != nil {
		return err
	}
	fmt.Printf("Restored [%s] (%s/%s): %s\n", f.ID, f.Scope, f.Category, f.Content)
	return nil
}
