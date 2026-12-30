package app

import (
	"context"
	"errors"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/native"
	"github.com/Zker67/pro-memory/internal/store"
)

type SourceSpec = config.SourceSpec

func Sources() []SourceSpec { return config.Sources() }

func SourceBase(key string) string          { return config.SourceBase(key) }
func SourceGrantID(host, dir string) string { return config.SourceGrantID(host, dir) }
func SupportsExtraRoots(host string) bool   { return config.SupportsExtraRoots(host) }
func ExtraRootsValue(dirs []string) string  { return config.ExtraRootsValue(dirs) }

const MaxExtraRoots = config.MaxExtraRoots

type SourceStatus struct {
	Host, State                             string
	CheckedAt, AddedAt, Pending, Unassigned int64
	Files, Errors                           int
}

func (s *Service) sourceStatus(status *SyncStatus) error {
	cfg, err := config.Load(s.home)
	if err != nil {
		return err
	}
	roots := cfg.Collector.ActiveRoots()
	if !cfg.Service.Enabled {
		roots = nil
	}
	counts, err := s.st.SourceCounts(roots, cfg.FolderRules...)
	if err != nil {
		return err
	}
	s.mu.Lock()
	scanning := s.scanRoots
	s.mu.Unlock()
	status.SourceDirectories = make(map[string]SourceStatus, len(roots))
	for _, id := range config.SourceIDs() {
		entry := SourceStatus{Host: id}
		keys := config.GrantKeys(roots, id)
		switch {
		case !cfg.Service.Enabled || cfg.Collector.Mode == "off":
			entry.State = "off"
		case len(keys) == 0:
			entry.State = "unauthorized"
		default:
			for _, key := range keys {
				part, err := s.directoryStatus(key, roots[key], scanning[key], counts[key])
				if err != nil {
					return err
				}
				if !cfg.Collector.ExtractEnabled(id) {
					part.Pending = 0
				}
				status.SourceDirectories[key] = part
				entry.addDirectory(part)
			}
			status.PendingCaptures += entry.Pending
		}
		status.Sources = append(status.Sources, entry)
	}
	return nil
}

func (s *Service) directoryStatus(key, root, scanning string, counts store.SourceCounts) (SourceStatus, error) {
	h, err := native.ReadSourceHealth(s.st, key, root)
	if err != nil {
		return SourceStatus{}, err
	}
	entry := SourceStatus{Host: SourceBase(key), CheckedAt: h.CheckedAt, AddedAt: h.AddedAt, Files: h.Files, Errors: h.Errors, Pending: counts.Pending, Unassigned: counts.Unassigned}
	switch {
	case scanning == root:
		entry.State = "scanning"
	case h.CheckedAt == 0:
		entry.State = "waiting"
	case h.Unavailable:
		entry.State = "unavailable"
	case h.Errors > 0:
		entry.State = "partial"
	case h.Files == 0:
		entry.State = "empty"
	case h.AddedAt == 0:
		found, err := s.st.HasSourceHistory(key, root)
		if err != nil {
			return SourceStatus{}, err
		}
		entry.State = "empty"
		if found {
			entry.State = "ok"
		}
	default:
		entry.State = "ok"
	}
	return entry, nil
}

// A healthy directory must not hide an unavailable sibling. The client row
// aggregates counts while the settings editor shows each saved directory.
func (e *SourceStatus) addDirectory(p SourceStatus) {
	e.CheckedAt, e.AddedAt = max(e.CheckedAt, p.CheckedAt), max(e.AddedAt, p.AddedAt)
	e.Files += p.Files
	e.Errors += p.Errors
	e.Pending += p.Pending
	e.Unassigned += p.Unassigned
	switch {
	case e.State == "" || e.State == p.State:
		e.State = p.State
	case e.State == "scanning" || p.State == "scanning":
		e.State = "scanning"
	case e.State == "partial" || p.State == "partial" || e.State == "unavailable" || p.State == "unavailable":
		e.State = "partial"
	case e.State == "waiting" || p.State == "waiting":
		e.State = "waiting"
	default:
		e.State = "ok"
	}
}

// The published map is immutable. A replacement grant never inherits the
// scanning label of its previous directory. Fingerprint also changes before
// the first insert and after an empty or cancelled sweep.
func (s *Service) markScanning(roots map[string]string) {
	s.mu.Lock()
	s.scanRoots = roots
	s.scanEpoch++
	s.mu.Unlock()
}

var (
	ErrScanBusy  = errors.New("正在核对会话，请稍后重试")
	errScanGrant = errors.New("会话来源未启用或授权已变化")
)

type SourceProgress struct {
	Host         string
	Index, Total int
}

type RefreshResult struct {
	Sources, Added int
	Failed         []string
}

// RefreshSources checks the selected source, or every active grant when
// host is empty. It never launches sync or a model. A failure to parse one
// source does not hide other results. Authorization is rechecked in the
// scanner and before reporting results to the caller.
func (s *Service) RefreshSources(ctx context.Context, host string, progress func(SourceProgress)) (RefreshResult, error) {
	var out RefreshResult
	if err := ctx.Err(); err != nil {
		return out, err
	}
	select {
	case s.scanGate <- struct{}{}:
		defer func() { <-s.scanGate }()
	default:
		return out, ErrScanBusy
	}
	cfg, err := config.Load(s.home)
	if err != nil {
		return out, errScanGrant
	}
	roots := cfg.Collector.ActiveRoots()
	keys := config.GrantKeys(roots, host)
	if !cfg.Service.Enabled || len(keys) == 0 {
		return out, errScanGrant
	}
	st, err := store.Open(s.home, config.StateDBPath(s.home))
	if err != nil {
		return out, errors.New("无法打开会话索引")
	}
	defer st.Close()
	defer s.markScanning(nil)
	for _, id := range keys {
		root := roots[id]
		if err := ctx.Err(); err != nil {
			return out, err
		}
		if !native.Granted(s.home, cfg, id, root) {
			return RefreshResult{}, errScanGrant
		}
		s.markScanning(map[string]string{id: root})
		if progress != nil {
			progress(SourceProgress{Host: SourceBase(id), Index: out.Sources + 1, Total: len(keys)})
		}
		r, err := native.ScanSource(ctx, st, cfg, id)
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		if !native.Granted(s.home, cfg, id, root) {
			return RefreshResult{}, errScanGrant
		}
		out.Sources++
		out.Added += r.Added
		if err != nil || r.Errors > 0 {
			out.Failed = append(out.Failed, SourceBase(id))
		}
	}
	// A grant already visited can be revoked while a later source is
	// being read. Do not publish counts from that earlier scope.
	live, err := historyRoots(s.home)
	if err != nil {
		return RefreshResult{}, errScanGrant
	}
	for _, id := range keys {
		if live[id] != roots[id] {
			return RefreshResult{}, errScanGrant
		}
	}
	s.indexRefresh.request(s.refreshHistoryIndex)
	return out, nil
}

func (s *Service) RescanSource(ctx context.Context, host string) error {
	if host == "" {
		return errScanGrant
	}
	r, err := s.RefreshSources(ctx, host, nil)
	if err != nil {
		return err
	}
	if len(r.Failed) > 0 {
		return errors.New("部分会话无法读取，请检查来源目录和文件格式")
	}
	return nil
}
