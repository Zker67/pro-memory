package native

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/redact"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/syncer"
)

var errGrant = errors.New("native source authorization changed")
var errChanged = errors.New("native file replaced during scan")

func key(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}
func canonical(path string) string {
	return config.SourceRootIdentity(path)
}
func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}
func realPath(path string) bool {
	actual, err := filepath.EvalSymlinks(path)
	return err == nil && canonical(actual) == canonical(path)
}

// Read grants again at the point of use. A missing or unreadable config
// revokes access even if a background worker still has its previous copy.
func Granted(home string, cfg config.Config, host, root string) bool {
	live, err := config.Load(home)
	return err == nil && live.Service.Enabled && live.Collector.ActiveRoots()[host] == root &&
		slices.Equal(live.FolderRules, cfg.FolderRules) &&
		live.Collector.ExtractEnabled(host) == cfg.Collector.ExtractEnabled(host) &&
		live.Collector.Since[host] == cfg.Collector.Since[host] && live.Collector.History == cfg.Collector.History &&
		live.Collector.SkipSubagents == cfg.Collector.SkipSubagents && live.Collector.MaxMessageAgeDays == cfg.Collector.MaxMessageAgeDays
}

type scanner struct {
	ctx                  context.Context
	st                   *store.Store
	cfg                  config.Config
	report               Report
	cutover, latest, now int64
	legacyCheck          int64
	seen                 map[string]bool
	volumes              primaryVolumes
	stamps               map[string]string
	cursorProjects       map[string]string
	ag                   antigravityIndex
	metadata             scanMetadata
	upgrade              primaryUpgrade
	resumeAfter          time.Time
}

// Back off when SQLite checkpoints or disk pressure slow down writes.
// Carry the delay across file boundaries, but never delay the last result.
func (s *scanner) waitForWriter() error {
	if delay := time.Until(s.resumeAfter); delay > 0 {
		select {
		case <-s.ctx.Done():
			return s.ctx.Err()
		case <-time.After(delay):
		}
	}
	return s.ctx.Err()
}

// Busy/locked are transient local database errors, not bad transcripts.
// Retry outside the transaction, preserving committed checkpoints and allowing
// the foreground prompt writer to finish. Never block a Hook on this backoff.
func databaseBusy(err error) bool {
	var coded interface{ Code() int }
	return errors.As(err, &coded) && (coded.Code()&255 == 5 || coded.Code()&255 == 6)
}

// Scan reconciles all active sources when paths is nil. Watcher events
// can only select files below those same authorized roots.
func Scan(ctx context.Context, st *store.Store, cfg config.Config, paths []string) (Report, error) {
	return scan(ctx, st, cfg, paths, "")
}

// ScanSource reconciles just one authorized source without advancing the
// global sweep marker or revisiting the legacy queue for unrelated hosts.
func ScanSource(ctx context.Context, st *store.Store, cfg config.Config, host string) (Report, error) {
	if !cfg.Service.Enabled || cfg.Collector.ActiveRoots()[host] == "" {
		return Report{}, errGrant
	}
	return scan(ctx, st, cfg, nil, host)
}

func scan(ctx context.Context, st *store.Store, cfg config.Config, paths []string, only string) (result Report, scanErr error) {
	if !cfg.Service.Enabled || len(cfg.Collector.ActiveRoots()) == 0 {
		return Report{}, nil
	}
	restore, err := st.BeginNativeScan(ctx)
	if err != nil {
		return Report{}, err
	}
	defer func() {
		if err := restore(); err != nil && scanErr == nil {
			scanErr = err
		}
	}()
	var added int
	for n := 0; ; n++ {
		report, err := scanOnce(ctx, st, cfg, paths, only)
		report.Added += added
		if !databaseBusy(err) || n >= 3 {
			return report, err
		}
		added = report.Added
		select {
		case <-ctx.Done():
			return report, ctx.Err()
		case <-time.After((50 * time.Millisecond) << n):
		}
	}
}

