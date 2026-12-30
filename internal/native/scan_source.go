package native

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Zker67/pro-memory/internal/config"
)

// A client home can contain credentials, hooks and other unrelated data.
// When the home itself was selected, descend only into transcript stores.
func directories(host, root string) []string {
	switch config.SourceBase(host) + ":" + strings.ToLower(filepath.Base(root)) {
	case "codex:.codex":
		return []string{filepath.Join(root, "sessions"), filepath.Join(root, "archived_sessions")}
	case "claude:.claude", "workbuddy:.workbuddy", "codebuddy:.codebuddy", "qoder:.qoder":
		return []string{filepath.Join(root, "projects")}
	case "gemini:.gemini":
		return []string{filepath.Join(root, "tmp")}
	case "antigravity:.gemini":
		return []string{filepath.Join(root, "antigravity", "brain"), filepath.Join(root, "antigravity-ide", "brain"), filepath.Join(root, "antigravity-cli", "brain")}
	case "cursor_ide:user", "cursor:user":
		return []string{filepath.Join(root, "globalStorage"), filepath.Join(root, "workspaceStorage")}
	case "grok_bot:grok bot":
		return []string{filepath.Join(root, "sand-client-persistence")}
	case "antigravity:antigravity", "antigravity:antigravity-cli", "antigravity:antigravity-ide":
		return []string{filepath.Join(root, "brain")}
	case "factory:.factory", "kimi:.kimi-code", "deepseek_harness:.dsh", "grok:.grok":
		return []string{filepath.Join(root, "sessions")}
	case "pi:.pi", "omp:.omp":
		return []string{filepath.Join(root, "agent", "sessions")}
	case "kiro:.kiro":
		return []string{filepath.Join(root, "sessions")}
	case "finch:.finch":
		return []string{filepath.Join(root, "pi", "sessions")}
	case "zcode:.zcode":
		return []string{filepath.Join(root, "cli", "db")}
	case "devin:.devin":
		return []string{filepath.Join(root, "cli")}
	case "openclaw:.openclaw":
		return []string{filepath.Join(root, "agents")}
	case "craft:.craft-agent":
		return []string{filepath.Join(root, "workspaces")}
	case "trae_cn:.trae-cn":
		return []string{filepath.Join(root, "memodock")}
	case "grok_bot:.grokbot":
		return []string{filepath.Join(root, "exports")}
	}
	return []string{root}
}

func WatchRoots(cfg config.Config) []string {
	if !cfg.Service.Enabled {
		return nil
	}
	var out []string
	for host, root := range cfg.Collector.ActiveRoots() {
		out = append(out, directories(host, root)...)
		if host == "zcode" && strings.EqualFold(filepath.Base(root), ".zcode") {
			out = append(out, filepath.Join(root, "v2"))
		}
	}
	sort.Strings(out)
	return out
}

func (s *scanner) source(host, root string, paths []string) error {
	before := s.report
	s.legacyCheck = 0
	if config.SourceBase(host) == "antigravity" {
		s.ag = antigravityIndex{}
	}
	if host == "kiro" {
		restore := s.beginKiroBatch(root)
		defer restore()
	}
	var unavailable bool
	if paths != nil && metadataChanged(host, root, paths) {
		// One sidecar can affect many transcripts. Reconcile just this
		// source once per batch, reusing unchanged file checkpoints.
		paths = nil
	}
	s.metadata = scanMetadata{pending: make(metadataSet)}
	s.upgrade = primaryUpgrade{}
	if paths != nil {
		if err := s.notifications(host, root, paths); err != nil || before.Files == s.report.Files {
			return err
		}
	} else {
		if !Granted(s.st.HomeDir(), s.cfg, host, root) {
			return errGrant
		}
		if err := s.preparePrimaryUpgrade(host, root); err != nil {
			return err
		}
		if err := s.beginMetadata(host, root); err != nil {
			return err
		}
		var err error
		unavailable, err = s.sweep(host, root)
		if err != nil {
			return err
		}
	}
	if err := s.ctx.Err(); err != nil {
		return err
	}
	if !Granted(s.st.HomeDir(), s.cfg, host, root) {
		return errGrant
	}
	if config.SourceBase(host) == "antigravity" && s.ag.err != nil {
		// A single optional project index serves every log in this root.
		// Preserve readable transcripts and report one source-wide warning.
		s.report.Errors++
	}
	if err := s.finishMetadata(host, root, !unavailable); err != nil {
		return err
	}
	if !unavailable && before.Errors == s.report.Errors {
		if err := s.finishPrimaryUpgrade(host, root); err != nil {
			return err
		}
	}
	return s.saveSourceHealth(host, root, before, paths == nil, unavailable)
}

