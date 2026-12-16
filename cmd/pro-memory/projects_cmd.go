package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/ops"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

func cmdProjects(homeDir string, cfg config.Config, args []string) error {
	if len(args) == 0 || args[0] == "list" {
		rest := args
		if len(rest) > 0 && rest[0] == "list" {
			rest = rest[1:]
		}
		return cmdProjectsList(homeDir, rest)
	}
	switch args[0] {
	case "set":
		return cmdProjectsSet(homeDir, args[1:])
	case "scan":
		return cmdProjectsScan(homeDir, args[1:])
	case "bootstrap":
		return cmdProjectsBootstrap(homeDir, cfg, args[1:])
	case "prune":
		return cmdProjectsPrune(homeDir, args[1:])
	default:
		return fmt.Errorf("unknown projects subcommand %q (expected list|set|scan|bootstrap|prune)", args[0])
	}
}

func cmdProjectsList(homeDir string, args []string) error {
	fs := flag.NewFlagSet("projects list", flag.ContinueOnError)
	role := fs.String("role", "all", "Filter by role: all|project|hub|reference")
	status := fs.String("status", project.StatusActive, "Filter by status: active|archived|all")
	asJSON := fs.Bool("json", false, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	st, err := store.Open(homeDir, config.StateDBPath(homeDir))
	if err != nil {
		return err
	}
	defer st.Close()

	records, err := st.ListProjectRecords(*role, *status)
	if err != nil {
		return err
	}
	if *asJSON {
		printJSON(records)
		return nil
	}
	if len(records) == 0 {
		fmt.Println("No registered projects found.")
		return nil
	}
	for _, r := range records {
		line := fmt.Sprintf("[%s] (%s | %s | facts=%d) %s", r.Key, r.Role, r.Status, r.ActiveFacts, r.Name)
		if r.Realm != "" {
			line += fmt.Sprintf(" {realm: %s}", r.Realm)
		}
		if r.Aliases != "" {
			line += fmt.Sprintf(" [aliases: %s]", r.Aliases)
		}
		if r.Summary != "" {
			line += " — " + r.Summary
		}
		fmt.Println(line)
	}
	return nil
}

func cmdProjectsSet(homeDir string, args []string) error {
	fs := flag.NewFlagSet("projects set", flag.ContinueOnError)
	role := fs.String("role", "", "Project role: project|hub|reference")
	aliases := fs.String("aliases", "", "Comma-separated aliases (replaces existing aliases when set)")
	addAlias := fs.String("add-alias", "", "Append comma-separated aliases without removing existing ones")
	summary := fs.String("summary", "", "One-sentence project summary")
	parent := fs.String("parent", "", "Parent hub project key or directory path (use 'none' to clear)")
	status := fs.String("status", "", "Status: active|archived")
	realm := fs.String("realm", "", "Isolation realm slug, e.g. personal|work (use 'none' to clear; hub realms flow to children)")
	if err := fs.Parse(reorderFlagsBeforePositional(args, nil)); err != nil {
		return err
	}
	target := strings.TrimSpace(fs.Arg(0))
	if target == "" {
		cwd, _ := os.Getwd()
		target = cwd
	}

	st, err := store.Open(homeDir, config.StateDBPath(homeDir))
	if err != nil {
		return err
	}
	defer st.Close()

	rec, err := ops.ResolveOrRegister(st, target)
	if err != nil {
		return err
	}
	// An empty flag keeps the current value.
	set := func(v *string) *string {
		if *v == "" {
			return nil
		}
		return v
	}
	edit := ops.ProjectEdit{
		Role: set(role), Aliases: set(aliases), AddAlias: set(addAlias), Summary: set(summary),
		Status: set(status), Realm: set(realm), Parent: set(parent),
	}
	saved, err := ops.ApplyProjectEdit(st, rec, edit)
	if err != nil {
		return err
	}
	printJSON(saved)
	return nil
}

func cmdProjectsScan(homeDir string, args []string) error {
	fs := flag.NewFlagSet("projects scan", flag.ContinueOnError)
	markHub := fs.Bool("mark-hub", false, "Register the scanned root directory itself with role=hub")
	role := fs.String("role", project.RoleProject, "Role for discovered subprojects: project|reference")
	depth := fs.Int("depth", 1, "Directory scan depth (1..5; default 1)")
	dryRun := fs.Bool("dry-run", false, "Preview discovered repositories without writing state.db")
	realmFlag := fs.String("realm", "", "Isolation realm applied to the hub (with --mark-hub) and every discovered subproject")
	if err := fs.Parse(reorderFlagsBeforePositional(args, map[string]bool{"mark-hub": true, "dry-run": true})); err != nil {
		return err
	}
	target := strings.TrimSpace(fs.Arg(0))
	if target == "" {
		cwd, _ := os.Getwd()
		target = cwd
	}
	req := ops.ScanRequest{Root: target, Role: *role, Depth: *depth, MarkHub: *markHub, Realm: *realmFlag, DryRun: *dryRun}
	var st *store.Store
	if !*dryRun {
		opened, err := store.Open(homeDir, config.StateDBPath(homeDir))
		if err != nil {
			return err
		}
		defer opened.Close()
		st = opened
	}
	report, err := ops.ScanProjects(st, req)
	if err != nil {
		return err
	}
	printJSON(report)
	return nil
}

func cmdProjectsBootstrap(homeDir string, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("projects bootstrap", flag.ContinueOnError)
	noLLM := fs.Bool("no-llm", false, "Only refresh deterministic cold-start registry profile without calling LLM")
	dryRun := fs.Bool("dry-run", false, "Preview cold-start metadata and distillation without writing")
	if err := fs.Parse(reorderFlagsBeforePositional(args, map[string]bool{"no-llm": true, "dry-run": true})); err != nil {
		return err
	}
	target := strings.TrimSpace(fs.Arg(0))
	if target == "" {
		cwd, _ := os.Getwd()
		target = cwd
	}
	info, err := os.Stat(target)
	if err != nil || !info.IsDir() {
		return errors.New("usage: pro-memory projects bootstrap [dir] [--no-llm] [--dry-run]")
	}

	st, err := store.Open(homeDir, config.StateDBPath(homeDir))
	if err != nil {
		return err
	}
	defer st.Close()

	report, err := ops.BootstrapProject(context.Background(), st, cfg, target, *noLLM, *dryRun)
	if err != nil {
		return err
	}
	printJSON(report)
	return nil
}

func cmdProjectsPrune(homeDir string, args []string) error {
	fs := flag.NewFlagSet("projects prune", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", false, "Preview ephemeral and missing-root projects without modifying state.db")
	if err := fs.Parse(args); err != nil {
		return err
	}
	st, err := store.Open(homeDir, config.StateDBPath(homeDir))
	if err != nil {
		return err
	}
	defer st.Close()

	actions, err := st.PruneProjects(*dryRun)
	if err != nil {
		return err
	}
	printJSON(map[string]any{
		"dry_run": *dryRun,
		"count":   len(actions),
		"actions": actions,
	})
	return nil
}

// reorderFlagsBeforePositional lets users pass positional paths before flags
// (e.g., `pro-memory projects scan ./workspace --mark-hub` or `projects set ./app --add-alias foo`).
func reorderFlagsBeforePositional(args []string, boolFlags map[string]bool) []string {
	var flagsPart []string
	var posPart []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			posPart = append(posPart, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			flagsPart = append(flagsPart, a)
			if strings.Contains(a, "=") {
				continue
			}
			name := strings.TrimLeft(a, "-")
			if boolFlags != nil && boolFlags[name] {
				continue
			}
			if i+1 < len(args) {
				flagsPart = append(flagsPart, args[i+1])
				i++
			}
			continue
		}
		posPart = append(posPart, a)
	}
	return append(flagsPart, posPart...)
}
