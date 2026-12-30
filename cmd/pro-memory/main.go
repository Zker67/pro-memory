package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/doctor"
	"github.com/Zker67/pro-memory/internal/history"
	"github.com/Zker67/pro-memory/internal/historycli"
	"github.com/Zker67/pro-memory/internal/historysource"
	"github.com/Zker67/pro-memory/internal/hook"
	"github.com/Zker67/pro-memory/internal/llm"
	"github.com/Zker67/pro-memory/internal/native"
	"github.com/Zker67/pro-memory/internal/nativeclaim"
	"github.com/Zker67/pro-memory/internal/ops"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/recall"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/syncer"
	"github.com/Zker67/pro-memory/internal/version"
)

const Version = version.CLI

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "pro-memory error: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		printUsage()
		return nil
	}

	cmd, rest := args[0], args[1:]
	switch cmd {
	case "version", "--version":
		fmt.Printf("pro-memory %s\n", Version)
		return nil
	case "history":
		return historycli.Run(rest, os.Stdin, os.Stdout)
	}

	homeDir, err := config.HomeDir()
	if err != nil {
		return err
	}
	// Never cache startup grants for the lifetime of a stdio server.
	switch cmd {
	case "history-clear":
		return cmdHistoryClear(homeDir, rest)
	case "mcp":
		return cmdMCP(homeDir, rest)
	case "memory":
		return cmdMemory(homeDir, rest)
	}

	cfg, err := config.Load(homeDir)
	if err != nil {
		return err
	}

	switch cmd {
	case "setup":
		return cmdSetup(homeDir, cfg, rest)
	case "config":
		return cmdConfig(homeDir, cfg, rest)
	case "add":
		return cmdAdd(homeDir, cfg, rest)
	case "forget":
		return cmdForget(homeDir, cfg, rest)
	case "verify":
		return cmdVerify(homeDir, cfg, rest)
	case "edit":
		return cmdEdit(homeDir, cfg, rest)
	case "restore":
		return cmdRestore(homeDir, cfg, rest)
	case "search":
		return cmdSearch(homeDir, cfg, rest)
	case "list":
		return cmdList(homeDir, rest)
	case "show":
		return cmdShow(homeDir, rest)
	case "projects":
		return cmdProjects(homeDir, cfg, rest)
	case "repo":
		return cmdRepo(homeDir, cfg, rest)
	case "sync":
		return cmdSync(homeDir, cfg, rest)
	case "import-legacy":
		return cmdImportLegacy(homeDir, cfg, rest)
	case "hook":
		return cmdHook(homeDir, cfg, rest)
	case "hooks":
		return cmdHooks(homeDir, cfg, rest)
	case "service":
		return cmdService(homeDir, cfg, rest)
	case "status":
		return cmdStatus(homeDir, cfg, rest)
	case "usage":
		return cmdUsage(homeDir, rest)
	case "doctor":
		return cmdDoctor(homeDir, cfg, rest)
	case "tidy":
		return cmdTidy(homeDir, cfg, rest)
	default:
		printUsage()
		return fmt.Errorf("unknown command %q", cmd)
	}
}

func printUsage() {
	fmt.Println(`pro-memory - Local-first, cross-agent long-term memory CLI

Usage:
  pro-memory <command> [flags]

Core commands:
  setup           Initialize ~/.pro-memory config (provider, model, collector)
  config          Inspect or update config (list | set <key> <value>)
                  Keep history browsable without extraction: config set collector.extract.codex false
  sync            Scan authorized native history and consolidate pending messages
  import-legacy   Distill legacy .ai_memory/ folders into pro-memory (read-only)
  add             Manually record a durable global or project memory fact
  forget          Mark an active memory fact as deleted and refresh notes
  verify          Mark a fact as re-verified (planned facts get their TTL extended)
  edit            Edit a fact (new text or owner supersedes it; category/tags change in place)
  restore         Bring a forgotten (deleted) fact back
  search          Hybrid search (global + current project, optional cross-project routing)
  history         Read authorized history (clients | list | search | show | context | inspect | batch, --help)
  history-clear   Preview or clear local history-only sessions (--agent ID | --all, --preview first)
  memory          Search memory and history, manage native sources and review suggestions (--help)
  mcp             Run the stdio server with read-only history and optional memory tools (--help)
  list            List stored memory facts
  show            Display bounded global/profile.md and project notes.md
  projects        Manage project registry, hub/reference roles, scan & cold-start bootstrap
  repo            Manage cross-machine Git-tracked .pro-memory/ (enable | sync | status | disable)
  service         Manage pro-memory service state (status | start | stop)
  hooks           Manage injection and recall (status | install | uninstall | enable | disable)
                  New installations start with all hooks off. Enable one with:
                  pro-memory hooks enable --host codex
                  History collection uses collector.mode and source directories separately.
  hook            Internal hook runner invoked by agent hosts
  status          Show memory counts, watermarks, and current project scope
  usage           Report Jev input tokens by stage and model [--days 7] [--json]
  doctor          Run secret-safe health diagnostics
  tidy            Memory hygiene: --hygiene (zero-LLM report) | default dry-run proposals | --apply
  version         Show CLI version`)
}

