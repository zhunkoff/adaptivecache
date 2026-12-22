package adaptivecache

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

func TestCacheEngineSharesFillResults(t *testing.T) {
	wantErr := errors.New("shared getter failure")
	tests := []struct {
		name     string
		err      error
		separate bool
	}{
		{"success", nil, true},
		{"cache getter failure", wantErr, true},
		{"original getter failure", wantErr, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gate, release := cacheTestGate(t)
			var attempts int32
			fillGetter := func() (int, error) {
				if atomic.AddInt32(&attempts, 1) == 1 {
					<-gate
					return 37, tt.err
				}
				return 99, nil
			}
			original, cacheGet := fillGetter, fillGetter
			if tt.separate {
				original = func() (int, error) { return -1, errors.New("unexpected original getter call") }
			} else {
				cacheGet = nil
			}
			engine := newCacheEngine(original, Options{}, cacheGet)
			clock := useCacheTestClock(engine)
			calls := startSharedCacheCalls(t, engine, clock, 8)
			generation, fill := currentTestFill(t, engine)

			release()
			for _, call := range calls {
				assertCacheOutcome(t, receiveCacheTest(t, call), 37, tt.err)
			}
			if got := atomic.LoadInt32(&attempts); got != 1 {
				t.Fatalf("shared fill executed %d getter attempts, want 1", got)
			}
			if engine.generation != generation || generation.fill != nil {
				t.Fatal("completed fill left an incorrect generation or pending fill")
			}
			if tt.err != nil {
				if fill.entry != nil || generation.entry != nil {
					t.Fatal("failed fill created a cache entry")
				}
				assertCacheCall(t, engine, 99, nil)
				assertCacheCall(t, engine, 99, nil)
				if got := atomic.LoadInt32(&attempts); got != 2 {
					t.Fatalf("failed fill was not retried and cached: %d attempts", got)
				}
			} else {
				if fill.entry == nil || generation.entry != fill.entry || fill.entry.retired {
					t.Fatal("successful shared fill did not publish its entry")
				}
				assertCacheCall(t, engine, 37, nil)
				if got := atomic.LoadInt32(&attempts); got != 1 {
					t.Fatalf("cache hit caused another getter attempt: %d attempts", got)
				}
			}
		})
	}
}

