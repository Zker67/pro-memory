package nativewatch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
)

func next(t *testing.T, batches <-chan []string) []string {
	t.Helper()
	select {
	case paths := <-batches:
		return paths
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for scan")
		return nil
	}
}

func start(t *testing.T, root string, timing schedule, scan Scan) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); run(ctx, []string{root}, scan, timing) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("watcher did not stop")
		}
	})
}

func TestNotificationsDuringInitialScan(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".hidden", "中文")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "test.jsonl")
	batches := make(chan []string, 16)
	var busy atomic.Bool
	release := make(chan struct{})
	start(t, root, schedule{50 * time.Millisecond, time.Minute, time.Second}, func(ctx context.Context, paths []string) error {
		if busy.Swap(true) {
			t.Error("overlapping scans")
		}
		defer busy.Store(false)
		batches <- paths
		select {
		case <-ctx.Done():
		case <-release:
		}
		return nil
	})
	if next(t, batches) != nil {
		t.Fatal("startup should reconcile all sources")
	}
	for i := 0; i < 10; i++ {
		if err := os.WriteFile(path, []byte(strconv.Itoa(i)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(100 * time.Millisecond)
	close(release)
	if paths := next(t, batches); !slices.Equal(paths, []string{path}) {
		t.Fatalf("expected one changed file, got %q", paths)
	}
}

func TestNewSubtreeAndSubsequentAppend(t *testing.T) {
	root := t.TempDir()
	batches := make(chan []string, 16)
	start(t, root, schedule{40 * time.Millisecond, time.Minute, time.Second}, func(_ context.Context, paths []string) error { batches <- paths; return nil })
	next(t, batches)
	dir := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if next(t, batches) != nil {
		t.Fatal("new directory must be reconciled")
	}
	path := filepath.Join(dir, "agent.db-wal")
	if err := os.WriteFile(path, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if paths := next(t, batches); slices.Contains(paths, path) {
			return
		}
	}
	t.Fatal("newly created subtree was not watched")
}

func TestRecoveryWithoutNotifications(t *testing.T) {
	root := t.TempDir()
	batches := make(chan []string, 16)
	var n int
	start(t, root, schedule{20 * time.Millisecond, 100 * time.Millisecond, 10 * time.Millisecond}, func(_ context.Context, paths []string) error {
		batches <- paths
		n++
		if n == 1 {
			return errors.New("transient failure")
		}
		return nil
	})
	for range 3 {
		if next(t, batches) != nil {
			t.Fatal("expected startup, recovery, periodic scans")
		}
	}
}

func TestOverflowFallsBackToSingleReconciliation(t *testing.T) {
	var pending changes
	for i := 0; i < maxChangedPaths+2; i++ {
		pending.add(strconv.Itoa(i))
	}
	if pending.take() != nil {
		t.Fatal("partial change set after overflow")
	}
	pending.add("x")
	pending.add("x")
	if !slices.Equal(pending.take(), []string{"x"}) {
		t.Fatal("dedup after reconciliation")
	}
}

func TestMissingRootAppears(t *testing.T) {
	root := filepath.Join(t.TempDir(), "new-sessions")
	batches := make(chan []string, 16)
	start(t, root, schedule{40 * time.Millisecond, time.Minute, 30 * time.Millisecond}, func(_ context.Context, paths []string) error { batches <- paths; return nil })
	next(t, batches)
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if paths := next(t, batches); paths != nil {
		t.Fatalf("expected catch-up when the client first created its root, got %q", paths)
	}
	path := filepath.Join(root, "new.jsonl")
	if err := os.WriteFile(path, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	if paths := next(t, batches); !slices.Contains(paths, path) {
		t.Fatalf("new root was not watched, got %q", paths)
	}
}

func TestCancellationInterruptsAndJoinsReader(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	root := t.TempDir()
	started := make(chan struct{})
	stopped := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		Run(ctx, []string{root}, func(ctx context.Context, paths []string) error {
			close(started)
			<-ctx.Done()
			close(stopped)
			return ctx.Err()
		})
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("startup never reached the reader")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("watcher did not join the canceled scan")
	}
	select {
	case <-stopped:
	default:
		t.Fatal("reader outlived watcher")
	}
}

func TestWatchTreeStaysInsideGrantedDirectories(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	link := filepath.Join(root, "redirect")
	if err := os.Mkdir(filepath.Join(outside, "sessions"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	ctx := context.Background()
	for _, path := range []string{link, filepath.Join(link, "sessions")} {
		if err := watchTree(ctx, w, path); !errors.Is(err, os.ErrPermission) {
			t.Fatalf("root traversing symlink %q: %v", path, err)
		}
	}
	if err := watchTree(ctx, w, root); err != nil {
		t.Fatal(err)
	}
	if got := w.WatchList(); !slices.Equal(got, []string{root}) {
		t.Fatalf("registration escaped allowed tree: %v", got)
	}
}