func cmdSetup(homeDir string, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	provider := fs.String("provider", "", "LLM provider: openai|anthropic|gemini|ollama|none")
	baseURL := fs.String("base-url", "", "LLM API base URL")
	model := fs.String("model", "", "Consolidation model name")
	apiKey := fs.String("api-key", "", "API key to save into isolated ~/.pro-memory/credentials.json (0600)")
	apiKeyEnv := fs.String("api-key-env", "", "Environment variable name holding the API key")
	thinking := fs.String("thinking", "", "Thinking mode toggle: default|enabled|disabled")
	jsonMode := fs.String("json-mode", "", "Force response_format=json_object on OpenAI-compatible APIs: true|false")
	recallMode := fs.String("recall-mode", "", "Card recall mode: local|decision")
	recallBaseURL := fs.String("recall-base-url", "", "Decision model API base URL (default: https://api.typesafe.ai)")
	recallModel := fs.String("recall-model", "", "Decision model ID (default: jev-latest)")
	recallAPIKey := fs.String("recall-api-key", "", "Decision model API key saved into isolated credentials.json (0600)")
	recallAPIKeyEnv := fs.String("recall-api-key-env", "", "Env var name holding the decision model API key (default: TYPESAFE_API_KEY)")
	colMode := fs.String("collector", "", "Collector mode: native|off")
	localSources := fs.Bool("enable-local-sources", false, "Add detected local history directories without replacing existing selections (default on first setup)")
	if err := checkLegacyOptions(args); err != nil {
		return err
	}
	if err := fs.Parse(args); err != nil {
		return err
	}

	if *provider != "" {
		if err := cfg.SetKey("llm.provider", *provider); err != nil {
			return err
		}
	}
	if *baseURL != "" {
		_ = cfg.SetKey("llm.base_url", *baseURL)
	}
	if *model != "" {
		_ = cfg.SetKey("llm.model", *model)
	}
	if *apiKeyEnv != "" {
		_ = cfg.SetKey("llm.api_key_env", *apiKeyEnv)
	}
	if *thinking != "" {
		if err := cfg.SetKey("llm.thinking", *thinking); err != nil {
			return err
		}
	}
	if *jsonMode != "" {
		if err := cfg.SetKey("llm.json_mode", *jsonMode); err != nil {
			return err
		}
	}
	if *recallMode != "" {
		if err := cfg.SetKey("recall.mode", *recallMode); err != nil {
			return err
		}
	}
	if *recallBaseURL != "" {
		_ = cfg.SetKey("recall.base_url", *recallBaseURL)
	}
	if *recallModel != "" {
		_ = cfg.SetKey("recall.model", *recallModel)
	}
	if *recallAPIKeyEnv != "" {
		_ = cfg.SetKey("recall.api_key_env", *recallAPIKeyEnv)
	}
	if *colMode != "" {
		if err := cfg.SetKey("collector.mode", *colMode); err != nil {
			return err
		}
	}

	if *localSources || historysource.FreshProfile(homeDir) {
		if err := historysource.SetInitialRoots(context.Background(), &cfg); err != nil {
			return err
		}
	}
	if err := config.Save(homeDir, cfg); err != nil {
		return err
	}
	if *apiKey != "" {
		if err := config.SaveAPIKey(homeDir, *apiKey); err != nil {
			return err
		}
	}
	if *recallAPIKey != "" {
		if err := config.SaveRecallAPIKey(homeDir, *recallAPIKey); err != nil {
			return err
		}
	}
	st, err := store.Open(homeDir, config.StateDBPath(homeDir))
	if err != nil {
		return err
	}
	defer st.Close()

	fmt.Printf("Saved config: %s\n", config.ConfigPath(homeDir))
	if len(cfg.Hosts.Disabled) == len(config.ValidHosts()) {
		fmt.Fprintln(os.Stderr, "Hook injection and recall are off for every host. To enable one installed hook, run e.g. pro-memory hooks enable --host codex.")
	}
	printJSON(cfg.SanitizedMap(homeDir))
	return nil
}

func cmdConfig(homeDir string, cfg config.Config, args []string) error {
	if len(args) == 0 || args[0] == "list" {
		printJSON(cfg.SanitizedMap(homeDir))
		return nil
	}
	if args[0] == "set" {
		if len(args) != 3 {
			return errors.New("usage: pro-memory config set <key> <value>")
		}
		if strings.EqualFold(strings.TrimSpace(args[1]), "llm.api_key") {
			if err := config.SaveAPIKey(homeDir, args[2]); err != nil {
				return err
			}
			fmt.Println("Saved LLM API key into isolated credentials.json (not stored in config.json)")
			printJSON(cfg.SanitizedMap(homeDir))
			return nil
		}
		if strings.EqualFold(strings.TrimSpace(args[1]), "recall.api_key") {
			if err := config.SaveRecallAPIKey(homeDir, args[2]); err != nil {
				return err
			}
			fmt.Println("Saved recall decision-model API key into isolated credentials.json (not stored in config.json)")
			printJSON(cfg.SanitizedMap(homeDir))
			return nil
		}
		if err := cfg.SetKey(args[1], args[2]); err != nil {
			return err
		}
		if err := config.Save(homeDir, cfg); err != nil {
			return err
		}
		fmt.Printf("Updated %s\n", args[1])
		printJSON(cfg.SanitizedMap(homeDir))
		return nil
	}
	if args[0] == "unset" {
		if len(args) == 2 && strings.EqualFold(strings.TrimSpace(args[1]), "llm.api_key") {
			if err := config.SaveAPIKey(homeDir, ""); err != nil {
				return err
			}
			fmt.Println("Cleared saved LLM API key from credentials.json")
			printJSON(cfg.SanitizedMap(homeDir))
			return nil
		}
		if len(args) == 2 && strings.EqualFold(strings.TrimSpace(args[1]), "recall.api_key") {
			if err := config.SaveRecallAPIKey(homeDir, ""); err != nil {
				return err
			}
			fmt.Println("Cleared saved recall API key from credentials.json")
			printJSON(cfg.SanitizedMap(homeDir))
			return nil
		}
		return errors.New("usage: pro-memory config unset <llm.api_key|recall.api_key>")
	}
	return fmt.Errorf("unknown config subcommand %q (expected list|set|unset)", args[0])
}

func cmdAdd(homeDir string, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	isGlobal := fs.Bool("global", false, "Store in global profile scope instead of current project")
	projDir := fs.String("project", "", "Target project directory (defaults to current working directory)")
	category := fs.String("category", "fact", "Category: preference|decision|pitfall|workflow|planned|fact")
	tags := fs.String("tags", "", "Comma-separated tags")
	asJSON := fs.Bool("json", false, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	content := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if content == "" {
		return errors.New("usage: pro-memory add [--global|--project <dir>] [--category ...] [--tags ...] <text>")
	}

	st, err := store.Open(homeDir, config.StateDBPath(homeDir))
	if err != nil {
		return err
	}
	defer st.Close()

	var proj project.Identity
	if !*isGlobal {
		cwd := *projDir
		if cwd == "" {
			cwd, _ = os.Getwd()
		}
		proj = project.Resolve(cwd)
	}

	added, err := ops.AddFact(st, cfg, proj, *category, *tags, content)
	if err != nil {
		return err
	}
	if *asJSON {
		printJSON(added)
		return nil
	}
	fmt.Printf("Saved [%s] (%s/%s): %s\n", added.ID, added.Scope, added.Category, added.Content)
	return nil
}

func cmdForget(homeDir string, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("forget", flag.ContinueOnError)
	// Deprecated and ignored: notes are refreshed for each forgotten fact's own project. Kept so old scripts still parse.
	_ = fs.String("project", "", "Deprecated, ignored (each forgotten fact's own project is refreshed)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: pro-memory forget <fact-id-or-prefix>")
	}
	st, err := store.Open(homeDir, config.StateDBPath(homeDir))
	if err != nil {
		return err
	}
	defer st.Close()

	forgotten, err := ops.Forget(st, cfg, fs.Arg(0))
	if err != nil {
		return err
	}
	if len(forgotten) == 0 {
		return fmt.Errorf("no active memory matching %q", fs.Arg(0))
	}
	fmt.Printf("Marked %d memory entry as deleted.\n", len(forgotten))
	return nil
}