func TestCacheEngineEndedFillCannotAffectSuccessor(t *testing.T) {
	wantErr := errors.New("obsolete fill failure")
	marker := new(int)
	tests := []struct {
		name              string
		get               func() (int, error)
		termination       fillTermination
		err               error
		newCompletesFirst bool
	}{
		{"success before successor", func() (int, error) { return 11, nil }, fillReturned, nil, false},
		{"success after successor", func() (int, error) { return 11, nil }, fillReturned, nil, true},
		{"error", func() (int, error) { return 11, wantErr }, fillReturned, wantErr, true},
		{"panic", func() (int, error) { panic(marker) }, fillPanicked, nil, false},
		{"Goexit", func() (int, error) { runtime.Goexit(); return 0, nil }, fillGoexit, nil, true},
		{"Goexit with deferred panic", goexitPanickingGetter(marker), fillGoexitWithPanic, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			oldGate, releaseOld := cacheTestGate(t)
			newGate, releaseNew := cacheTestGate(t)
			oldStarted, newStarted := make(chan struct{}), make(chan struct{})
			var attempts int32
			opts := Options{Window: 10 * time.Second, EnableAt: 1, DisableBelow: 1}
			engine := newCacheEngine(func() (int, error) { return -1, nil }, opts, func() (int, error) {
				switch atomic.AddInt32(&attempts, 1) {
				case 1:
					close(oldStarted)
					<-oldGate
					return tt.get()
				case 2:
					close(newStarted)
					<-newGate
					return 22, nil
				default:
					return -1, errors.New("unexpected additional fill")
				}
			})
			clock := useCacheTestClock(engine)
			oldCalls := startSharedCacheCalls(t, engine, clock, 2)
			receiveCacheTest(t, oldStarted)
			oldGeneration, oldFill := currentTestFill(t, engine)

			// A call at the deactivation boundary ends the old generation even
			// though it has no cached value, then immediately enables a new one.
			clock.set(opts.Window)
			newCalls := startSharedCacheCalls(t, engine, clock, 2)
			receiveCacheTest(t, newStarted)
			newGeneration, newFill := currentTestFill(t, engine)
			if oldGeneration == newGeneration || oldFill == newFill {
				t.Fatal("new generation joined the ended generation's fill")
			}

			if tt.newCompletesFirst {
				releaseNew()
				for _, call := range newCalls {
					assertCacheOutcome(t, receiveCacheTest(t, call), 22, nil)
				}
			}
			releaseOld()
			for _, call := range oldCalls {
				result := receiveCacheTest(t, call)
				switch tt.termination {
				case fillReturned:
					assertCacheOutcome(t, result, 11, tt.err)
				case fillPanicked:
					assertCachePanic(t, result, marker)
				case fillGoexit:
					assertCacheGoexit(t, result)
				case fillGoexitWithPanic:
					assertCacheGoexitOutcome(t, result, marker)
				}
			}
			if oldGeneration.fill != nil || oldGeneration.entry != nil {
				t.Fatal("ended generation still has a pending fill or active entry")
			}
			if tt.termination == fillReturned && tt.err == nil {
				if oldFill.entry == nil || !oldFill.entry.retired {
					t.Fatal("successful ended fill was not retired")
				}
			} else if oldFill.entry != nil {
				t.Fatal("failed or abnormal ended fill created a cache entry")
			}

			if !tt.newCompletesFirst {
				current, pending := currentTestFill(t, engine)
				if current != newGeneration || pending != newFill {
					t.Fatal("ended fill changed the successor's pending fill")
				}
				releaseNew()
				for _, call := range newCalls {
					assertCacheOutcome(t, receiveCacheTest(t, call), 22, nil)
				}
			}
			if engine.generation != newGeneration || newGeneration.entry != newFill.entry || newFill.entry == nil || newFill.entry.retired {
				t.Fatal("ended fill affected the successor's published entry")
			}
			assertCacheCall(t, engine, 22, nil)
			if got := atomic.LoadInt32(&attempts); got != 2 {
				t.Fatalf("getter attempts = %d, want 2", got)
			}
		})
	}
}

func TestCacheEngineDeactivatesAtFillCompletion(t *testing.T) {
	wantErr := errors.New("late fill error")
	for _, fillErr := range []error{nil, wantErr} {
		name := "success"
		if fillErr != nil {
			name = "error"
		}
		t.Run(name, func(t *testing.T) {
			gate, release := cacheTestGate(t)
			started := make(chan struct{})
			var attempts int32
			engine := newCacheEngine(func() (int, error) { return -1, nil },
				Options{Window: 10 * time.Second, EnableAt: 2, DisableBelow: 2}, func() (int, error) {
					if atomic.AddInt32(&attempts, 1) == 1 {
						close(started)
						<-gate
						return 11, fillErr
					}
					return 22, nil
				})
			clock := useCacheTestClock(engine)
			assertCacheCall(t, engine, -1, nil)
			receiveCacheTest(t, clock.reads)

			clock.set(time.Second)
			leader := startSharedCacheCalls(t, engine, clock, 1)[0]
			receiveCacheTest(t, started)
			clock.set(2 * time.Second)
			waiter := startSharedCacheCalls(t, engine, clock, 1)[0]
			generation, fill := currentTestFill(t, engine)

			// No other calls or timer callbacks run at the deadline. The fill
			// completion itself must observe the frequency drop.
			clock.set(11 * time.Second)
			release()
			assertCacheOutcome(t, receiveCacheTest(t, leader), 11, fillErr)
			assertCacheOutcome(t, receiveCacheTest(t, waiter), 11, fillErr)
			if engine.generation != nil || generation.entry != nil || generation.fill != nil {
				t.Fatal("fill completion did not end the expired generation")
			}
			if fillErr == nil && (fill.entry == nil || !fill.entry.retired) {
				t.Fatal("late successful result was not retired")
			}
			if fillErr != nil && fill.entry != nil {
				t.Fatal("late failed fill created an entry")
			}
			assertCacheCall(t, engine, 22, nil)
			assertCacheCall(t, engine, 22, nil)
			if got := atomic.LoadInt32(&attempts); got != 2 {
				t.Fatalf("getter attempts = %d, want 2", got)
			}
		})
	}
}

