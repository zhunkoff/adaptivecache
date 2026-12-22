package adaptivecache

import (
	"sync"
	"testing"
	"time"
)

func BenchmarkFrequencyTracker(b *testing.B) {
	tests := []struct {
		name        string
		opts        Options
		interval    time.Duration
		activate    bool
		deactivate  bool
		hasDeadline bool
	}{
		{"unconditional", Options{}, time.Second, true, false, false},
		{"low-frequency/5", Options{Window: time.Second, EnableAt: 5, DisableBelow: 3}, 2 * time.Second, false, true, false},
		{"high-frequency/5", Options{Window: time.Second, EnableAt: 5, DisableBelow: 3}, time.Nanosecond, true, false, true},
		{"low-frequency/1024", Options{Window: time.Second, EnableAt: 1024, DisableBelow: 512}, 2 * time.Second, false, true, false},
		{"high-frequency/1024", Options{Window: time.Second, EnableAt: 1024, DisableBelow: 512}, time.Nanosecond, true, false, true},
	}
	modes := []struct {
		name     string
		parallel bool
	}{
		{"serial", false},
		{"concurrent", true},
	}
	for _, tt := range tests {
		for _, mode := range modes {
			b.Run(tt.name+"/"+mode.name, func(b *testing.B) {
				tracker := newFrequencyTracker(tt.opts)
				now := time.Now()
				for i := 0; i < tt.opts.effectiveEnableAt(); i++ {
					tracker.record(now)
				}
				var activate, deactivate, hasDeadline bool
				var deadline time.Time
				update := func() {
					now = now.Add(tt.interval)
					deactivate = tracker.shouldDeactivate(now)
					tracker.record(now)
					activate = tracker.canActivate(now)
					deadline, hasDeadline = tracker.deactivationDeadline(now)
				}

				b.ReportAllocs()
				b.ResetTimer()
				if mode.parallel {
					var mu sync.Mutex
					b.RunParallel(func(pb *testing.PB) {
						for pb.Next() {
							mu.Lock()
							update()
							mu.Unlock()
						}
					})
				} else {
					for i := 0; i < b.N; i++ {
						update()
					}
				}
				b.StopTimer()
				if activate != tt.activate || deactivate != tt.deactivate || hasDeadline != tt.hasDeadline {
					b.Fatalf("frequency state = (%t, %t, %t), want (%t, %t, %t)", activate, deactivate, hasDeadline, tt.activate, tt.deactivate, tt.hasDeadline)
				}
				if hasDeadline && !deadline.After(now) {
					b.Fatalf("deactivation deadline %v is not after %v", deadline, now)
				}
			})
		}
	}
}
