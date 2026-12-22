package adaptivecache

import (
	"testing"
	"time"
)

func BenchmarkCacheEngine(b *testing.B) {
	tests := []struct {
		name        string
		opts        Options
		direct      bool
		advanceTime bool
		warmup      int
	}{
		{name: "direct", direct: true},
		{name: "disabled", opts: Options{Window: time.Second, EnableAt: 2}, advanceTime: true},
		{name: "hit", warmup: 1},
		{name: "tracked-hit", opts: Options{Window: time.Hour, EnableAt: 5, DisableBelow: 3}, warmup: 5},
		{name: "ended-fill", opts: Options{Window: time.Second, DisableBelow: 1}, advanceTime: true},
	}
	for _, tt := range tests {
		for _, parallel := range []bool{false, true} {
			mode := "serial"
			if parallel {
				mode = "concurrent"
			}
			b.Run(tt.name+"/"+mode, func(b *testing.B) {
				call := benchmarkCacheGetter
				if !tt.direct {
					engine := newCacheEngine(benchmarkCacheGetter, tt.opts, nil)
					if tt.advanceTime {
						// Force isolated calls or expired generations
						// independently of the speed of the benchmark.
						now := time.Now()
						engine.now = func() time.Time {
							now = now.Add(time.Second)
							return now
						}
					}
					call = engine.call
					for i := 0; i < tt.warmup; i++ {
						_, _ = call()
					}
				}

				b.ReportAllocs()
				b.ResetTimer()
				if parallel {
					b.RunParallel(func(pb *testing.PB) {
						for pb.Next() {
							_, _ = call()
						}
					})
				} else {
					for i := 0; i < b.N; i++ {
						_, _ = call()
					}
				}
			})
		}
	}
}

//go:noinline
func benchmarkCacheGetter() (int, error) {
	return 1, nil
}
