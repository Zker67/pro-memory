package syncer

import (
	"testing"
	"time"
)

func TestWaitForIdleResetsOnNewActivityAndExitsWhenQuiet(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	lastAct := now
	ticks := 0
	injectedNewActivity := false

	reason := WaitForIdle(IdleWaitOptions{
		IdleGrace:    120 * time.Second,
		MaxWait:      600 * time.Second,
		PollInterval: 30 * time.Second,
		Now:          func() time.Time { return now },
		Sleep: func(d time.Duration) {
			now = now.Add(d)
			// Simulate user sending another message 60s into the wait -> resets idle countdown.
			if !injectedNewActivity && now.Sub(time.Unix(1_700_000_000, 0)) == 60*time.Second {
				injectedNewActivity = true
				lastAct = now
			}
		},
		LastActivity: func() (time.Time, bool) { return lastAct, true },
		OnTick:       func() { ticks++ },
	})

	if reason != "idle" {
		t.Fatalf("expected reason=idle, got %q", reason)
	}
	elapsed := now.Sub(time.Unix(1_700_000_000, 0))
	if elapsed != 180*time.Second {
		t.Fatalf("expected 180s total wait (60s + 120s reset), got %v", elapsed)
	}
	if ticks == 0 {
		t.Fatalf("expected OnTick heartbeat to be called during wait")
	}
}

func TestWaitForIdleRespectsMaxWaitCap(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	reason := WaitForIdle(IdleWaitOptions{
		IdleGrace:    120 * time.Second,
		MaxWait:      300 * time.Second,
		PollInterval: 30 * time.Second,
		Now:          func() time.Time { return now },
		Sleep:        func(d time.Duration) { now = now.Add(d) },
		// Continuous activity every poll tick -> never reaches IdleGrace, must exit at MaxWait.
		LastActivity: func() (time.Time, bool) { return now, true },
	})
	if reason != "max-wait" {
		t.Fatalf("expected reason=max-wait, got %q", reason)
	}
	if got := now.Sub(time.Unix(1_700_000_000, 0)); got != 300*time.Second {
		t.Fatalf("expected exit exactly at 300s max-wait, got %v", got)
	}
}

func TestWaitForIdleRespectsCooldownUntil(t *testing.T) {
	start := time.Unix(1_700_000_000, 0)
	now := start
	reason := WaitForIdle(IdleWaitOptions{
		IdleGrace:     60 * time.Second,
		MaxWait:       600 * time.Second,
		CooldownUntil: start.Add(150 * time.Second),
		PollInterval:  30 * time.Second,
		Now:           func() time.Time { return now },
		Sleep:         func(d time.Duration) { now = now.Add(d) },
		LastActivity:  func() (time.Time, bool) { return start, true },
	})
	if reason != "idle" {
		t.Fatalf("expected reason=idle, got %q", reason)
	}
	if got := now.Sub(start); got != 150*time.Second {
		t.Fatalf("expected wait until CooldownUntil (150s), got %v", got)
	}
}

func TestWaitForIdleZeroGraceReturnsImmediately(t *testing.T) {
	reason := WaitForIdle(IdleWaitOptions{
		IdleGrace: 0,
		MaxWait:   600 * time.Second,
	})
	if reason != "no-grace" {
		t.Fatalf("expected reason=no-grace, got %q", reason)
	}
}

func TestActivityMarkerAndLockTouch(t *testing.T) {
	home := t.TempDir()
	if _, ok := LastActivityTime(home); ok {
		t.Fatalf("expected no activity marker in fresh dir")
	}
	want := time.Unix(1_700_123_456, 0)
	if err := TouchActivityAt(home, want); err != nil {
		t.Fatalf("TouchActivityAt: %v", err)
	}
	got, ok := LastActivityTime(home)
	if !ok || got.Unix() != want.Unix() {
		t.Fatalf("expected activity ts=%d, got ok=%v ts=%d", want.Unix(), ok, got.Unix())
	}

	lock, err := AcquireLock(home)
	if err != nil {
		t.Fatalf("AcquireLock: %v", err)
	}
	defer lock.Release()
	if err := lock.Touch(); err != nil {
		t.Fatalf("lock.Touch: %v", err)
	}
}

func TestWaitForIdleYieldsOnPreempt(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	var slept []time.Duration
	ticks := 0
	reason := WaitForIdle(IdleWaitOptions{
		IdleGrace:    120 * time.Second,
		MaxWait:      600 * time.Second,
		PollInterval: 10 * time.Second,
		Now:          func() time.Time { return now },
		Sleep: func(d time.Duration) {
			slept = append(slept, d)
			now = now.Add(d)
		},
		LastActivity: func() (time.Time, bool) { return time.Unix(1_700_000_000, 0), true },
		OnTick:       func() { ticks++ },
		// Preempt arrives 12s into the wait.
		ShouldYield: func() bool { return now.Sub(time.Unix(1_700_000_000, 0)) >= 12*time.Second },
	})
	if reason != "preempted" {
		t.Fatalf("expected reason=preempted, got %q", reason)
	}
	for _, d := range slept {
		if d > defaultYieldPollInterval {
			t.Fatalf("expected sleeps capped at %v while yieldable, got %v", defaultYieldPollInterval, d)
		}
	}
	if ticks != 1 {
		t.Fatalf("expected heartbeat once per 10s poll interval, got %d ticks", ticks)
	}
}
