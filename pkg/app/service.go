// Package app is the thin facade the desktop GUI (module github.com/Zker67/pro-memory/gui) uses to
// reach pro-memory's local engine. Every operation delegates to the same internal packages the CLI
// runs (internal/ops, store, tidy, hook, doctor, config), so the GUI and the CLI share one source of
// truth. It adds no third-party dependency to the root module.
package app

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/doctor"
	"github.com/Zker67/pro-memory/internal/hook"
	"github.com/Zker67/pro-memory/internal/ops"
	"github.com/Zker67/pro-memory/internal/recall"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/syncer"
	"github.com/Zker67/pro-memory/internal/tidy"
)

// Aliases of the engine's types, so the GUI module can name them without importing internal/.
type (
	Config            = config.Config
	Fact              = store.Fact
	ProjectRecord     = store.ProjectRecord
	Stats             = store.Stats
	ExactSearchResult = store.ExactSearchResult
	ExactHit          = store.ExactHit
	SnapshotInfo      = store.SnapshotInfo
	PruneAction       = store.PruneAction
	RepoSyncResult    = store.RepoSyncResult
	RecallResult      = recall.Result
	CandidateTrace    = recall.CandidateTrace
	TidyReport        = tidy.Report
	TidyProposal      = tidy.Proposal
	TidyMerge         = tidy.MergeProposal
	TidyRetire        = tidy.RetireProposal
	TidyApplyResult   = tidy.ApplyResult
	FactRef           = tidy.FactRef
	DoctorReport      = doctor.Report
	DoctorCheck       = doctor.Check
	HostStatus        = hook.HostStatus
	HookPreview       = hook.Preview
	SyncLogEntry      = syncer.SyncLogEntry
	ScanRequest       = ops.ScanRequest
	ScanReport        = ops.ScanReport
	ScanItem          = ops.ScanItem
	BootstrapReport   = ops.BootstrapReport
)

// GlobalKey selects the global profile wherever a project key is expected.
const GlobalKey = store.ScopeGlobal

// Fact statuses and categories.
const (
	StatusActive     = store.StatusActive
	StatusSuperseded = store.StatusSuperseded
	StatusDeleted    = store.StatusDeleted
	CategoryPlanned  = store.CategoryPlanned
)

// Categories are the fact categories the engine writes, in display order.
var Categories = []string{"decision", "pitfall", "workflow", "preference", "planned", "fact"}

// Options configures Open. Zero values use the user's real directories.
type Options struct {
	// Home is the pro-memory home (default: $PRO_MEMORY_HOME or ~/.pro-memory).
	Home string
	// HooksHome is the directory holding the agent hosts' config folders (default: the user's home).
	HooksHome string
	// CLIPath is the pro-memory CLI the GUI runs for sync and writes into host hooks
	// (default: next to this executable, then on PATH).
	CLIPath string
}

// Service is one open pro-memory home. Its methods are safe for concurrent use.
type Service struct {
	home      string
	hooksHome string
	cliPath   string

	mu  sync.Mutex
	cfg config.Config
	st  *store.Store

	// cfgWrite serializes the load-validate-save of config.json (SetConfigs).
	cfgWrite sync.Mutex
}

// Open opens the pro-memory home and its state database (creating them when missing).
func Open(opts Options) (*Service, error) {
	home := opts.Home
	if home == "" {
		h, err := config.HomeDir()
		if err != nil {
			return nil, err
		}
		home = h
	}
	hooksHome := opts.HooksHome
	if hooksHome == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		hooksHome = h
	}
	cfg, err := config.Load(home)
	if err != nil {
		return nil, err
	}
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		return nil, err
	}
	return &Service{home: home, hooksHome: hooksHome, cliPath: opts.CLIPath, cfg: cfg, st: st}, nil
}

// Close closes the state database.
func (s *Service) Close() error { return s.st.Close() }

// Home is the pro-memory home directory.
func (s *Service) Home() string { return s.home }

// Config returns the configuration as last loaded or saved.
func (s *Service) Config() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// ReloadConfig reads config.json again (the CLI may have changed it).
func (s *Service) ReloadConfig() (Config, error) {
	cfg, err := config.Load(s.home)
	if err != nil {
		return s.Config(), err
	}
	s.mu.Lock()
	s.cfg = cfg
	s.mu.Unlock()
	return cfg, nil
}

// Fingerprint changes whenever the CLI, a hook or a background sync wrote memory: it reads the
// database's data_version (which moves on every commit by another process, even one that reuses WAL
// frames without changing the file) and stats the state database, its WAL, the sync log, the config and
// the global profile. Poll it to refresh views, off the main thread: the query waits for the store's one
// connection.
func (s *Service) Fingerprint() string {
	var b strings.Builder
	if v, err := s.st.DataVersion(); err == nil {
		fmt.Fprintf(&b, "v%d;", v)
	}
	db := config.StateDBPath(s.home)
	for _, p := range []string{db, db + "-wal", filepath.Join(s.home, "sync.log"), config.ConfigPath(s.home), store.GlobalProfilePath(s.home)} {
		if fi, err := os.Stat(p); err == nil {
			fmt.Fprintf(&b, "%d:%d;", fi.ModTime().UnixNano(), fi.Size())
		} else {
			b.WriteString("-;")
		}
	}
	return b.String()
}

// FileStamp is the modification time and size of path, "" when it does not exist.
func FileStamp(path string) string {
	fi, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d:%d", fi.ModTime().UnixNano(), fi.Size())
}

// ErrNoCLI reports that the pro-memory command-line program could not be found.
var ErrNoCLI = errors.New("pro-memory CLI not found next to this program or on PATH")

// CLIPath locates the pro-memory CLI the GUI runs and writes into host hooks.
func (s *Service) CLIPath() (string, error) {
	if s.cliPath != "" {
		return s.cliPath, nil
	}
	name := "pro-memory"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if exe, err := os.Executable(); err == nil {
		sibling := filepath.Join(filepath.Dir(exe), name)
		if fi, err := os.Stat(sibling); err == nil && !fi.IsDir() {
			return sibling, nil
		}
	}
	if p, err := exec.LookPath("pro-memory"); err == nil {
		if abs, err := filepath.Abs(p); err == nil {
			return abs, nil
		}
		return p, nil
	}
	return "", ErrNoCLI
}

func (s *Service) store() *store.Store { return s.st }