func cmdVerify(homeDir string, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	extendDays := fs.Int("extend-days", cfg.Sync.PlannedTTLDays, "Days to extend planned facts from now (0 keeps current expiry)")
	if err := fs.Parse(reorderFlagsBeforePositional(args, nil)); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: pro-memory verify [--extend-days N] <fact-id-or-prefix>")
	}
	if *extendDays < 0 {
		return fmt.Errorf("invalid --extend-days %d (expected >= 0)", *extendDays)
	}
	st, err := store.Open(homeDir, config.StateDBPath(homeDir))
	if err != nil {
		return err
	}
	defer st.Close()

	verified, err := ops.Verify(st, cfg, fs.Arg(0), *extendDays)
	if err != nil {
		return err
	}
	if len(verified) == 0 {
		return fmt.Errorf("no active memory matching %q", fs.Arg(0))
	}
	for _, f := range verified {
		if f.ExpiresAt > 0 {
			fmt.Printf("Verified [%s] (%s/%s, expires %s): %s\n", f.ID, f.Scope, f.Category, time.Unix(f.ExpiresAt, 0).Format("2006-01-02"), f.Content)
		} else {
			fmt.Printf("Verified [%s] (%s/%s): %s\n", f.ID, f.Scope, f.Category, f.Content)
		}
	}
	return nil
}

func cmdSearch(homeDir string, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	projDir := fs.String("project", "", "Project directory (defaults to CWD)")
	limit := fs.Int("limit", cfg.Injection.RecallLimit, "Max results")
	mode := fs.String("mode", "", "Override recall mode: local|decision (defaults to config recall.mode)")
	crossProj := fs.String("cross-project", "", "Override cross-project routing: true|false")
	explain := fs.Bool("explain", false, "Print decision strategy, candidate scores, routing details, and latency")
	asJSON := fs.Bool("json", false, "Output JSON")
	exact := fs.Bool("exact", false, "Literal substring match on id/tags/content (IPs, ports, config keys, error codes); bypasses tokenization and min_score")
	offset := fs.Int("offset", 0, "Pagination offset for --exact")
	allProjects := fs.Bool("all-projects", false, "With --exact: search every registered project in the current realm")
	crossRealm := fs.Bool("cross-realm", false, "Temporarily ignore realm boundaries for this search")
	boolFlags := map[string]bool{"explain": true, "json": true, "exact": true, "all-projects": true, "cross-realm": true}
	if err := fs.Parse(reorderFlagsBeforePositional(args, boolFlags)); err != nil {
		return err
	}
	query := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if query == "" {
		return errors.New("usage: pro-memory search [--project <dir>] [--limit N] [--mode local|decision] [--cross-project true|false] [--exact [--offset N] [--all-projects]] [--cross-realm] [--explain] <query>")
	}
	cwd := *projDir
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	proj := project.Resolve(cwd)

	st, err := store.Open(homeDir, config.StateDBPath(homeDir))
	if err != nil {
		return err
	}
	defer st.Close()

	if *crossRealm {
		cfg.Recall.EnforceRealm = false
	}
	if *exact {
		limitN := *limit
		if !flagWasSet(fs, "limit") {
			limitN = store.DefaultExactSearchLimit
		}
		return runExactSearch(st, cfg, proj, query, limitN, *offset, *allProjects, *asJSON)
	}

	// For interactive `pro-memory search`, allow a slightly more generous timeout and show all matched cards (min_score=0 in local search).
	searchCfg := cfg
	searchCfg.Injection.MinScore = 0
	if strings.TrimSpace(*crossProj) != "" {
		b, parseErr := strconv.ParseBool(strings.TrimSpace(*crossProj))
		if parseErr != nil {
			return fmt.Errorf("invalid --cross-project %q (expected true|false)", *crossProj)
		}
		searchCfg.Recall.CrossProject = b
	}
	if *mode == "decision" || (searchCfg.Recall.Mode == "decision" && *mode == "") {
		if searchCfg.Recall.TimeoutMS < 3000 {
			searchCfg.Recall.TimeoutMS = 3000
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
	defer cancel()

	engine := recall.NewEngine(homeDir, searchCfg, st)
	res, err := engine.Recall(ctx, proj.Key, query, *limit, nil, "", *mode)
	if err != nil {
		return err
	}
	if *asJSON {
		printJSON(res)
		return nil
	}
	if len(res.Facts) == 0 && len(res.ReferenceHints) == 0 {
		fmt.Printf("No matching memories found (mode=%s).\n", res.ModeUsed)
		if *explain {
			printSearchExplain(res, searchCfg.Recall.MinNoul)
		}
		return nil
	}
	fmt.Printf("# Recall mode: %s", res.ModeUsed)
	if res.RouteSource != "" {
		var names []string
		for _, rp := range res.RoutedProjects {
			names = append(names, fmt.Sprintf("%s(%s)", rp.Name, rp.Role))
		}
		fmt.Printf(" | routed(%s): %s", res.RouteSource, strings.Join(names, ", "))
	}
	if res.FallbackErr != "" {
		fmt.Printf(" (decision fallback reason: %s)", res.FallbackErr)
	}
	fmt.Println()
	for _, f := range res.Facts {
		scopeLabel := f.Scope
		if f.Scope == store.ScopeProject && f.ProjectKey != proj.Key {
			name := res.ProjectNames[f.ProjectKey]
			if name == "" {
				name = f.ProjectKey
			}
			scopeLabel = "ref:" + name
		}
		fmt.Printf("[%s] (%s/%s score=%.2f) %s\n", f.ID, scopeLabel, f.Category, f.Score, f.Content)
	}
	for _, rp := range res.ReferenceHints {
		if strings.TrimSpace(rp.Summary) != "" {
			fmt.Printf("[ref-project:%s | %s] path=%s — %s\n", rp.Name, rp.Role, rp.Root, rp.Summary)
		} else {
			fmt.Printf("[ref-project:%s | %s] path=%s\n", rp.Name, rp.Role, rp.Root)
		}
	}
	if *explain {
		printSearchExplain(res, searchCfg.Recall.MinNoul)
	}
	return nil
}

func flagWasSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			set = true
		}
	})
	return set
}

