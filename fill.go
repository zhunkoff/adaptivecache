package adaptivecache

import "runtime"

type fillTermination uint8

const (
	// Goexit is the initial state, since it unwinds the leader without
	// returning from the inner function that executes the getter.
	fillGoexit fillTermination = iota
	fillReturned
	fillPanicked
	fillGoexitWithPanic
)

// cacheFill delivers one getter outcome to all participating calls. Only the
// fill leader writes the outcome, and readers wait for done before reading it.
type cacheFill[T any] struct {
	done        chan struct{}
	termination fillTermination
	entry       *cacheEntry[T]
	value       T // Getter value accompanying an error.
	err         error
	panicValue  any
}

// runFill invokes the getter in the leader's own goroutine. If recovery does
// not return control to the outer function, Goexit is still unwinding the
// goroutine. A panic recovered during that unwinding must also be propagated
// from a defer, after completing the shared fill.
func (c *cacheEngine[T]) runFill(generation *cacheGeneration[T], fill *cacheFill[T]) {
	defer func() {
		c.completeFill(generation, fill)
		if fill.termination == fillGoexitWithPanic {
			panic(fill.panicValue)
		}
	}()

	func() {
		defer func() {
			if fill.termination != fillReturned {
				fill.panicValue = recover()
				if fill.panicValue != nil || unwindingPanic() {
					fill.termination = fillGoexitWithPanic
				}
			}
		}()
		value, err := c.cacheGet()
		if err == nil {
			fill.entry = &cacheEntry[T]{value: value}
		} else {
			fill.value, fill.err = value, err
		}
		fill.termination = fillReturned
	}()

	if fill.termination != fillReturned {
		fill.termination = fillPanicked
	}
}

// Legacy panic(nil) and Goexit both make recover return nil. If a pending
// Goexit resumes after recovering a nil panic, control flow alone cannot
// distinguish them. Inspect the nearest runtime unwind frame before leaving
// the recovering defer. An older panic underneath Goexit is already canceled.
func unwindingPanic() bool {
	var pcs [16]uintptr
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs[:])])
	for {
		frame, more := frames.Next()
		switch frame.Function {
		case "runtime.gopanic":
			return true
		case "runtime.Goexit":
			return false
		}
		if !more {
			return false
		}
	}
}

func (c *cacheEngine[T]) completeFill(generation *cacheGeneration[T], fill *cacheFill[T]) {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Only the active generation can publish. An ended fill cannot affect a
	// successor, even if its own result arrives much later.
	if c.generation == generation {
		c.deactivateIfDue(c.now())
	}
	generation.fill = nil
	if fill.entry != nil {
		if c.generation == generation {
			generation.entry = fill.entry
		} else {
			c.retireEntry(fill.entry)
		}
	}
	close(fill.done)
}

func (f *cacheFill[T]) await() (T, error) {
	<-f.done
	switch f.termination {
	case fillPanicked:
		panic(f.panicValue)
	case fillGoexit:
		runtime.Goexit()
	case fillGoexitWithPanic:
		defer panic(f.panicValue)
		runtime.Goexit()
	}
	if f.entry != nil {
		return f.entry.value, nil
	}
	return f.value, f.err
}
