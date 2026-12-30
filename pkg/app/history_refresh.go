package app

import (
	"context"
	"log"
	"sync"

	"github.com/Zker67/pro-memory/internal/history"
)

// The first build can outlive many watcher batches. One queued pass catches
// everything committed after the active pass took its snapshot.
type historyRefresh struct {
	mu     sync.Mutex
	closed bool
	cancel context.CancelFunc
	wake   chan struct{}
	done   chan struct{}
}

func (q *historyRefresh) request(refresh func(context.Context) error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	if q.cancel == nil {
		ctx, cancel := context.WithCancel(context.Background())
		q.cancel = cancel
		q.wake = make(chan struct{}, 1)
		q.done = make(chan struct{})
		go func() {
			defer close(q.done)
			for {
				select {
				case <-ctx.Done():
					return
				case <-q.wake:
					if ctx.Err() != nil {
						return
					}
					if err := refresh(ctx); err != nil && ctx.Err() == nil {
						log.Print("history index: refresh deferred until the next scan")
					}
				}
			}
		}()
	}
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// Stop the previous grant generation before allowing a new pass. Closing
// the service also prevents a late scan completion from restarting work.
func (q *historyRefresh) stop(closing bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = q.closed || closing
	if q.cancel != nil {
		q.cancel()
		<-q.done
		q.cancel = nil
	}
}

func (s *Service) refreshHistoryIndex(ctx context.Context) error {
	return history.RefreshIndex(ctx, s.home)
}
