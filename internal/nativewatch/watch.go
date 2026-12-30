// Package nativewatch feeds file changes and catch-up scans to one reader.
// Directory notifications are hints. Only the reader owns durable progress.
package nativewatch

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/fsnotify/fsnotify"
)

type Scan func(ctx context.Context, paths []string) error

// Keep draining the OS queue even while Add waits for the Windows event
// reader or a new directory tree is being registered. Overflow is recoverable
// because reconcile reads the source of truth again.
func notifications(w *fsnotify.Watcher) (<-chan fsnotify.Event, <-chan struct{}) {
	events := make(chan fsnotify.Event, 256)
	lost := make(chan struct{}, 1)
	go func() {
		defer close(events)
		for {
			select {
			case e, ok := <-w.Events:
				if !ok {
					return
				}
				select {
				case events <- e:
					continue
				default:
				}
			case _, ok := <-w.Errors:
				if !ok {
					return
				}
			}
			select {
			case lost <- struct{}{}:
			default:
			}
		}
	}()
	return events, lost
}

type schedule struct {
	window, reconcile, heartbeat time.Duration
}

// Run watches until ctx is canceled. A nil batch requests incremental
// reconciliation of all authorized roots. The callback is never concurrent.
func Run(ctx context.Context, roots []string, scan Scan) {
	RunScoped(ctx, roots, scan, nil)
}

// RunScoped registers only the subdirectories relevant to the active grants.
func RunScoped(ctx context.Context, roots []string, scan Scan, allow func(string) bool) {
	runScoped(ctx, roots, scan, schedule{800 * time.Millisecond, 5 * time.Minute, 10 * time.Second}, allow)
}

const maxChangedPaths = 1024

type changes struct {
	paths     map[string]struct{}
	reconcile bool
}

func (c *changes) add(path string) {
	if c.reconcile {
		return
	}
	if path == "" || len(c.paths) >= maxChangedPaths {
		c.reconcile, c.paths = true, nil
		return
	}
	if c.paths == nil {
		c.paths = make(map[string]struct{})
	}
	c.paths[path] = struct{}{}
}

func (c *changes) take() []string {
	var paths []string
	for path := range c.paths {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	*c = changes{}
	return paths
}

// Watch the directory before walking its children. A simultaneous creation
// therefore appears either in the following scan or as a queued notification.
func watchTree(ctx context.Context, w *fsnotify.Watcher, root string) error {
	return watchScoped(ctx, w, root, nil)
}

func watchScoped(ctx context.Context, w *fsnotify.Watcher, root string, allow func(string) bool) error {
	if !filepath.IsAbs(root) || filepath.Dir(root) == root {
		return fs.ErrInvalid
	}
	for p := root; p != filepath.Dir(p); p = filepath.Dir(p) {
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return fs.ErrPermission
		}
	}
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return err
		}
		if !entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if path != root && allow != nil && !allow(path) {
			return filepath.SkipDir
		}
		return w.Add(path)
	})
}

func run(ctx context.Context, roots []string, scan Scan, timing schedule) {
	runScoped(ctx, roots, scan, timing, nil)
}

