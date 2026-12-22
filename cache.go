package adaptivecache

import (
	"sync"
	"time"
)

// cacheEngine shares the frequency, generation, and fill state between the
// wrapper forms. All state transitions occur under mu.
type cacheEngine[T any] struct {
	mu         sync.Mutex
	frequency  frequencyTracker
	generation *cacheGeneration[T]

	get      func() (T, error)
	cacheGet func() (T, error)
	now      func() time.Time
}

// A nil active generation means caching is disabled. A generation may be
// enabled even when it has neither an entry nor a fill.
type cacheGeneration[T any] struct {
	entry *cacheEntry[T]
	fill  *cacheFill[T]
}

type cacheEntry[T any] struct {
	value   T
	retired bool
}

// newCacheEngine assumes the getter and options have been validated by the
// caller. The error-returning getter signature also accommodates plain getters
// through an adapter.
func newCacheEngine[T any](get func() (T, error), opts Options, cacheGet func() (T, error)) *cacheEngine[T] {
	if cacheGet == nil {
		cacheGet = get
	}
	return &cacheEngine[T]{
		frequency: newFrequencyTracker(opts),
		get:       get,
		cacheGet:  cacheGet,
		now:       time.Now,
	}
}

func (c *cacheEngine[T]) call() (T, error) {
	c.mu.Lock()
	now := c.now()
	c.deactivateIfDue(now)
	c.frequency.record(now)
	if c.generation == nil && c.frequency.canActivate(now) {
		c.generation = &cacheGeneration[T]{}
	}

	generation := c.generation
	if generation == nil {
		c.mu.Unlock()
		return c.get()
	}
	if entry := generation.entry; entry != nil {
		value := entry.value
		c.mu.Unlock()
		return value, nil
	}
	if fill := generation.fill; fill != nil {
		c.mu.Unlock()
		return fill.await()
	}

	fill := &cacheFill[T]{done: make(chan struct{})}
	generation.fill = fill
	c.mu.Unlock()

	c.runFill(generation, fill)
	return fill.await()
}

// deactivateIfDue must run under mu, before registering the next call or
// publishing a fill result in the active generation.
func (c *cacheEngine[T]) deactivateIfDue(now time.Time) {
	if c.generation != nil && c.frequency.shouldDeactivate(now) {
		c.retireEntry(c.generation.entry)
		c.generation = nil
	}
}

// retireEntry is the common path for removing an active entry and retiring a
// successful result of an ended generation. The caller holds mu.
func (c *cacheEngine[T]) retireEntry(entry *cacheEntry[T]) {
	if entry == nil {
		return
	}
	if c.generation != nil && c.generation.entry == entry {
		c.generation.entry = nil
	}
	entry.retired = true
}
