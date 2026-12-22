package adaptivecache

import (
	"testing"
	"time"
)

func TestFrequencyTrackerUnconditionalActivation(t *testing.T) {
	for _, opts := range []Options{
		{},
		{EnableAt: 1},
		{Window: time.Second},
		{EnableAt: 1, Window: time.Second},
	} {
		tracker := newFrequencyTracker(opts)
		now := time.Now()
		assertFrequencyState(t, &tracker, now, true, false, time.Time{}, false)
		tracker.record(now)
		assertFrequencyState(t, &tracker, now.Add(10*time.Second), true, false, time.Time{}, false)
		if tracker.history != nil {
			t.Errorf("options %+v allocated unnecessary frequency history", opts)
		}
	}
}

func TestFrequencyTrackerWindowBoundaries(t *testing.T) {
	tracker := newFrequencyTracker(Options{
		Window:       10 * time.Second,
		EnableAt:     5,
		DisableBelow: 3,
	})
	start := time.Now()
	assertFrequencyState(t, &tracker, start, false, true, time.Time{}, false)
	for second := 0; second < 5; second++ {
		now := start.Add(time.Duration(second) * time.Second)
		tracker.record(now)
		if got := tracker.canActivate(now); got != (second == 4) {
			t.Errorf("activation on call %d = %t, want %t", second+1, got, second == 4)
		}
	}

	activationBoundary := start.Add(10 * time.Second)
	deactivationBoundary := start.Add(12 * time.Second)
	assertFrequencyState(t, &tracker, activationBoundary.Add(-time.Nanosecond), true, false, deactivationBoundary, true)
	assertFrequencyState(t, &tracker, activationBoundary, false, false, deactivationBoundary, true)
	assertFrequencyState(t, &tracker, deactivationBoundary.Add(-time.Nanosecond), false, false, deactivationBoundary, true)
	assertFrequencyState(t, &tracker, deactivationBoundary, false, true, time.Time{}, false)

	// The call at second 12 observes deactivation before contributing its own
	// registration. It restores the lower threshold without reaching activation.
	tracker.record(deactivationBoundary)
	assertFrequencyState(t, &tracker, deactivationBoundary, false, false, start.Add(13*time.Second), true)
}

func TestFrequencyTrackerMonotonicTime(t *testing.T) {
	now := time.Now()
	if now == now.Round(0) { //nolint:staticcheck // Compare representations to detect a monotonic reading.
		t.Skip("monotonic clock unavailable")
	}
	const window = time.Second
	tracker := newFrequencyTracker(Options{Window: window, EnableAt: 1, DisableBelow: 1})
	tracker.record(now)

	// Time.Equal compares wall time when either value lacks a monotonic reading.
	if got, ok := tracker.history.At(0); !ok || got != now {
		t.Fatalf("recorded timestamp = (%v, %t), want (%v, true)", got, ok, now)
	}
	wantDeadline := now.Add(window)
	if got, ok := tracker.deactivationDeadline(now); !ok || got != wantDeadline {
		t.Errorf("deactivationDeadline() = (%v, %t), want (%v, true)", got, ok, wantDeadline)
	}
}

func TestFrequencyTrackerIndependentInstances(t *testing.T) {
	opts := Options{Window: 10 * time.Second, EnableAt: 5, DisableBelow: 3}
	first := newFrequencyTracker(opts)
	second := newFrequencyTracker(opts)
	start := time.Now()
	for i := 0; i < 5; i++ {
		now := start.Add(time.Duration(i) * time.Second)
		first.record(now)
		if i < 2 {
			second.record(now)
		}
	}
	now := start.Add(4 * time.Second)
	assertFrequencyState(t, &first, now, true, false, start.Add(12*time.Second), true)
	assertFrequencyState(t, &second, now, false, true, time.Time{}, false)

	for i := 5; i < 100; i++ {
		second.record(start.Add(time.Duration(i) * time.Second))
	}
	now = start.Add(99 * time.Second)
	assertFrequencyState(t, &first, now, false, true, time.Time{}, false)
	assertFrequencyState(t, &second, now, true, false, start.Add(107*time.Second), true)
}