func runExactSearch(st *store.Store, cfg config.Config, proj project.Identity, query string, limit, offset int, allProjects, asJSON bool) error {
	res, err := ops.ExactSearch(context.Background(), st, cfg, proj.Key, query, limit, offset, allProjects)
	if err != nil {
		return err
	}
	if asJSON {
		printJSON(res)
		return nil
	}
	if len(res.Hits) == 0 {
		if res.Total > 0 {
			fmt.Printf("No exact matches at offset %d (total=%d).\n", res.Offset, res.Total)
		} else if store.ShouldHintHybridFallback(query) {
			fmt.Println("No exact matches. This looks like a natural-language query; try `pro-memory search` without --exact.")
		} else {
			fmt.Println("No exact matches.")
		}
		return nil
	}
	fmt.Printf("# Exact matches %d-%d of %d\n", res.Offset+1, res.Offset+len(res.Hits), res.Total)
	for _, h := range res.Hits {
		scopeLabel := h.Fact.Scope
		if h.Fact.Scope == store.ScopeProject && h.Fact.ProjectKey != proj.Key {
			scopeLabel = "ref:" + h.Fact.ProjectKey
		}
		fmt.Printf("[%s] (%s/%s) %s\n", h.Fact.ID, scopeLabel, h.Fact.Category, h.Snippet)
	}
	return nil
}

func printSearchExplain(res recall.Result, minNoul float64) {
	fmt.Println()
	fmt.Println("# Decision Explain")
	if res.FallbackErr != "" {
		fmt.Printf("- fallback_reason: %s\n", res.FallbackErr)
	}
	if res.Trace == nil {
		return
	}
	tr := res.Trace
	fmt.Printf("- strategy=%s passes=%d pool=%d hybrid_lexical_hits=%d elapsed=%dms",
		tr.Strategy, tr.Passes, tr.PoolSize, tr.HybridLexicalHits, tr.ElapsedMS)
	if tr.RouteElapsedMS > 0 || res.RouteSource != "" {
		fmt.Printf(" route_source=%s route_elapsed=%dms", res.RouteSource, tr.RouteElapsedMS)
		if tr.RouteNoul > 0 {
			fmt.Printf(" route_noul=%.2f", tr.RouteNoul)
		}
	}
	fmt.Println()
	if res.DecisionNoul > 0 || res.ModeUsed == "decision" {
		fmt.Printf("- needs_memory_noul=%.2f (min_noul=%.2f)\n", res.DecisionNoul, minNoul)
	}
	if len(tr.Candidates) > 0 {
		fmt.Println("- top_candidates:")
		for _, c := range tr.Candidates {
			mark := " "
			if c.Selected {
				mark = "*"
			}
			if c.ChoiceProb > 0 && c.FitNoul > 0 {
				fmt.Printf("  %s [%s/%s] (%s/%s) fit=%.2f choice=%.2f %s\n", mark, c.ShortID, c.ID, c.Scope, c.Category, c.FitNoul, c.ChoiceProb, c.Preview)
			} else if c.FitNoul > 0 || tr.Strategy == "direct_noul" || tr.Strategy == "single_candidate" {
				fmt.Printf("  %s [%s/%s] (%s/%s) fit=%.2f %s\n", mark, c.ShortID, c.ID, c.Scope, c.Category, c.FitNoul, c.Preview)
			} else {
				fmt.Printf("  %s [%s/%s] (%s/%s) choice=%.2f %s\n", mark, c.ShortID, c.ID, c.Scope, c.Category, c.ChoiceProb, c.Preview)
			}
		}
	}
}

func cmdList(homeDir string, args []string) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	isGlobal := fs.Bool("global", false, "Only global facts")
	projDir := fs.String("project", "", "Project directory (defaults to CWD)")
	status := fs.String("status", store.StatusActive, "Status filter: active|superseded|deleted|all")
	limit := fs.Int("limit", 30, "Max results")
	asJSON := fs.Bool("json", false, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	st, err := store.Open(homeDir, config.StateDBPath(homeDir))
	if err != nil {
		return err
	}
	defer st.Close()

	scope := ""
	pKey := ""
	if *isGlobal {
		scope = store.ScopeGlobal
	} else {
		cwd := *projDir
		if cwd == "" {
			cwd, _ = os.Getwd()
		}
		pKey = project.Resolve(cwd).Key
	}
	stFilter := *status
	if stFilter == "all" {
		stFilter = ""
	}
	facts, err := st.ListFacts(scope, pKey, stFilter, *limit)
	if err != nil {
		return err
	}
	if *asJSON {
		printJSON(facts)
		return nil
	}
	if len(facts) == 0 {
		fmt.Println("No memories stored yet.")
		return nil
	}
	now := time.Now().Unix()
	for _, f := range facts {
		extra := ""
		if f.IsExpiredPlanned(now) {
			extra += " [EXPIRED]"
		}
		if f.RecalledCount > 0 {
			extra += fmt.Sprintf(" [used %d/%d]", f.UsedCount, f.RecalledCount)
		}
		fmt.Printf("[%s] (%s/%s %s)%s %s\n", f.ID, f.Scope, f.Category, f.Status, extra, f.Content)
	}
	return nil
}

