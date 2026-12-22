package adaptivecache

import (
	"errors"
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCacheEngineFrequencyTransitions(t *testing.T) {
	var coldCalls, fillCalls int
	engine := newCacheEngine(func() (int, error) {
		coldCalls++
		return coldCalls, nil
	}, Options{Window: 10 * time.Second, EnableAt: 5, DisableBelow: 3}, func() (int, error) {
		fillCalls++
		return 100 + fillCalls, nil
	})
	clock := useCacheTestClock(engine)

	for i := 0; i < 4; i++ {
		clock.set(time.Duration(i) * time.Second)
		assertCacheCall(t, engine, i+1, nil)
		if engine.generation != nil {
			t.Fatalf("caching enabled before the activation threshold on call %d", i+1)
		}
	}
	clock.set(4 * time.Second)
	assertCacheCall(t, engine, 101, nil)
	first := engine.generation
	entry := first.entry
	if entry == nil || entry.retired {
		t.Fatal("threshold-reaching call did not publish an active entry")
	}

	// At second 12 only the registrations at seconds 3 and 4 remain.
	// Registering the current call first would hide the due deactivation.
	clock.set(12 * time.Second)
	assertCacheCall(t, engine, 5, nil)
	if engine.generation != nil || first.entry != nil || !entry.retired {
		t.Fatal("the deactivation boundary did not retire the previous entry")
	}

	// The two retained registrations contribute to the new activation.
	assertCacheCall(t, engine, 6, nil)
	assertCacheCall(t, engine, 102, nil)
	assertCacheCall(t, engine, 102, nil)
	if engine.generation == first || engine.generation.entry == entry {
		t.Fatal("reactivation reused the previous generation or entry")
	}
	if coldCalls != 6 || fillCalls != 2 {
		t.Fatalf("getter calls = (cold %d, fill %d), want (6, 2)", coldCalls, fillCalls)
	}
}

func TestCacheEngineActivationWithoutDeactivation(t *testing.T) {
	calls := 0
	engine := newCacheEngine(func() (int, error) {
		calls++
		return calls, nil
	}, Options{Window: time.Second, EnableAt: 2}, nil)
	clock := useCacheTestClock(engine)
	assertCacheCall(t, engine, 1, nil)
	assertCacheCall(t, engine, 2, nil)
	clock.set(100 * time.Second)
	assertCacheCall(t, engine, 2, nil)
	if calls != 2 {
		t.Fatalf("original getter called %d times, want 2", calls)
	}
}

func TestCacheEngineColdCallsIndependentAcrossActivation(t *testing.T) {
	started := make(chan int, 2)
	gate, release := cacheTestGate(t)
	var coldCalls, fillCalls int32
	engine := newCacheEngine(func() (int, error) {
		n := int(atomic.AddInt32(&coldCalls, 1))
		started <- n
		<-gate
		return n, nil
	}, Options{Window: time.Hour, EnableAt: 3}, func() (int, error) {
		atomic.AddInt32(&fillCalls, 1)
		return 100, nil
	})

	first := startCacheCall(engine.call)
	if n := receiveCacheTest(t, started); n != 1 {
		t.Fatalf("first cold getter called with sequence %d", n)
	}
	second := startCacheCall(engine.call)
	if n := receiveCacheTest(t, started); n != 2 {
		t.Fatalf("second cold getter called with sequence %d", n)
	}
	assertCacheOutcome(t, receiveCacheTest(t, startCacheCall(engine.call)), 100, nil)
	assertCacheOutcome(t, receiveCacheTest(t, startCacheCall(engine.call)), 100, nil)

	release()
	assertCacheOutcome(t, receiveCacheTest(t, first), 1, nil)
	assertCacheOutcome(t, receiveCacheTest(t, second), 2, nil)
	assertCacheCall(t, engine, 100, nil)
	if got := atomic.LoadInt32(&coldCalls); got != 2 {
		t.Errorf("cold getter called %d times, want 2", got)
	}
	if got := atomic.LoadInt32(&fillCalls); got != 1 {
		t.Errorf("cache getter called %d times, want 1", got)
	}
}

func TestCacheEngineSuccessfulZeroAndNilValues(t *testing.T) {
	t.Run("zero", func(t *testing.T) {
		assertValueCached(t, 0)
	})
	t.Run("nil pointer", func(t *testing.T) {
		assertValueCached(t, (*int)(nil))
	})
	t.Run("nil slice", func(t *testing.T) {
		assertValueCached(t, ([]byte)(nil))
	})
	t.Run("nil interface", func(t *testing.T) {
		assertValueCached[any](t, nil)
	})
	t.Run("interface containing nil pointer", func(t *testing.T) {
		assertValueCached[any](t, (*int)(nil))
	})
}

func assertValueCached[T any](t *testing.T, value T) {
	t.Helper()
	calls := 0
	engine := newCacheEngine(func() (T, error) {
		calls++
		return value, nil
	}, Options{}, nil)
	if engine.generation != nil || calls != 0 {
		t.Fatal("construction activated caching or invoked the getter")
	}
	for i := 0; i < 3; i++ {
		got, err := engine.call()
		if err != nil || !reflect.DeepEqual(got, value) {
			t.Fatalf("call returned (%#v, %v), want (%#v, nil)", got, err, value)
		}
	}
	if calls != 1 || engine.generation.entry == nil {
		t.Fatalf("successful value was not cached: %d getter calls", calls)
	}
}

func TestCacheEngineColdOutcomesCountTowardsActivation(t *testing.T) {
	wantErr := errors.New("cold error")
	marker := new(int)
	tests := []struct {
		name        string
		get         func() (int, error)
		termination fillTermination
	}{
		{"error", func() (int, error) { return 12, wantErr }, fillReturned},
		{"panic", func() (int, error) { panic(marker) }, fillPanicked},
		{"Goexit", func() (int, error) { runtime.Goexit(); return 0, nil }, fillGoexit},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			engine := newCacheEngine(tt.get, Options{Window: time.Hour, EnableAt: 2}, func() (int, error) {
				return 50, nil
			})
			result := receiveCacheTest(t, startCacheCall(engine.call))
			switch tt.termination {
			case fillReturned:
				assertCacheOutcome(t, result, 12, wantErr)
			case fillPanicked:
				assertCachePanic(t, result, marker)
			case fillGoexit:
				assertCacheGoexit(t, result)
			}
			assertCacheCall(t, engine, 50, nil)
			assertCacheCall(t, engine, 50, nil)
		})
	}
}

