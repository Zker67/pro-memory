package hook

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// The deadline path may observe a still-running worker. Only publish elapsed
// times and the immutable final response, never mutable recall state.
type hookStage int

const (
	stageResolve hookStage = iota
	stageAdmission
	stageOpen
	stageDedup
	stageProject
	stageRepo
	stageState
	stageStatic
	stageRecall
	stageFormat
	stageDeliver
	stageClose
	stageDone
)

var stageNames = [...]string{"resolve", "admission", "open", "dedup", "project", "repo", "state", "static", "recall", "format", "deliver", "close", "done"}

type hookTiming struct {
	start     time.Time
	deadline  time.Time
	marks     [len(stageNames)]atomic.Int64
	ready     atomic.Pointer[hookDelivery]
	deferred  atomic.Bool
	confirmed atomic.Bool
}

type hookDelivery struct {
	out     []byte
	confirm func() bool
}

var deliveryClosed = &hookDelivery{}

// The worker and the timeout path must agree on one response. The winner
// finalizes only the pre-opened receipt, never waiting for a SQLite write.
func (t *hookTiming) publish(ctx context.Context, out []byte, confirm func() bool) bool {
	d := &hookDelivery{out: out, confirm: sync.OnceValue(func() bool {
		// Cancellation before the receipt is selected must leave a retry
		// possible. Once confirmed, both callers must return the same bytes.
		if ctx.Err() != nil || !time.Now().Before(t.deadline) || !confirm() {
			return false
		}
		t.confirmed.Store(true)
		return true
	})}
	if len(out) == 0 || !time.Now().Before(t.deadline) || !t.ready.CompareAndSwap(nil, d) {
		return false
	}
	return d.confirm()
}

func (t *hookTiming) finishDelivery() []byte {
	if t.ready.CompareAndSwap(nil, deliveryClosed) {
		return nil
	}
	d := t.ready.Load()
	if d == deliveryClosed || !d.confirm() {
		return nil
	}
	return d.out
}

func (t *hookTiming) mark(stage hookStage) {
	t.marks[stage].Store(time.Since(t.start).Nanoseconds() + 1)
}

func (t *hookTiming) finishedLate() bool {
	return t.marks[stageDone].Load()-1 >= t.deadline.Sub(t.start).Nanoseconds()
}

func (t *hookTiming) snapshot() (string, map[string]int64) {
	// Report the stage at the budget boundary even if the worker has
	// already unwound its defers by the time a trace is written.
	end := min(time.Since(t.start), t.deadline.Sub(t.start)).Nanoseconds()
	name, from := "dispatch", int64(0)
	times := make(map[string]int64)
	for stage := range t.marks {
		at := t.marks[stage].Load() - 1
		if at < 0 || at > end {
			continue
		}
		times[name] = (at - from) / 1000
		name, from = stageNames[stage], at
	}
	times[name] = (end - from) / 1000
	return name, times
}