func cmdShow(homeDir string, args []string) error {
	fs := flag.NewFlagSet("show", flag.ContinueOnError)
	projDir := fs.String("project", "", "Project directory (defaults to CWD)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cwd := *projDir
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	proj := project.Resolve(cwd)
	gPath := store.GlobalProfilePath(homeDir)
	pPath, mode := store.ResolveProjectNotesPath(homeDir, proj)
	gMD, _ := store.ReadMarkdown(gPath)
	pMD, _ := store.ReadMarkdown(pPath)

	fmt.Printf("=== Global Profile (%s) ===\n", gPath)
	if gMD == "" {
		fmt.Println("(empty)")
	} else {
		fmt.Println(gMD)
	}
	fmt.Printf("\n=== Project Notes: %s [%s | mode=%s] (%s) ===\n", proj.Name, proj.Key, mode, pPath)
	if pMD == "" {
		fmt.Println("(empty)")
	} else {
		fmt.Println(pMD)
	}
	return nil
}

func cmdRepo(homeDir string, cfg config.Config, args []string) error {
	if len(args) == 0 {
		args = []string{"status"}
	}
	sub := args[0]
	fs := flag.NewFlagSet("repo "+sub, flag.ContinueOnError)
	projDir := fs.String("project", "", "Target project directory (defaults to CWD)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	cwd := *projDir
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	proj := project.Resolve(cwd)

	st, err := store.Open(homeDir, config.StateDBPath(homeDir))
	if err != nil {
		return err
	}
	defer st.Close()

	switch sub {
	case "status":
		notesPath, mode := store.ResolveProjectNotesPath(homeDir, proj)
		out := map[string]any{
			"project":    proj,
			"mode":       mode,
			"notes_path": notesPath,
		}
		if mode == "repo" {
			factsPath := store.RepoFactsPath(proj.Root)
			out["facts_path"] = factsPath
			if h, err := st.GetFileHash(factsPath); err == nil && h != "" {
				out["last_synced_sha256"] = h
			}
		}
		printJSON(out)
		return nil

	case "enable":
		// Pull first if .pro-memory/ already exists from another machine, then export.
		res, err := ops.RepoEnable(st, cfg, proj)
		if err != nil {
			return err
		}
		printJSON(res)
		return nil

	case "sync":
		res, err := st.SyncRepoBidirectional(proj, cfg.Limits.ProjectNotesMaxLines)
		if err != nil {
			return err
		}
		printJSON(res)
		return nil

	case "disable":
		fmt.Printf("To revert %s to local-only mode, remove %s manually. Local cache under %s remains intact.\n",
			proj.Name, store.RepoMemoryDir(proj.Root), store.ProjectNotesPath(homeDir, proj.Key))
		return nil

	default:
		return fmt.Errorf("unknown repo subcommand %q (expected enable|sync|status|disable)", sub)
	}
}

func checkLegacyOptions(args []string) error {
	for _, arg := range args {
		name, _, _ := strings.Cut(arg, "=")
		switch name {
		case "--wake-db", "-wake-db", "--bootstrap-wake", "-bootstrap-wake", "--bootstrap", "-bootstrap":
			return errors.New("legacy Wake options retired: grant a session directory with config set collector.root.<host> <absolute-path>; new grants consolidate future messages by default")
		}
	}
	return nil
}

func cmdSync(homeDir string, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	if err := checkLegacyOptions(args); err != nil {
		return err
	}
	source := fs.String("source", "native", "Source: native")
	dryRun := fs.Bool("dry-run", false, "Preview pending batches without scanning or advancing progress")
	scanOnly := fs.Bool("scan-only", false, "Collect local history without contacting the model")
	noScan := fs.Bool("no-scan", false, "Process already collected messages only")
	background := fs.Bool("background", false, "Background mode: silent exit if locked or LLM not configured")
	waitIdle := fs.Bool("wait-idle", false, "Wait until conversation stays idle for idle-grace seconds before consolidating")
	retryFailed := fs.Bool("retry-failed", false, "Resume paused and delayed project batches")
	listPaused := fs.Bool("list-paused", false, "List paused project batches with a redacted preview (read only)")
	dropPaused := fs.Int64("drop-paused", 0, "Delete one paused project batch by job id (queued batches are refused)")
	limit := fs.Int("limit", cfg.Limits.SyncBatchMessages, "Max messages per sync batch")
	maxBatches := fs.Int("max-batches", cfg.Sync.MaxBatchesPerRun, "Max batches per foreground run or background round")
	idleGrace := fs.Int("idle-grace", -1, "Ignore messages newer than N seconds (default: config sync.idle_grace_seconds; 0 disables)")
	maxWait := fs.Int("max-wait", -1, "Max wait seconds when --wait-idle is set (default: config sync.max_wait_seconds)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if *limit <= 0 || *source != "native" {
		return errors.New("sync requires a positive limit and source native; grant collector.root.<host> to use native history")
	}
	if *scanOnly && (*dryRun || *noScan || *waitIdle || *retryFailed || *listPaused || *dropPaused != 0) {
		return errors.New("--scan-only cannot be combined with processing options")
	}
	if *retryFailed && (*dryRun || *background) {
		return errors.New("--retry-failed requires a foreground sync without --dry-run")
	}
	if *listPaused || *dropPaused != 0 {
		if *listPaused && *dropPaused != 0 {
			return errors.New("--list-paused and --drop-paused cannot be combined")
		}
		if *dryRun || *background || *retryFailed || *waitIdle {
			return errors.New("--list-paused and --drop-paused cannot be combined with --dry-run, --background, --retry-failed or --wait-idle")
		}
		if *dropPaused < 0 {
			return errors.New("--drop-paused requires a positive job id")
		}
		return cmdSyncPaused(homeDir, *dropPaused)
	}
	if !cfg.Service.Enabled || cfg.Collector.Mode == "off" {
		if !*background {
			fmt.Println("Native collection is disabled.", cfg.Collector.MigrationHint())
		}
		return nil
	}
	// This defer runs after the processing lock and its connection are
	// released. Index maintenance must never hold up the next sync claim.
	scanned := false
	defer func() {
		if scanned {
			if err := history.RefreshIndex(context.Background(), homeDir); err != nil && !*background {
				fmt.Fprintln(os.Stderr, "Warning: history index refresh deferred until the next scan.")
			}
		}
	}()
	var lock *syncer.Lock
	if !*dryRun && !*scanOnly {
		acquire := syncer.AcquireLock
		if !*background {
			acquire = func(home string) (*syncer.Lock, error) {
				return syncer.AcquireLockForeground(home, syncer.DefaultPreemptGrace)
			}
		}
		acquired, err := acquire(homeDir)
		if err != nil {
			if errors.Is(err, syncer.ErrAlreadyRunning) && *background {
				return nil
			}
			return err
		}
		lock = acquired
		defer lock.Release()
	}

	open := store.Open
	if *dryRun {
		open = store.OpenReadOnly
	}
	st, err := open(homeDir, config.StateDBPath(homeDir))
	if *dryRun && os.IsNotExist(err) {
		fmt.Println("No pending history.")
		return nil
	}
	if err != nil {
		return err
	}
	defer st.Close()

	roots := cfg.Collector.ActiveRoots()
	extractRoots := cfg.Collector.ExtractRoots()
	if !*noScan && !*dryRun && !*retryFailed {
		report, err := native.Scan(context.Background(), st, cfg, nil)
		if err != nil {
			return err
		}
		scanned = len(roots) > 0
		if len(roots) == 0 && !*background {
			fmt.Fprintln(os.Stderr, "No native sources authorized. Set collector.root.<host> to a session directory.", cfg.Collector.MigrationHint())
		}
		if *scanOnly {
			if !*background {
				count, err := st.NativePendingFor(extractRoots, cfg.FolderRules...)
				if err != nil {
					return err
				}
				printJSON(map[string]any{"files": report.Files, "changed": report.Changed, "added": report.Added, "skipped": report.Skipped, "errors": report.Errors, "pending": count})
			}
			if report.Errors > 0 {
				return fmt.Errorf("%d native sources or files could not be read; check doctor", report.Errors)
			}
			return nil
		}
		if report.Errors > 0 && !*background {
			fmt.Fprintf(os.Stderr, "Warning: %d native sources or files could not be read; check doctor.\n", report.Errors)
		}
	}

	if len(roots) > 0 && len(extractRoots) == 0 {
		if !*background {
			fmt.Println("History is available for browsing. Extraction is off for all configured sources.")
		}
		return nil
	}
	cons := llm.NewConsolidator(cfg, st)
	if err := cons.ClientReady(); err != nil {
		if *background {
			return nil
		}
		return fmt.Errorf("cannot consolidate: %w", err)
	}

	graceSec := cfg.Sync.IdleGraceSeconds
	if *idleGrace >= 0 {
		graceSec = *idleGrace
	}
	maxWaitSec := cfg.Sync.MaxWaitSeconds
	if *maxWait >= 0 {
		maxWaitSec = *maxWait
	}
	batchesAllowed := *maxBatches
	if batchesAllowed <= 0 || *dryRun {
		batchesAllowed = 1
	}

	worker := syncWorker{
		folderRules: cfg.FolderRules, st: st, cons: cons, lock: lock, background: *background, dryRun: *dryRun, cooldown: cfg.Sync.CooldownSeconds,
	}
	totalQueueDrained := 0
	worker.authorize = func(group []collector.Message) bool {
		live, err := config.Load(homeDir)
		if err != nil || !live.Service.Enabled || live.Collector.Mode != "native" || !slices.Equal(live.FolderRules, cfg.FolderRules) {
			return false
		}
		liveRoots := live.Collector.ExtractRoots()
		granted := map[string]bool{}
		var nativeRows []nativeclaim.Row
		for _, msg := range group {
			key, ok := config.ResolveJobSource(extractRoots, msg.Source, msg.AgentID, msg.OriginRoot)
			if !ok {
				return false
			}
			current, ok := config.ResolveJobSource(liveRoots, msg.Source, msg.AgentID, msg.OriginRoot)
			if !ok || current != key || liveRoots[current] != extractRoots[key] {
				return false
			}
			if !granted[key] {
				if !native.Granted(homeDir, cfg, key, extractRoots[key]) {
					return false
				}
				granted[key] = true
			}
			if msg.Source == "native" {
				nativeRows = append(nativeRows, nativeclaim.Sources(msg.NativeRows, msg.CursorID, msg.AgentID, msg.OriginRoot, msg.SessionKey, msg.Project.Root, msg.Role, msg.Text)...)
			}
		}
		changed, err := st.NativeJobChanged(nativeRows)
		return err == nil && !changed
	}
	inputs := syncInputs{st: st, cfg: cfg, limit: *limit, graceSec: graceSec}
	if *retryFailed {
		if err := st.ResumeSyncJobs("auto"); err != nil {
			return err
		}
	}
	minRequired := 1
	if *background && cfg.Sync.MinNewMessages > 1 {
		minRequired = cfg.Sync.MinNewMessages
	}

	readCooldownUntil := func() time.Time {
		if !*background || cfg.Sync.CooldownSeconds <= 0 {
			return time.Time{}
		}
		var latestTS int64
		for _, key := range []string{hook.LastSyncWatermarkKey, syncer.LastSyncErrorAtKey} {
			lastStr, wErr := st.GetWatermark(key)
			if wErr != nil || lastStr == "" {
				continue
			}
			if ts, pErr := strconv.ParseInt(lastStr, 10, 64); pErr == nil && ts > latestTS {
				latestTS = ts
			}
		}
		if latestTS <= 0 {
			return time.Time{}
		}
		return time.Unix(latestTS, 0).Add(time.Duration(cfg.Sync.CooldownSeconds) * time.Second)
	}

	if !*waitIdle && *background {
		if cdUntil := readCooldownUntil(); !cdUntil.IsZero() && time.Now().Before(cdUntil) {
			return nil
		}
	}

	automatic := *background && !*dryRun
	var retryUntil time.Time
	globalFailures := 0
	for {
		if (*waitIdle && !*dryRun) || !retryUntil.IsZero() {
			until := readCooldownUntil()
			if retryUntil.After(until) {
				until = retryUntil
			}
			// A long backoff must outlive max-wait, which only bounds activity debounce.
			wait := syncer.IdleWaitOptions{
				CooldownUntil: until,
				OnTick:        func() { _ = lock.Touch() },
			}
			if lock != nil && *background {
				// Only a background idle waiter yields; nothing is in flight until the state flips back to running.
				_ = lock.SetState(syncer.LockStateWaiting)
				wait.ShouldYield = func() bool {
					if syncer.PreemptRequested(homeDir) {
						return true
					}
					latest, err := config.Load(homeDir)
					return err != nil || !latest.Service.Enabled || latest.Collector.Mode != "native" ||
						!latest.Sync.AutoTrigger && cfg.Sync.AutoTrigger || !maps.Equal(latest.Collector.ExtractRoots(), extractRoots) || !slices.Equal(latest.FolderRules, cfg.FolderRules)
				}
			}
			if *waitIdle {
				wait.IdleGrace = time.Duration(graceSec) * time.Second
				wait.MaxWait = time.Duration(maxWaitSec) * time.Second
				wait.LastActivity = func() (time.Time, bool) { return syncer.LastActivityTime(homeDir) }
			}
			reason := syncer.WaitForIdle(wait)
			if reason != "preempted" && time.Now().Before(until) {
				reason = syncer.WaitForIdle(syncer.IdleWaitOptions{CooldownUntil: until, OnTick: wait.OnTick, ShouldYield: wait.ShouldYield})
			}
			if lock != nil && *background {
				if reason == "preempted" || syncer.PreemptRequested(homeDir) {
					// A foreground sync takes over; it reads the same queue and watermarks.
					return nil
				}
				_ = lock.SetState(syncer.LockStateRunning)
			}
		}

		cycleStart := time.Now()
		fullRound := true
		retryUntil = time.Time{}
	batches:
		for batch := 0; batch < batchesAllowed; batch++ {
			scheduled := collector.LoadScheduledPrompts(context.Background(), cfg.Collector.CodegDBPath, "")
			inputs.scheduled = scheduled
			worker.scheduled = scheduled
			input, err := inputs.next(minRequired, *dryRun)
			if err != nil {
				return err
			}
			if input.captures == 0 && len(input.jobs) == 0 {
				fullRound = false
				break
			}
			minRequired = 1
			if !*dryRun {
				totalQueueDrained += input.captures
			}
			for _, job := range input.jobs {
				if err := worker.process(job); err != nil {
					if !automatic {
						return err
					}
					globalFailures++
					if globalFailures >= maxSyncFailures {
						return nil
					}
					retryUntil = time.Now().Add(retryDelay(cfg.Sync.CooldownSeconds, globalFailures))
					break batches
				}
				globalFailures = 0
			}
		}
		if !retryUntil.IsZero() {
			continue
		}
		if !*dryRun && worker.messages > 0 {
			if next, err := st.NextSyncJob("auto"); err == nil && next < 0 {
				_ = st.DeleteWatermark(syncer.LastSyncErrorKey)
				_ = st.DeleteWatermark(syncer.LastSyncErrorAtKey)
			}
		}
		if !automatic {
			break
		}
		next, more, err := inputs.nextRun(fullRound)
		if err != nil {
			return err
		}
		if *waitIdle {
			if lastAct, ok := syncer.LastActivityTime(homeDir); ok && lastAct.After(cycleStart) {
				more = true
				next = time.Time{}
			}
		}
		if !more {
			break
		}
		retryUntil = next
		if retryUntil.IsZero() {
			retryUntil = time.Now()
		}
	}

	if *background {
		return nil
	}
	if worker.messages == 0 && worker.filtered == 0 && totalQueueDrained == 0 {
		fmt.Println("No new signal messages to consolidate.")
		return nil
	}
	out := map[string]any{
		"dry_run":                   *dryRun,
		"messages_read":             worker.messages,
		"filtered_scheduled_inputs": worker.filtered,
		"policy_splits":             worker.splits,
		"size_splits":               worker.sizeSplits,
		"queue_drained":             totalQueueDrained,
		"projects":                  worker.summaries,
	}
	if len(worker.failures) > 0 {
		out["errors"] = worker.failures
	}
	printJSON(out)
	return nil
}

// Listing is read-only. Deletion takes the dispatcher lock in ops.
func cmdSyncPaused(homeDir string, dropID int64) error {
	open := store.OpenReadOnly
	if dropID > 0 {
		open = store.Open
	}
	st, err := open(homeDir, config.StateDBPath(homeDir))
	if dropID == 0 && os.IsNotExist(err) {
		fmt.Println("No paused sync jobs.")
		return nil
	}
	if err != nil {
		return err
	}
	defer st.Close()
	if dropID > 0 {
		job, err := ops.DropPausedSyncJob(st, dropID, "foreground")
		if err != nil {
			return err
		}
		printJSON(map[string]any{"dropped": job})
		return nil
	}
	jobs, err := st.ListSyncJobs(0)
	if err != nil {
		return err
	}
	paused := []store.SyncJobInfo{}
	for _, j := range jobs {
		if j.Paused {
			paused = append(paused, j)
		}
	}
	if len(paused) == 0 {
		fmt.Println("No paused sync jobs.")
		return nil
	}
	kinds := syncer.RecentFailureKinds(homeDir)
	for i, job := range paused {
		paused[i].FailureKind = kinds[syncer.FailureTarget{
			Source: job.CursorSource, ProjectKey: job.CursorProject, CursorID: job.CursorID, Messages: job.Messages,
		}]
		if job.RetryAt == store.SyncJobNeedsReview && paused[i].FailureKind == "" {
			paused[i].FailureKind = "outcome_unknown"
		}
	}
	printJSON(map[string]any{"paused": paused})
	return nil
}

func cmdImportLegacy(homeDir string, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("import-legacy", flag.ContinueOnError)
	recursive := fs.Bool("recursive", false, "Scan subdirectories for legacy .ai_memory/ folders")
	maxDepth := fs.Int("max-depth", 3, "Max directory depth when --recursive is set")
	dryRun := fs.Bool("dry-run", false, "Preview discovered .ai_memory/ folders without writing")
	noLLM := fs.Bool("no-llm", false, "Use deterministic bullet extraction instead of calling LLM consolidator")
	force := fs.Bool("force", false, "Re-import even if the .ai_memory/ content hash was already imported")
	if err := fs.Parse(args); err != nil {
		return err
	}
	target := "."
	if fs.NArg() > 0 {
		target = fs.Arg(0)
	}

	bundles, err := collector.DiscoverLegacyAIMemory(target, *recursive, *maxDepth)
	if err != nil {
		return err
	}
	if len(bundles) == 0 {
		fmt.Printf("No non-empty legacy .ai_memory/ folders found under %s\n", target)
		return nil
	}

	st, err := store.Open(homeDir, config.StateDBPath(homeDir))
	if err != nil {
		return err
	}
	defer st.Close()

	cons := llm.NewConsolidator(cfg, st)
	useLLM := !*noLLM && cons.ClientReady() == nil

	type reportItem struct {
		Project         string   `json:"project"`
		ProjectKey      string   `json:"project_key"`
		LegacyDir       string   `json:"legacy_dir"`
		Files           []string `json:"files"`
		Mode            string   `json:"mode"`
		AlreadyImported bool     `json:"already_imported,omitempty"`
		AddedFacts      int      `json:"added_facts"`
		NotesUpdated    bool     `json:"notes_updated"`
	}

	var items []reportItem
	ctx := context.Background()
	for _, b := range bundles {
		var fNames []string
		for _, f := range b.Files {
			fNames = append(fNames, f.Name)
		}
		item := reportItem{
			Project:    b.Project.Name,
			ProjectKey: b.Project.Key,
			LegacyDir:  b.LegacyDir,
			Files:      fNames,
		}
		contentHash := store.HashBytes([]byte(b.CombinedText))
		if !*force {
			if prev, err := st.GetFileHash(b.LegacyDir); err == nil && prev == contentHash {
				item.Mode = "skipped"
				item.AlreadyImported = true
				items = append(items, item)
				continue
			}
		}
		if useLLM {
			item.Mode = "llm"
			_, sum, err := cons.ConsolidateLegacy(ctx, b, *dryRun)
			if err != nil {
				return fmt.Errorf("distill legacy %s: %w", b.LegacyDir, err)
			}
			item.AddedFacts = sum.AddedFacts
			item.NotesUpdated = sum.ProjectMDUpdated
			if !*dryRun {
				_ = st.SetFileHash(b.LegacyDir, contentHash)
			}
		} else {
			item.Mode = "deterministic"
			extracted := collector.ExtractDeterministicLegacyFacts(b, 20)
			item.AddedFacts = len(extracted)
			if !*dryRun && len(extracted) > 0 {
				if err := st.UpsertProject(b.Project); err != nil {
					return err
				}
				for _, text := range extracted {
					_, _ = st.AddFact(store.Fact{
						Scope:      store.ScopeProject,
						ProjectKey: b.Project.Key,
						Category:   "decision",
						Content:    text,
						Tags:       "legacy-import",
						Source:     "legacy_ai_memory",
						Confidence: 0.75,
					})
				}
				if err := st.SyncMarkdownFromFacts(b.Project, cfg.Limits.GlobalProfileMaxLines, cfg.Limits.ProjectNotesMaxLines); err == nil {
					item.NotesUpdated = true
				}
				_ = st.SetFileHash(b.LegacyDir, contentHash)
			}
		}
		items = append(items, item)
	}

	printJSON(map[string]any{
		"dry_run":        *dryRun,
		"source_deleted": false,
		"note":           "Original .ai_memory/ directories are left untouched; remove them manually after verifying imported notes.",
		"imported":       items,
	})
	return nil
}

func cmdHook(homeDir string, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("hook", flag.ContinueOnError)
	host := fs.String("host", hook.HostClaude, "Host: claude|codex|antigravity|gemini|cursor|factory")
	event := fs.String("event", hook.EventSessionStart, "Event: session-start|prompt|tool-result|stop")
	cwdFlag := fs.String("cwd", "", "Fallback working directory")
	if err := fs.Parse(args); err != nil {
		fmt.Println("{}")
		return nil
	}
	cwd := *cwdFlag
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	ctx := context.Background()
	if *event == hook.EventPrompt && cfg.Recall.Mode == "decision" {
		buffered, flush := recall.BufferJevUsage(ctx, homeDir)
		defer flush()
		ctx = buffered
	}
	out, _ := hook.ExecuteContext(ctx, homeDir, cfg, *host, *event, cwd, os.Stdin)
	if len(out) == 0 {
		out = []byte("{}")
	}
	fmt.Println(string(out))
	return nil
}

func cmdHooks(homeDir string, cfg config.Config, args []string) error {
	if len(args) == 0 || args[0] == "status" {
		printJSON(hook.ApplyDisabledHosts(hook.StatusAll(), cfg.Hosts.Disabled))
		return nil
	}
	sub := args[0]
	fs := flag.NewFlagSet("hooks "+sub, flag.ContinueOnError)
	hostFlag := fs.String("host", "all", "Host: all|claude|codex|antigravity|gemini|cursor|factory")
	binFlag := fs.String("bin", "", "Path to pro-memory binary (defaults to current executable)")
	dryRun := fs.Bool("dry-run", false, "Preview changes without modifying host files")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}

	targets := []string{*hostFlag}
	if *hostFlag == "all" {
		targets = hook.AllHosts()
	}

	binPath := *binFlag
	if binPath == "" {
		if exe, err := os.Executable(); err == nil {
			binPath = filepath.Clean(exe)
		} else {
			binPath = "pro-memory"
		}
	}

	switch sub {
	case "install":
		for _, h := range targets {
			p, err := hook.Install(h, binPath, *dryRun)
			if err != nil {
				return fmt.Errorf("install hook for %s: %w", h, err)
			}
			fmt.Printf("[dry_run=%v] installed %s hooks -> %s\n", *dryRun, h, p)
			if cfg.IsHostDisabled(h) {
				fmt.Printf("Injection and recall remain off. To enable them, run pro-memory hooks enable --host %s\n", h)
			}
			if h == hook.HostCodex {
				fmt.Println("Codex: review new or modified pro-memory commands in /hooks before use. Installation does not grant trust.")
			}
		}
		return nil
	case "uninstall":
		for _, h := range targets {
			p, err := hook.Uninstall(h, *dryRun)
			if err != nil {
				return fmt.Errorf("uninstall hook for %s: %w", h, err)
			}
			fmt.Printf("[dry_run=%v] uninstalled %s hooks <- %s\n", *dryRun, h, p)
		}
		return nil
	case "disable", "enable":
		disable := sub == "disable"
		for _, h := range targets {
			if err := cfg.SetHostDisabled(h, disable); err != nil {
				return err
			}
		}
		if !*dryRun {
			if err := config.Save(homeDir, cfg); err != nil {
				return err
			}
		}
		printJSON(map[string]any{
			"action":         sub,
			"hosts":          targets,
			"disabled_hosts": cfg.Hosts.Disabled,
			"scope":          "hook injection and recall only; history sources are managed separately",
			"dry_run":        *dryRun,
		})
		return nil
	default:
		return fmt.Errorf("unknown hooks subcommand %q (expected status|install|uninstall|enable|disable)", sub)
	}
}

func cmdService(homeDir string, cfg config.Config, args []string) error {
	sub := "status"
	if len(args) > 0 {
		sub = args[0]
	}
	printState := func(stopped bool) {
		info, active := syncer.ActiveLockInfo(homeDir)
		out := map[string]any{
			"enabled":              cfg.Service.Enabled,
			"background_running":   active,
			"disabled_hosts":       cfg.Hosts.Disabled,
			"disabled_hosts_scope": "hook injection and recall only",
			"collector_mode":       cfg.Collector.Mode,
			"history_sources":      len(cfg.Collector.ActiveRoots()),
			"extraction_sources":   len(cfg.Collector.ExtractRoots()),
		}
		if active {
			out["background_state"] = info.State
			out["background_pid"] = info.PID
		}
		if stopped {
			out["stopped_background"] = true
		}
		printJSON(out)
	}
	switch sub {
	case "status":
		printState(false)
		return nil
	case "start":
		cfg.Service.Enabled = true
		if err := config.Save(homeDir, cfg); err != nil {
			return err
		}
		printState(false)
		return nil
	case "stop":
		cfg.Service.Enabled = false
		if err := config.Save(homeDir, cfg); err != nil {
			return err
		}
		stopped, err := syncer.StopBackground(homeDir, 1500*time.Millisecond)
		if err != nil {
			return err
		}
		printState(stopped)
		return nil
	default:
		return fmt.Errorf("unknown service subcommand %q (expected status|start|stop)", sub)
	}
}

func cmdStatus(homeDir string, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	projDir := fs.String("project", "", "Project directory (defaults to CWD)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cwd := *projDir
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	proj := project.Resolve(cwd)

	st, err := store.Open(homeDir, config.StateDBPath(homeDir))
	if err != nil {
		return err
	}
	defer st.Close()

	stats, err := st.StatsForConfig(proj.Key, cfg)
	if err != nil {
		return err
	}
	projNotesPath, mode := store.ResolveProjectNotesPath(homeDir, proj)
	printJSON(map[string]any{
		"home_dir":        homeDir,
		"current_project": proj,
		"storage_mode":    mode,
		"global_profile":  store.GlobalProfilePath(homeDir),
		"project_notes":   projNotesPath,
		"stats":           stats,
	})
	return nil
}

func cmdDoctor(homeDir string, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	rep := doctor.Run(homeDir, cfg)
	printJSON(rep)
	return nil
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}