func TestCacheEngineIndependentInstances(t *testing.T) {
	opts := Options{Window: time.Hour, EnableAt: 2}
	get := func() (int, error) { return 0, nil }
	first := newCacheEngine(get, opts, func() (int, error) { return 1, nil })
	second := newCacheEngine(get, opts, func() (int, error) { return 2, nil })
	assertCacheCall(t, first, 0, nil)
	assertCacheCall(t, first, 1, nil)
	assertCacheCall(t, second, 0, nil)
	assertCacheCall(t, second, 2, nil)
	assertCacheCall(t, first, 1, nil)
	if first.generation == second.generation || first.generation.entry == second.generation.entry {
		t.Fatal("independent caches share a generation or entry")
	}
}

// cacheTestClock reports clock reads so concurrent tests can wait for a call
// to enter the state operation before letting a blocked fill complete. The
// engine samples the clock under its state lock, and therefore completion
// cannot race ahead of that call's registration.
type cacheTestClock struct {
	mu    sync.Mutex
	start time.Time
	now   time.Time
	reads chan struct{}
}

func useCacheTestClock[T any](engine *cacheEngine[T]) *cacheTestClock {
	start := time.Now()
	clock := &cacheTestClock{start: start, now: start, reads: make(chan struct{}, 128)}
	engine.now = clock.read
	return clock
}

func (c *cacheTestClock) set(elapsed time.Duration) {
	c.mu.Lock()
	c.now = c.start.Add(elapsed)
	c.mu.Unlock()
}

func (c *cacheTestClock) read() time.Time {
	c.mu.Lock()
	now := c.now
	c.mu.Unlock()
	c.reads <- struct{}{}
	return now
}

func cacheTestGate(t *testing.T) (<-chan struct{}, func()) {
	t.Helper()
	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	t.Cleanup(release)
	return gate, release
}

func receiveCacheTest[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for cache operation")
		var zero T
		return zero
	}
}

type cacheCallOutcome[T any] struct {
	value      T
	err        error
	returned   bool
	panicked   bool
	panicValue any
}

func startCacheCall[T any](call func() (T, error)) <-chan cacheCallOutcome[T] {
	result := make(chan cacheCallOutcome[T], 1)
	go func() {
		var outcome cacheCallOutcome[T]
		defer func() { result <- outcome }()
		func() {
			defer func() { outcome.panicValue = recover() }()
			outcome.value, outcome.err = call()
			outcome.returned = true
		}()
		outcome.panicked = !outcome.returned
	}()
	return result
}

func assertCacheCall(t *testing.T, engine *cacheEngine[int], want int, wantErr error) {
	t.Helper()
	got, err := engine.call()
	if got != want || err != wantErr {
		t.Fatalf("call returned (%d, %v), want (%d, %v)", got, err, want, wantErr)
	}
}

func assertCacheOutcome(t *testing.T, outcome cacheCallOutcome[int], want int, wantErr error) {
	t.Helper()
	if !outcome.returned || outcome.panicked || outcome.value != want || outcome.err != wantErr {
		t.Fatalf("call outcome = %+v, want returned (%d, %v)", outcome, want, wantErr)
	}
}

func assertCachePanic(t *testing.T, outcome cacheCallOutcome[int], want any) {
	t.Helper()
	if outcome.returned || !outcome.panicked || outcome.panicValue != want {
		t.Fatalf("call outcome = %+v, want panic(%v)", outcome, want)
	}
}

func assertCacheGoexit(t *testing.T, outcome cacheCallOutcome[int]) {
	t.Helper()
	assertCacheGoexitOutcome(t, outcome, nil)
}

func assertCacheGoexitOutcome(t *testing.T, outcome cacheCallOutcome[int], panicValue any) {
	t.Helper()
	if outcome.returned || outcome.panicked || outcome.panicValue != panicValue {
		t.Fatalf("call outcome = %+v, want Goexit with recover value %v", outcome, panicValue)
	}
}
