package syncer

import "time"

const (
	defaultWaitPollInterval  = 10 * time.Second
	defaultYieldPollInterval = 500 * time.Millisecond
)

// IdleWaitOptions configures the detached idle-debounce wait loop.
type IdleWaitOptions struct {
	IdleGrace     time.Duration
	MaxWait       time.Duration
	CooldownUntil time.Time
	PollInterval  time.Duration
	Now           func() time.Time
	Sleep         func(time.Duration)
	LastActivity  func() (time.Time, bool)
	// OnTick runs about once per PollInterval to refresh the lock heartbeat.
	OnTick func()
	// ShouldYield is checked every YieldPollInterval; true ends the wait with "preempted".
	ShouldYield       func() bool
	YieldPollInterval time.Duration
}

// WaitForIdle blocks until the conversation has stayed quiet for IdleGrace (and CooldownUntil has passed),
// or until MaxWait elapses so long marathon sessions still get consolidated periodically.
// Returns the exit reason: "no-grace", "idle", "max-wait", or "preempted".
func WaitForIdle(opts IdleWaitOptions) string {
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	sleepFn := opts.Sleep
	if sleepFn == nil {
		sleepFn = time.Sleep
	}
	poll := opts.PollInterval
	if poll <= 0 {
		poll = defaultWaitPollInterval
	}
	yieldPoll := opts.YieldPollInterval
	if yieldPoll <= 0 {
		yieldPoll = defaultYieldPollInterval
	}

	start := nowFn()
	if opts.IdleGrace <= 0 && (opts.CooldownUntil.IsZero() || !nowFn().Before(opts.CooldownUntil)) {
		return "no-grace"
	}

	var sinceTick time.Duration
	for {
		if opts.ShouldYield != nil && opts.ShouldYield() {
			return "preempted"
		}
		now := nowFn()
		if opts.MaxWait > 0 && now.Sub(start) >= opts.MaxWait {
			return "max-wait"
		}

		var needWait time.Duration
		if opts.IdleGrace > 0 {
			lastAct := start
			if opts.LastActivity != nil {
				if ts, ok := opts.LastActivity(); ok && !ts.IsZero() {
					lastAct = ts
				}
			}
			quietFor := now.Sub(lastAct)
			if quietFor < opts.IdleGrace {
				needWait = opts.IdleGrace - quietFor
			}
		}

		if !opts.CooldownUntil.IsZero() && now.Before(opts.CooldownUntil) {
			cdRemain := opts.CooldownUntil.Sub(now)
			if cdRemain > needWait {
				needWait = cdRemain
			}
		}

		if needWait <= 0 {
			return "idle"
		}

		if opts.MaxWait > 0 {
			untilMax := opts.MaxWait - now.Sub(start)
			if untilMax <= 0 {
				return "max-wait"
			}
			if untilMax < needWait {
				needWait = untilMax
			}
		}

		step := needWait
		if step > poll {
			step = poll
		}
		if opts.ShouldYield != nil && step > yieldPoll {
			step = yieldPoll
		}
		if step <= 0 {
			step = time.Millisecond
		}
		sleepFn(step)
		sinceTick += step
		if opts.OnTick != nil && sinceTick >= poll {
			sinceTick = 0
			opts.OnTick()
		}
	}
}