var metadataNames = map[string]string{
	"cursor": "workspace.json", "openclaw": "sessions.json", "kilocode": "history_item.json",
	"kimi": "session_index.jsonl", "grok": "summary.json", "doubao": "assignment.md",
}

// Markers need not sit beside their transcript. The scanner checks them
// again on every sweep, so a missing or coalesced notification is harmless.
func metadataChanged(host, root string, paths []string) bool {
	marker := metadataNames[parserHost(host)]
	for _, path := range paths {
		name := strings.ToLower(filepath.Base(path))
		matches := false
		switch config.SourceBase(host) {
		case "codex":
			matches = codexHome(root) && canonical(filepath.Dir(path)) == canonical(root) &&
				(name == codexIndex || name == codexDB || name == codexDB+"-wal")
		case "kimi":
			matches = name == "state.json" || name == marker
		case "zcode":
			matches = zcodeTaskEvent(root, path)
		case "antigravity":
			if antigravityIndexChange(root, path) {
				return true
			}
			continue
		case "opencode":
			rel, err := filepath.Rel(root, path)
			if err != nil || !filepath.IsLocal(rel) {
				continue
			}
			part := strings.TrimPrefix(strings.ToLower(filepath.ToSlash(rel))+"/", "storage/")
			if strings.HasPrefix(part, "message/") || strings.HasPrefix(part, "part/") {
				return true
			}
			continue
		case "grok":
			matches = name == ".cwd" || name == marker
		case "gemini":
			matches = name == ".project_root" || name == "projects.json"
		default:
			if marker == "" {
				return false
			}
			matches = name == marker
		}
		if matches && within(root, path) {
			return true
		}
	}
	return false
}

func (s *scanner) notifications(host, root string, paths []string) error {
	if host == "kiro" {
		return s.kiroNotifications(root, paths)
	}
	dirs := directories(host, root)
	checked := false
	for _, path := range paths {
		if err := s.ctx.Err(); err != nil {
			return err
		}
		if strings.HasSuffix(strings.ToLower(path), "-wal") && sqliteFile(path[:len(path)-4]) {
			path = path[:len(path)-4]
		}
		for _, dir := range dirs {
			if within(dir, path) && sourceDirectory(host, root, filepath.Dir(path)) {
				// A change in one client shouldn't cause a config read per
				// unrelated active host. Scope paths before touching disk.
				if !checked {
					if !Granted(s.st.HomeDir(), s.cfg, host, root) {
						return errGrant
					}
					checked = true
				}
				if err := s.file(host, root, filepath.Clean(path), true); err != nil {
					return err
				}
				break
			}
		}
	}
	return nil
}

func (s *scanner) sweep(host, root string) (bool, error) {
	found, failed := false, false
	dirs := directories(host, root)
	for _, dir := range dirs {
		if err := s.ctx.Err(); err != nil {
			return false, err
		}
		info, err := os.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) && len(dirs) > 1 {
			continue
		}
		if err != nil || !info.IsDir() || !realPath(dir) {
			failed = true
			continue
		}
		readable := true
		err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if e := s.ctx.Err(); e != nil {
				return e
			}
			if err != nil {
				if path == dir {
					readable = false
				}
				failed = true
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			if d.IsDir() {
				if !sourceDirectory(host, root, path) {
					return filepath.SkipDir
				}
				return nil
			}
			return s.file(host, root, path, false)
		})
		if err != nil {
			return false, err
		}
		found = found || readable
	}
	if failed || !found {
		s.report.Errors++
	}
	return !found, s.st.NativeFault(s.ctx, key(host, canonical(root), "root"), failed || !found)
}
