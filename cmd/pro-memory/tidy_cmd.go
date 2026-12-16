package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/tidy"
)

func cmdTidy(homeDir string, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("tidy", flag.ContinueOnError)
	hygieneOnly := fs.Bool("hygiene", false, "Zero-LLM structural report only (near-duplicates, expired plans, low adoption, oversized facts)")
	includeGlobal := fs.Bool("global", false, "Include global-scope facts")
	allProjects := fs.Bool("all-projects", false, "Sweep every project with active facts (notes.md is not rewritten in this mode)")
	projDir := fs.String("project", "", "Project directory (defaults to CWD)")
	dryRun := fs.Bool("dry-run", false, "Show model proposals without writing (default unless --apply)")
	apply := fs.Bool("apply", false, "Apply model proposals (old facts are superseded, never deleted)")
	includeDismissed := fs.Bool("include-dismissed", false, "Also report findings ignored in the desktop app")
	asJSON := fs.Bool("json", false, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *apply && *dryRun {
		return errors.New("--apply and --dry-run are mutually exclusive")
	}
	if *hygieneOnly && *apply {
		return errors.New("--hygiene is read-only; drop it to use --apply")
	}

	st, err := store.Open(homeDir, config.StateDBPath(homeDir))
	if err != nil {
		return err
	}
	defer st.Close()

	opts := tidy.Options{IncludeGlobal: *includeGlobal, IncludeRegistry: *allProjects, IncludeDismissed: *includeDismissed}
	var target tidy.Target
	if !*allProjects {
		cwd := *projDir
		if cwd == "" {
			cwd, _ = os.Getwd()
		}
		proj := project.Resolve(cwd)
		opts.ProjectKeys = []string{proj.Key}
		notesPath, _ := store.ResolveProjectNotesPath(homeDir, proj)
		notesMD, _ := store.ReadMarkdown(notesPath)
		target = tidy.Target{Project: proj, NotesMD: notesMD}
	}
	report, err := tidy.Inspect(st, opts)
	if err != nil {
		return err
	}
	if *hygieneOnly {
		if *asJSON {
			printJSON(report)
			return nil
		}
		printHygieneReport(report)
		return nil
	}

	if !report.HasCandidates() {
		if *asJSON {
			printJSON(tidy.ApplyResult{DryRun: !*apply})
			return nil
		}
		fmt.Println("Nothing to tidy: no near-duplicates, expired plans, or low-adoption facts.")
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.LLM.TimeoutS+30)*time.Second)
	defer cancel()
	proposal, err := tidy.Plan(ctx, homeDir, cfg, report, target)
	if err != nil {
		return fmt.Errorf("tidy plan failed (nothing was written): %w", err)
	}
	result := tidy.ApplyResult{DryRun: true, Proposal: proposal}
	if *apply {
		result, err = tidy.Apply(st, cfg, report, proposal, target)
		if err != nil {
			return err
		}
	}
	if *asJSON {
		printJSON(result)
		return nil
	}
	for _, m := range proposal.Merges {
		fmt.Printf("merge %v -> %s\n", m.IDs, m.Replacement)
	}
	for _, r := range proposal.Retire {
		fmt.Printf("retire %s (%s)\n", r.ID, r.Reason)
	}
	if result.DryRun {
		fmt.Printf("Dry run: %d merges, %d retirements proposed. Re-run with --apply to write.\n", len(proposal.Merges), len(proposal.Retire))
	} else {
		fmt.Printf("Applied: %d clusters merged (%d facts superseded), %d retired, notes updated=%v.\n", result.Merged, result.Superseded, result.Retired, result.NotesUpdated)
	}
	return nil
}

func printHygieneReport(r tidy.Report) {
	fmt.Printf("# Hygiene: %d active facts scanned in %dms, %d findings\n", r.ActiveFacts, r.ElapsedMS, r.IssueCount())
	if r.Dismissed > 0 {
		fmt.Printf("(%d ignored findings hidden; --include-dismissed shows them)\n", r.Dismissed)
	}
	if len(r.NearDuplicates) > 0 {
		fmt.Printf("\n## Near-duplicate clusters (%d)\n", len(r.NearDuplicates))
		for i, c := range r.NearDuplicates {
			fmt.Printf("%d.\n", i+1)
			for _, f := range c.Facts {
				fmt.Printf("   [%s] (%s) %s\n", f.ID, f.Category, f.Content)
			}
		}
	}
	if len(r.ExpiredPlanned) > 0 {
		fmt.Printf("\n## Expired planned (%d) — `pro-memory verify <id>` to extend, or `pro-memory forget <id>`\n", len(r.ExpiredPlanned))
		for _, f := range r.ExpiredPlanned {
			fmt.Printf("   [%s] expired %s: %s\n", f.ID, time.Unix(f.ExpiresAt, 0).Format("2006-01-02"), f.Content)
		}
	}
	if len(r.LowAdoption) > 0 {
		fmt.Printf("\n## Recalled but never used (%d)\n", len(r.LowAdoption))
		for _, f := range r.LowAdoption {
			fmt.Printf("   [%s] recalled %d: %s\n", f.ID, f.Recalled, f.Content)
		}
	}
	if len(r.FormatIssues) > 0 {
		fmt.Printf("\n## Format issues (%d)\n", len(r.FormatIssues))
		for _, f := range r.FormatIssues {
			fmt.Printf("   [%s] %s\n", f.Fact.ID, f.Detail)
		}
	}
	if len(r.RegistryIssues) > 0 {
		fmt.Printf("\n## Registry issues (%d) — `pro-memory projects prune` to clean\n", len(r.RegistryIssues))
		for _, a := range r.RegistryIssues {
			fmt.Printf("   [%s] %s (%s): %s\n", a.ProjectKey, a.Name, a.Reason, a.Root)
		}
	}
}
