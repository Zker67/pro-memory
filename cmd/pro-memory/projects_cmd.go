package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/llm"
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
	if *role != "" && !project.IsValidRole(*role) {
		return fmt.Errorf("invalid --role %q (expected project|hub|reference)", *role)
	}
	if *status != "" && !project.IsValidStatus(*status) {
		return fmt.Errorf("invalid --status %q (expected active|archived)", *status)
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

	rec, err := st.ResolveRegisteredProject(target)
	if err != nil {
		// Register path on the fly if target is a valid directory path.
		info, statErr := os.Stat(target)
		if statErr != nil || !info.IsDir() {
			return fmt.Errorf("project %q not found in registry and is not an existing directory", target)
		}
		id := project.Resolve(target)
		hints := project.Inspect(id.Root)
		rec = store.ProjectRecord{
			Key:     id.Key,
			Name:    id.Name,
			Root:    id.Root,
			Role:    project.RoleProject,
			Aliases: project.NormalizeAliases(hints.Aliases...),
			Summary: hints.Summary,
			Status:  project.StatusActive,
		}
	}

	if *role != "" {
		rec.Role = project.NormalizeRole(*role)
	}
	if *aliases != "" {
		rec.Aliases = project.NormalizeAliases(*aliases)
	}
	if *addAlias != "" {
		rec.Aliases = project.NormalizeAliases(rec.Aliases, *addAlias)
	}
	if *summary != "" {
		rec.Summary = strings.TrimSpace(*summary)
	}
	if *status != "" {
		rec.Status = project.NormalizeStatus(*status)
	}
	if *realm != "" {
		if strings.EqualFold(strings.TrimSpace(*realm), "none") {
			rec.Realm = ""
		} else if rec.Realm = store.NormalizeRealm(*realm); rec.Realm == "" {
			return fmt.Errorf("invalid --realm %q (expected letters, digits, '-' or '_')", *realm)
		}
	}
	if *parent != "" {
		if strings.EqualFold(strings.TrimSpace(*parent), "none") {
			rec.ParentKey = ""
		} else if pRec, pErr := st.ResolveRegisteredProject(*parent); pErr == nil {
			rec.ParentKey = pRec.Key
		} else {
			pID := project.Resolve(*parent)
			rec.ParentKey = pID.Key
		}
	}

	saved, err := st.UpsertProjectRecord(rec)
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
	if *role != project.RoleProject && *role != project.RoleReference {
		return fmt.Errorf("invalid --role %q for scan (expected project|reference)", *role)
	}
	realm := store.NormalizeRealm(*realmFlag)
	if strings.TrimSpace(*realmFlag) != "" && realm == "" {
		return fmt.Errorf("invalid --realm %q (expected letters, digits, '-' or '_')", *realmFlag)
	}

	target := strings.TrimSpace(fs.Arg(0))
	if target == "" {
		cwd, _ := os.Getwd()
		target = cwd
	}
	discovered, err := project.ScanSubprojects(target, project.ScanOptions{
		Role:     *role,
		MaxDepth: *depth,
	})
	if err != nil {
		return err
	}

	hubID := project.Resolve(target)
	type scanReportItem struct {
		Key     string   `json:"project_key"`
		Name    string   `json:"name"`
		Root    string   `json:"root"`
		Role    string   `json:"role"`
		Summary string   `json:"summary,omitempty"`
		Aliases []string `json:"aliases,omitempty"`
		Sources []string `json:"sources,omitempty"`
	}

	var report []scanReportItem
	if !*dryRun {
		st, err := store.Open(homeDir, config.StateDBPath(homeDir))
		if err != nil {
			return err
		}
		defer st.Close()

		parentKey := ""
		if *markHub {
			hubHints := project.Inspect(hubID.Root)
			existingHub, gErr := st.GetProjectByKey(hubID.Key)
			hubSummary := hubHints.Summary
			hubAliases := project.NormalizeAliases(hubHints.Aliases...)
			hubRealm := realm
			if gErr == nil {
				if existingHub.Summary != "" {
					hubSummary = existingHub.Summary
				}
				hubAliases = project.NormalizeAliases(existingHub.Aliases, hubAliases)
				if hubRealm == "" {
					hubRealm = existingHub.Realm
				}
			}
			savedHub, err := st.UpsertProjectRecord(store.ProjectRecord{
				Key:     hubID.Key,
				Name:    hubID.Name,
				Root:    hubID.Root,
				Role:    project.RoleHub,
				Aliases: hubAliases,
				Summary: hubSummary,
				Status:  project.StatusActive,
				Realm:   hubRealm,
			})
			if err != nil {
				return err
			}
			parentKey = savedHub.Key
		} else if existingHub, gErr := st.GetProjectByKey(hubID.Key); gErr == nil && existingHub.Role == project.RoleHub {
			parentKey = existingHub.Key
		}

		for _, item := range discovered {
			existing, gErr := st.GetProjectByKey(item.Identity.Key)
			rec := store.ProjectRecord{
				Key:       item.Identity.Key,
				Name:      item.Identity.Name,
				Root:      item.Identity.Root,
				Role:      item.Role,
				Aliases:   project.NormalizeAliases(item.Hints.Aliases...),
				Summary:   item.Hints.Summary,
				ParentKey: parentKey,
				Status:    project.StatusActive,
				Realm:     realm,
			}
			if gErr == nil {
				// Preserve user-curated summary/aliases/status/realm on re-scan; only fill blanks.
				rec.Status = existing.Status
				if rec.Realm == "" {
					rec.Realm = existing.Realm
				}
				if existing.Summary != "" {
					rec.Summary = existing.Summary
				}
				rec.Aliases = project.NormalizeAliases(existing.Aliases, rec.Aliases)
				if existing.ParentKey != "" && parentKey == "" {
					rec.ParentKey = existing.ParentKey
				}
			}
			saved, err := st.UpsertProjectRecord(rec)
			if err != nil {
				return err
			}
			report = append(report, scanReportItem{
				Key:     saved.Key,
				Name:    saved.Name,
				Root:    saved.Root,
				Role:    saved.Role,
				Summary: saved.Summary,
				Aliases: item.Hints.Aliases,
				Sources: item.Hints.Sources,
			})
		}
	} else {
		for _, item := range discovered {
			report = append(report, scanReportItem{
				Key:     item.Identity.Key,
				Name:    item.Identity.Name,
				Root:    item.Identity.Root,
				Role:    item.Role,
				Summary: item.Hints.Summary,
				Aliases: item.Hints.Aliases,
				Sources: item.Hints.Sources,
			})
		}
	}

	printJSON(map[string]any{
		"dry_run":    *dryRun,
		"scanned":    hubID.Root,
		"mark_hub":   *markHub,
		"role":       *role,
		"count":      len(report),
		"discovered": report,
	})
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

	proj := project.Resolve(target)
	hints := project.Inspect(proj.Root)

	st, err := store.Open(homeDir, config.StateDBPath(homeDir))
	if err != nil {
		return err
	}
	defer st.Close()

	if !*dryRun {
		if err := st.UpsertProject(proj); err != nil {
			return err
		}
		if hints.Summary != "" || len(hints.Aliases) > 0 {
			_ = st.UpdateProjectProfile(proj.Key, hints.Summary, project.NormalizeAliases(hints.Aliases...))
		}
	}

	cons := llm.NewConsolidator(cfg, st)
	mode := "deterministic"
	var sum llm.ApplySummary
	if !*noLLM && cons.ClientReady() == nil && (hints.ContextSnippet != "" || hints.Summary != "") {
		mode = "llm"
		_, s, err := cons.BootstrapProjectFromDocs(context.Background(), proj, *dryRun)
		if err != nil {
			return fmt.Errorf("bootstrap project via LLM: %w", err)
		}
		sum = s
	}

	printJSON(map[string]any{
		"dry_run": *dryRun,
		"mode":    mode,
		"project": proj,
		"hints":   hints,
		"summary": sum,
	})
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