func TestCacheEngineAbnormalSharedFill(t *testing.T) {
	marker := new(int)
	tests := []struct {
		name        string
		get         func() (int, error)
		termination fillTermination
		panicValue  any
		panicNil    bool
		legacyNil   bool
	}{
		{name: "panic", get: func() (int, error) { panic(marker) }, termination: fillPanicked, panicValue: marker},
		{name: "typed nil panic", get: func() (int, error) { panic((*int)(nil)) }, termination: fillPanicked, panicValue: (*int)(nil)},
		{name: "nil panic", get: func() (int, error) { panic(nil) }, termination: fillPanicked, panicNil: true},
		{name: "legacy nil panic", get: func() (int, error) { panic(nil) }, termination: fillPanicked, panicNil: true, legacyNil: true},
		{name: "Goexit", get: func() (int, error) { runtime.Goexit(); return 0, nil }, termination: fillGoexit},
		{name: "Goexit with deferred panic", get: goexitPanickingGetter(marker), termination: fillGoexitWithPanic, panicValue: marker},
		{name: "Goexit with deferred typed nil panic", get: goexitPanickingGetter((*int)(nil)), termination: fillGoexitWithPanic, panicValue: (*int)(nil)},
		{name: "Goexit with deferred nil panic", get: goexitPanickingGetter(nil), termination: fillGoexitWithPanic, panicNil: true},
		{name: "Goexit with deferred legacy nil panic", get: goexitPanickingGetter(nil), termination: fillGoexitWithPanic, panicNil: true, legacyNil: true},
		{name: "panic canceled by Goexit", get: func() (int, error) { defer runtime.Goexit(); panic(marker) }, termination: fillGoexit},
		{name: "legacy nil panic canceled by Goexit", get: func() (int, error) { defer runtime.Goexit(); panic(nil) }, termination: fillGoexit, panicNil: true, legacyNil: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var directPanic any
			if tt.panicNil {
				mode := "panicnil=0"
				if tt.legacyNil {
					mode = "panicnil=1"
				}
				t.Setenv("GODEBUG", os.Getenv("GODEBUG")+","+mode)
				// Go versions before 1.21 always have legacy nil panic
				// behavior. Observe the runtime semantics in this process.
				direct := receiveCacheTest(t, startCacheCall(tt.get))
				if direct.returned || direct.panicked != (tt.termination == fillPanicked) || (tt.legacyNil && direct.panicValue != nil) {
					t.Fatalf("unexpected direct nil panic outcome: %+v", direct)
				}
				directPanic = direct.panicValue
			}

			gate, release := cacheTestGate(t)
			var attempts int32
			getter := func() (int, error) {
				if atomic.AddInt32(&attempts, 1) == 1 {
					<-gate
					return tt.get()
				}
				return 99, nil
			}
			// Use the original getter as CacheGet so abnormal exits are covered
			// for fills with and without a separate cache getter.
			engine := newCacheEngine(getter, Options{}, nil)
			clock := useCacheTestClock(engine)
			calls := startSharedCacheCalls(t, engine, clock, 5)
			generation, fill := currentTestFill(t, engine)
			release()

			leader := receiveCacheTest(t, calls[0])
			if tt.termination == fillGoexit {
				assertCacheGoexit(t, leader)
				for _, call := range calls[1:] {
					assertCacheGoexit(t, receiveCacheTest(t, call))
				}
			} else {
				want := tt.panicValue
				if tt.panicNil {
					if reflect.TypeOf(leader.panicValue) != reflect.TypeOf(directPanic) {
						t.Fatalf("nil panic value = %T, want runtime's %T", leader.panicValue, directPanic)
					}
					want = leader.panicValue
				}
				assertOutcome := assertCachePanic
				if tt.termination == fillGoexitWithPanic {
					assertOutcome = assertCacheGoexitOutcome
				}
				assertOutcome(t, leader, want)
				for _, call := range calls[1:] {
					assertOutcome(t, receiveCacheTest(t, call), want)
				}
			}

			if fill.termination != tt.termination {
				t.Fatalf("shared fill termination = %v, want %v", fill.termination, tt.termination)
			}
			if got := atomic.LoadInt32(&attempts); got != 1 {
				t.Fatalf("shared abnormal fill invoked getter %d times, want 1", got)
			}
			if engine.generation != generation || generation.fill != nil || generation.entry != nil || fill.entry != nil {
				t.Fatal("abnormal fill left an invalid generation, entry, or pending fill")
			}
			assertCacheCall(t, engine, 99, nil)
			assertCacheCall(t, engine, 99, nil)
			if got := atomic.LoadInt32(&attempts); got != 2 {
				t.Fatalf("abnormal fill was not retried and cached: %d attempts", got)
			}
		})
	}
}

