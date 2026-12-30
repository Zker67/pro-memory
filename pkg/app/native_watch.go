package app

import (
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/llm"
	"github.com/Zker67/pro-memory/internal/native"
	"github.com/Zker67/pro-memory/internal/nativewatch"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/syncer"
)

// StartNativeWatch is owned by the desktop process, not individual windows.
// Closing the workbench to the tray leaves it active. Call stop before Close.
func (s *Service) StartNativeWatch() func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := s.watchNative(ctx); err != nil && !errors.Is(err, syncer.ErrAlreadyRunning) {
			log.Print("native watch: could not initialize local watcher")
		}
	}()
	return func() { cancel(); <-done }
}

func (s *Service) watchNative(ctx context.Context) error {
	guard, err := syncer.AcquireLock(filepath.Join(s.home, "native-watch"))
	if err != nil {
		return err
	}
	defer guard.Release()
	// Long scans must not occupy the GUI's only database connection.
	st, err := store.Open(s.home, config.StateDBPath(s.home))
	if err != nil {
		return err
	}
	defer st.Close()
	path := config.ConfigPath(s.home)
	var generation string
	var stop func()
	defer func() {
		if stop != nil {
			stop()
		}
	}()
	poll := time.NewTicker(time.Second)
	defer poll.Stop()
	pulse := time.NewTicker(time.Minute)
	defer pulse.Stop()
	for ctx.Err() == nil {
		stamp := "config:" + FileStamp(path)
		if stamp != generation {
			if stop != nil {
				stop()
				stop = nil
			}
			generation = stamp
			cfg, err := config.Load(s.home)
			if err != nil {
				generation = ""
			} else if cfg.Service.Enabled && len(cfg.Collector.ActiveRoots()) != 0 {
				stop = s.runNativeSources(ctx, st, cfg, stamp)
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-pulse.C:
			if err := guard.Touch(); err != nil {
				return err
			}
		case <-poll.C:
		}
	}
	return nil
}

// A change to the persisted grants invalidates the whole watch generation.
// Do not retain a new directory's notifications after its grant is withdrawn.
func (s *Service) runNativeSources(parent context.Context, st *store.Store, cfg config.Config, stamp string) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	current := func() bool { return ctx.Err() == nil && "config:"+FileStamp(config.ConfigPath(s.home)) == stamp }
	go func() {
		defer close(done)
		workReady := make(chan struct{}, 1)
		stopped := make(chan struct{})
		// A large catch-up can span multiple retry ticks. Let it finish
		// updating the activity timestamp before starting an idle waiter.
		var scanning atomic.Bool
		scanning.Store(true)
		go func() {
			defer close(stopped)
			nativewatch.RunScoped(ctx, native.WatchRoots(cfg), func(ctx context.Context, paths []string) error {
				if !current() {
					return nil
				}
				scanning.Store(true)
				report, err := s.scanWatchBatch(ctx, st, cfg, paths)
				scanning.Store(false)
				if !current() {
					return nil
				}
				// Edits and withdrawals may change the index without adding a turn.
				s.indexRefresh.request(s.refreshHistoryIndex)
				if paths == nil || report.Added > 0 {
					select {
					case workReady <- struct{}{}:
					default:
					}
				}
				return err
			}, native.WatchDirectoryFilter(cfg))
		}()
		// Re-check jobs skipped during cooldown, contention or an interrupted
		// batch even when no further filesystem events arrive.
		retry := time.NewTicker(30 * time.Second)
		defer retry.Stop()
		for {
			select {
			case <-ctx.Done():
				<-stopped
				return
			case <-retry.C:
				if scanning.Load() {
					continue
				}
			case <-workReady:
			}
			if !current() || !cfg.Sync.AutoTrigger {
				continue
			}
			cmd := s.claimPending(st, cfg)
			if cmd == nil || !current() {
				continue
			}
			if err := cmd.Start(); err != nil {
				log.Print("native watch: could not launch background sync")
				continue
			}
			go func() { _ = cmd.Wait() }()
		}
	}()
	return func() {
		cancel()
		<-done
		s.indexRefresh.stop(false)
	}
}

// Notifications that arrive during a manual refresh must not be discarded:
// a file may have changed after its turn in the sweep. Wait for the same
// gate, then reconcile the original paths using their latest checkpoints.
func (s *Service) scanWatchBatch(ctx context.Context, st *store.Store, cfg config.Config, paths []string) (native.Report, error) {
	select {
	case <-ctx.Done():
		return native.Report{}, ctx.Err()
	case s.scanGate <- struct{}{}:
		defer func() { <-s.scanGate }()
	}
	if paths == nil {
		s.markScanning(cfg.Collector.ActiveRoots())
		defer s.markScanning(nil)
	}
	return native.Scan(ctx, st, cfg, paths)
}

func (s *Service) claimPending(st *store.Store, cfg config.Config) *exec.Cmd {
	if syncer.IsLocked(s.home) {
		return nil
	}
	roots := cfg.Collector.ExtractRoots()
	if !cfg.Service.Enabled || len(roots) == 0 {
		return nil
	}
	count, err := st.NativePendingFor(roots, cfg.FolderRules...)
	if err != nil {
		return nil
	}
	now := time.Now().Unix()
	next, err := st.NextSyncJob("auto")
	if err != nil || (count < int64(cfg.Sync.MinNewMessages) && (next < 0 || next > now)) {
		return nil
	}
	if llm.NewClient(s.home, cfg).Ready() != nil {
		return nil
	}
	bin, err := s.CLIPath()
	if err != nil {
		return nil
	}
	ok, err := st.TryClaimSpawnWindow("last_spawn_at", now, 10)
	if err != nil || !ok {
		return nil
	}
	// The watcher has already scanned these files. Only consume durable work.
	cmd := exec.Command(bin, "sync", "--background", "--wait-idle", "--no-scan")
	cmd.Env = append(os.Environ(), config.EnvHome+"="+s.home)
	hideWindow(cmd)
	return cmd
}