func runScoped(ctx context.Context, roots []string, scan Scan, timing schedule, allow func(string) bool) {
	if len(roots) == 0 {
		return
	}
	var watcher *fsnotify.Watcher
	var events <-chan fsnotify.Event
	var failures <-chan struct{}
	closeWatcher := func() {
		if watcher != nil {
			_ = watcher.Close()
		}
		watcher, events, failures = nil, nil, nil
	}
	defer closeWatcher()
	var missing []string
	// An unavailable backend (or a watch limit) must not prevent catch-up.
	attach := func() bool {
		closeWatcher()
		missing = nil
		w, err := fsnotify.NewWatcher()
		if err != nil {
			return false
		}
		watcher = w
		events, failures = notifications(w)
		healthy := true
		for _, root := range roots {
			if err := watchScoped(ctx, w, root, allow); errors.Is(err, fs.ErrNotExist) {
				missing = append(missing, root)
			} else if err != nil {
				healthy = false
			}
		}
		return healthy
	}
	ticker := time.NewTicker(timing.heartbeat)
	defer ticker.Stop()
	var pending changes
	var timer *time.Timer
	var deadline <-chan time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	var result chan error
	defer func() {
		if result != nil {
			<-result
		}
	}()
	now := time.Now()
	lastTick := now.UnixNano()
	nextReconcile := now.Add(timing.reconcile)
	retryDelay := timing.heartbeat
	var retry time.Time
	backoff := func() {
		if retry.IsZero() {
			retry = time.Now().Add(retryDelay)
			retryDelay = min(timing.reconcile, 2*retryDelay)
			log.Print("native watch: source temporarily unavailable; scheduled incremental reconciliation")
		}
	}
	ready := false
	enqueue := func(path string, immediate bool) {
		pending.add(path)
		if immediate {
			ready = true
		}
		if deadline == nil && !ready {
			timer = time.NewTimer(timing.window)
			deadline = timer.C
		}
	}
	reconcile := func() {
		retry = time.Time{}
		if !attach() {
			backoff()
		}
		enqueue("", true)
	}
	reconcile()
	for ctx.Err() == nil {
		if ready && result == nil {
			ready = false
			if deadline != nil {
				timer.Stop()
				deadline = nil
			}
			paths := pending.take()
			result = make(chan error, 1)
			go func(done chan<- error) { done <- scan(ctx, paths) }(result)
		}
		select {
		case <-ctx.Done():
			return
		case err := <-result:
			result = nil
			if err != nil && ctx.Err() == nil {
				backoff()
			} else if retry.IsZero() {
				retryDelay = timing.heartbeat
			}
		case <-deadline:
			deadline = nil
			ready = true
		case e, ok := <-events:
			if !ok {
				closeWatcher()
				backoff()
				continue
			}
			if e.Op&(fsnotify.Create|fsnotify.Write|fsnotify.Remove|fsnotify.Rename) == 0 {
				continue
			}
			if e.Op&(fsnotify.Remove|fsnotify.Rename) != 0 && slices.Contains(roots, e.Name) {
				// The old handle follows the original directory, even if a
				// replacement already exists at its previous path.
				reconcile()
				continue
			}
			if e.Op == fsnotify.Write {
				// Streaming clients often append every few milliseconds. Skip
				// repeated metadata probes during the same batching window.
				if _, queued := pending.paths[e.Name]; queued || pending.reconcile {
					continue
				}
			}
			// Windows also sends Write on the parent directory when a child
			// changes. Passing the directory to the reader would rescan siblings.
			if e.Has(fsnotify.Create) || e.Has(fsnotify.Write) {
				if fi, err := os.Lstat(e.Name); err == nil && fi.IsDir() {
					if !e.Has(fsnotify.Create) {
						continue
					}
					if allow != nil && !allow(e.Name) {
						continue
					}
					if err := watchScoped(ctx, watcher, e.Name, allow); err != nil {
						backoff()
					}
					// Files can arrive before the new directory was watched.
					enqueue("", false)
					continue
				}
			}
			enqueue(e.Name, false)
		case <-failures:
			backoff()
			enqueue("", false)
		case <-ticker.C:
			t := time.Now()
			// A client can create its first session directory after startup.
			// Probe just that path, never watch its unauthorized parent.
			for _, root := range missing {
				if fi, err := os.Lstat(root); err == nil && fi.IsDir() {
					nextReconcile = t
					break
				}
			}
			// Use wall time for resume detection: the monotonic clock on
			// some platforms stops advancing while the machine sleeps.
			resumed := t.UnixNano()-lastTick > int64(3*timing.heartbeat)
			lastTick = t.UnixNano()
			if resumed || !t.Before(nextReconcile) || (!retry.IsZero() && !t.Before(retry)) {
				nextReconcile = t.Add(timing.reconcile)
				reconcile()
			}
		}
	}
}