// A recover returning nil during Goexit cannot distinguish a propagated
// legacy panic(nil) from a suppressed one. Verify that an unrecovered panic
// actually terminates a process, for both the fill leader and a waiter.
func TestCacheEngineUnrecoveredLegacyGoexitPanic(t *testing.T) {
	const targetEnv = "ADAPTIVECACHE_TEST_LEGACY_GOEXIT_PANIC"
	if target := os.Getenv(targetEnv); target != "" {
		runUnrecoveredLegacyGoexitPanic(t, target)
		return
	}

	for _, target := range []string{"leader", "waiter"} {
		t.Run(target, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0],
				"-test.run=^TestCacheEngineUnrecoveredLegacyGoexitPanic$", "-test.timeout=8s")
			cmd.Env = append(os.Environ(), targetEnv+"="+target,
				"GODEBUG="+os.Getenv("GODEBUG")+",panicnil=1", "GOTRACEBACK=single")
			output, err := cmd.CombinedOutput()
			var exitErr *exec.ExitError
			// Some runtimes omit the panic message when both panic(nil) and
			// Goexit are pending, so check the fatal exit and unwind stack.
			if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 ||
				!bytes.Contains(output, []byte("runtime.Goexit()")) ||
				!bytes.Contains(output, []byte("runUnrecoveredLegacyGoexitPanic")) {
				t.Fatalf("unrecovered legacy nil panic did not terminate the %s process: %v\n%s", target, err, output)
			}
		})
	}
}

func runUnrecoveredLegacyGoexitPanic(t *testing.T, target string) {
	t.Helper()
	gate, release := cacheTestGate(t)
	get := goexitPanickingGetter(nil)
	engine := newCacheEngine(func() (int, error) {
		<-gate
		return get()
	}, Options{}, nil)
	clock := useCacheTestClock(engine)
	done := make(chan struct{})
	startUnrecovered := func() {
		go func() {
			defer close(done)
			_, _ = engine.call()
		}()
		receiveCacheTest(t, clock.reads)
	}

	var recovered <-chan cacheCallOutcome[int]
	switch target {
	case "leader":
		startUnrecovered()
		recovered = startSharedCacheCalls(t, engine, clock, 1)[0]
	case "waiter":
		recovered = startSharedCacheCalls(t, engine, clock, 1)[0]
		startUnrecovered()
	default:
		t.Fatalf("unknown subprocess target %q", target)
	}
	release()
	receiveCacheTest(t, done)
	receiveCacheTest(t, recovered)

	// If propagation is broken, both goroutines can exit without a fatal
	// panic. Let the runtime finish unwinding before the test process exits
	// normally, which the parent test will reject.
	time.Sleep(100 * time.Millisecond)
}

func goexitPanickingGetter(value any) func() (int, error) {
	return func() (int, error) {
		defer panic(value)
		runtime.Goexit()
		return 0, nil
	}
}

func startSharedCacheCalls(t *testing.T, engine *cacheEngine[int], clock *cacheTestClock, count int) []<-chan cacheCallOutcome[int] {
	t.Helper()
	calls := make([]<-chan cacheCallOutcome[int], count)
	for i := range calls {
		calls[i] = startCacheCall(engine.call)
		receiveCacheTest(t, clock.reads)
	}
	return calls
}

func currentTestFill(t *testing.T, engine *cacheEngine[int]) (*cacheGeneration[int], *cacheFill[int]) {
	t.Helper()
	engine.mu.Lock()
	defer engine.mu.Unlock()
	if engine.generation == nil || engine.generation.entry != nil || engine.generation.fill == nil {
		t.Fatal("expected an active generation with a pending fill")
	}
	return engine.generation, engine.generation.fill
}