func TestFrequencyTrackerAgainstFullHistory(t *testing.T) {
	const window = 10 * time.Second
	tests := []struct {
		name         string
		enableAt     int
		disableBelow int
	}{
		{"default activation with deactivation", 0, 1},
		{"single call", 1, 1},
		{"activation only", 2, 0},
		{"separate thresholds", 5, 3},
		{"equal thresholds", 5, 5},
		{"larger history", 17, 7},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := Options{Window: window, EnableAt: tt.enableAt, DisableBelow: tt.disableBelow}
			tracker := newFrequencyTracker(opts)
			capacity := opts.effectiveEnableAt()
			if tracker.history.Cap() != capacity {
				t.Fatalf("history capacity = %d, want %d", tracker.history.Cap(), capacity)
			}

			// Use a complete history as the reference model. Repeated bursts of
			// simultaneous calls overflow the ring, and gaps age out the history.
			var calls []time.Time
			now := time.Now()
			for i := 0; i < 200; i++ {
				switch {
				case i%40 == 0:
					now = now.Add(window)
				case i%40 == 1:
					now = now.Add(time.Nanosecond)
				case i%40 >= 25:
					now = now.Add(window / 3)
				}
				assertFrequencyMatchesHistory(t, &tracker, opts, now, calls)
				tracker.record(now)
				calls = append(calls, now)
				assertFrequencyMatchesHistory(t, &tracker, opts, now, calls)

				retained := len(calls)
				if retained > capacity {
					retained = capacity
				}
				if got := tracker.history.Len(); got != retained {
					t.Fatalf("after call %d: history length = %d, want %d", i+1, got, retained)
				}
				for index, want := range calls[len(calls)-retained:] {
					got, ok := tracker.history.At(index)
					if !ok || !got.Equal(want) {
						t.Fatalf("after call %d: history.At(%d) = (%v, %t), want (%v, true)", i+1, index, got, ok, want)
					}
				}
			}
		})
	}
}

func assertFrequencyMatchesHistory(t *testing.T, tracker *frequencyTracker, opts Options, now time.Time, calls []time.Time) {
	t.Helper()
	count := 0
	for _, call := range calls {
		if now.Sub(call) < opts.Window {
			count++
		}
	}
	activate := count >= opts.effectiveEnableAt()
	deactivate := opts.DisableBelow > 0 && count < opts.DisableBelow
	var deadline time.Time
	hasDeadline := opts.DisableBelow > 0 && !deactivate
	if hasDeadline {
		deadline = calls[len(calls)-opts.DisableBelow].Add(opts.Window)
	}
	assertFrequencyState(t, tracker, now, activate, deactivate, deadline, hasDeadline)
}

func assertFrequencyState(t *testing.T, tracker *frequencyTracker, now time.Time, activate, deactivate bool, deadline time.Time, hasDeadline bool) {
	t.Helper()
	if got := tracker.canActivate(now); got != activate {
		t.Errorf("canActivate(%v) = %t, want %t", now, got, activate)
	}
	if got := tracker.shouldDeactivate(now); got != deactivate {
		t.Errorf("shouldDeactivate(%v) = %t, want %t", now, got, deactivate)
	}
	if got, ok := tracker.deactivationDeadline(now); ok != hasDeadline || !got.Equal(deadline) {
		t.Errorf("deactivationDeadline(%v) = (%v, %t), want (%v, %t)", now, got, ok, deadline, hasDeadline)
	}
}

func TestFrequencyTrackerAllocations(t *testing.T) {
	tracker := newFrequencyTracker(Options{Window: time.Second, EnableAt: 5, DisableBelow: 3})
	now := time.Now()
	for i := 0; i < 5; i++ {
		tracker.record(now)
	}
	allocations := testing.AllocsPerRun(1000, func() {
		if tracker.shouldDeactivate(now) {
			t.Fatal("unexpected deactivation")
		}
		tracker.record(now)
		if !tracker.canActivate(now) {
			t.Fatal("unexpected activation failure")
		}
		if _, ok := tracker.deactivationDeadline(now); !ok {
			t.Fatal("missing deactivation deadline")
		}
	})
	if allocations != 0 {
		t.Errorf("frequency operations allocate %g times per call, want 0", allocations)
	}
}