func scanOnce(ctx context.Context, st *store.Store, cfg config.Config, paths []string, only string) (Report, error) {
	roots := cfg.Collector.ActiveRoots()
	if !cfg.Service.Enabled || len(roots) == 0 {
		return Report{}, nil
	}
	s := scanner{ctx: ctx, st: st, cfg: cfg, now: time.Now().Unix(), seen: make(map[string]bool), volumes: make(primaryVolumes)}
	cutover, err := st.GetWatermark("native_cutover")
	if err != nil {
		return s.report, err
	}
	if paths == nil && only == "" {
		s.stamps, err = st.NativeStamps(ctx)
		if err != nil {
			return s.report, err
		}
	}
	if cutover != "" {
		s.cutover, err = strconv.ParseInt(cutover, 10, 64)
		if err != nil {
			return s.report, errors.New("invalid native migration boundary")
		}
	}
	defer func() {
		if s.latest > 0 {
			old, ok := syncer.LastActivityTime(st.HomeDir())
			if !ok || old.Unix() < s.latest {
				_ = syncer.TouchActivityAt(st.HomeDir(), time.Unix(s.latest, 0))
			}
		}
	}()
	for _, host := range config.GrantKeys(roots, only) {
		if only != "" && host != only {
			continue
		}
		root := roots[host]
		if err := s.source(host, root, paths); err != nil {
			return s.report, err
		}
	}
	if err := ctx.Err(); err != nil {
		return s.report, err
	}
	if paths == nil && only == "" {
		if err := st.LinkLegacy(ctx); err != nil {
			return s.report, err
		}
		if err := st.SetWatermark("native_scan", strconv.FormatInt(time.Now().Unix(), 10)); err != nil {
			return s.report, err
		}
	}
	return s.report, nil
}

func (s *scanner) file(host, root, path string, forced bool) error {
	if host == "factory" && droidSettingsPath(path) {
		return s.refreshDroidSettings(root, path, forced)
	}
	if !matchesFile(host, path) {
		return nil
	}
	k := key(host, canonical(root), canonical(path))
	if s.seen[k] {
		return nil
	}
	s.seen[k] = true
	s.report.Files++
	// Bounded catch-up also handles a simultaneous foreground scan. Sustained
	// writers leave later bytes for the next coalesced notification or sweep.
	for attempt := 0; attempt < 3; attempt++ {
		more, err := s.read(host, root, path, k, forced || attempt > 0)
		if errors.Is(err, store.ErrNativeConflict) || errors.Is(err, errChanged) {
			continue
		}
		if errors.Is(err, errGrant) || s.ctx.Err() != nil || databaseBusy(err) {
			return err
		}
		if err != nil {
			if forced && errors.Is(err, os.ErrNotExist) {
				s.report.Files--
				return nil
			}
			s.report.Errors++
			return s.st.NativeFault(s.ctx, k, true)
		}
		if !more {
			return nil
		}
	}
	s.report.Errors++
	return s.st.NativeFault(s.ctx, k, true)
}

func nativeMessageUID(host, canonicalRoot string, r Record) string {
	return config.NativeMessageUID(host, canonicalRoot, r.Session, r.Branch, r.ID, r.Role)
}

func (s *scanner) message(host, root string, r Record) store.NativeMessage {
	c := s.cfg.Collector
	status := "pending"
	since := c.Since[host]
	if !c.History && since == 0 {
		since = s.now
	}
	switch {
	case r.CWD == "" || !filepath.IsAbs(r.CWD) || strings.HasPrefix(filepath.ToSlash(r.CWD), "//") || project.IsEphemeralPath(r.CWD):
		status = "unassigned"
	case !c.ExtractEnabled(host) || r.HistoryOnly || r.Timestamp <= s.cutover || r.Timestamp < since || r.Timestamp > s.now+300 ||
		c.MaxMessageAgeDays > 0 && s.now-r.Timestamp > int64(c.MaxMessageAgeDays)*86400 ||
		r.Subagent && c.SkipSubagents || inheritedTurn(host, r):
		status = "history"
	}
	for i := range r.ModifiedFiles {
		r.ModifiedFiles[i] = redact.Sanitize(r.ModifiedFiles[i])
	}
	return store.NativeMessage{
		UID: nativeMessageUID(host, canonical(root), r), Host: host, Root: root, Session: r.Session,
		MessageID: r.ID, Parent: r.Parent, Branch: r.Branch, Owner: r.OwnerSession, TS: r.Timestamp,
		Role: r.Role, Body: strings.TrimSpace(r.Text), CWD: redact.Sanitize(r.CWD),
		Subagent: r.Subagent, Files: r.ModifiedFiles, Status: status,
	}
}

// A verified Droid fork prefix or an ACP copy can be the only remaining
// source. The queue checks for its authorized original before claiming it.
func inheritedTurn(host string, r Record) bool {
	if r.OwnerSession == "" || r.OwnerSession == r.Session {
		return false
	}
	if !r.Subagent && (host == "factory" || host == "codex" && strings.HasPrefix(r.OwnerSession, "alma:")) {
		return false
	}
	return true
}
