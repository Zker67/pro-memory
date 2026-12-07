package syncer

import "time"

const defaultWaitPollInterval = 10 * time.Second

// IdleWaitOptions configures the detached idle-debounce wait loop.
type IdleWaitOptions struct {
	IdleGrace     time.Duration
	MaxWait       time.Duration
	CooldownUntil time.Time
	PollInterval  time.Duration
	Now           func() time.Time
	Sleep         func(time.Duration)
	LastActivity  func() (time.Time, bool)
	OnTick        func()
}

// WaitForIdle blocks until the conversation has stayed quiet for IdleGrace (and CooldownUntil has passed),
// or until MaxWait elapses so long marathon sessions still get consolidated periodically.
// Returns the exit reason: "no-grace", "idle", or "max-wait".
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

	start := nowFn()
	if opts.IdleGrace <= 0 && (opts.CooldownUntil.IsZero() || !nowFn().Before(opts.CooldownUntil)) {
		return "no-grace"
	}

	for {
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
		if step <= 0 {
			step = time.Millisecond
		}
		sleepFn(step)
		if opts.OnTick != nil {
			opts.OnTick()
		}
	}
}
