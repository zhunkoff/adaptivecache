package adaptivecache

import (
	"errors"
	"time"
)

// Options configures call frequency thresholds, expiration, and error handling
// for a cache wrapper. The zero value configures permanent lazy caching of a
// successful result. All count and duration fields must be nonnegative.
type Options struct {
	// Window is the sliding time window used to measure call frequency. It must
	// be positive when EnableAt exceeds 1 or DisableBelow is positive.
	Window time.Duration
	// EnableAt is the number of calls within Window required to enable caching.
	// Zero is equivalent to 1, which enables caching on the first call.
	EnableAt int
	// DisableBelow is the call count within Window below which caching is
	// disabled. Zero disables frequency-based deactivation. This threshold
	// must not exceed the effective EnableAt threshold.
	DisableBelow int

	// TTL is the maximum age of a cached value, measured from when it is stored.
	// Zero disables this expiration condition.
	TTL time.Duration
	// IdleTimeout is the maximum time a cached value may remain idle. For
	// ordinary wrappers, the interval starts at the last successful assignment
	// of the cached value. For resource wrappers, it starts when the last borrow
	// completes. Zero disables idle expiration.
	IdleTimeout time.Duration

	// FallbackOnCacheGetError enables calling the original getter when a separate
	// CacheGet returns an error. When false, the failed CacheGet's result and
	// error are returned to the caller.
	FallbackOnCacheGetError bool
	// CacheGetRetryDelay is the minimum interval from completion of a failed
	// CacheGet attempt to its next attempt in fallback mode. Zero permits a
	// retry on the next eligible call. A positive delay requires
	// FallbackOnCacheGetError.
	CacheGetRetryDelay time.Duration
}

// Validate checks the configuration and returns nil if all options are valid.
// It leaves the options unchanged.
func (opts Options) Validate() error {
	switch {
	case opts.Window < 0:
		return errors.New("adaptivecache: Window must be nonnegative")
	case opts.EnableAt < 0:
		return errors.New("adaptivecache: EnableAt must be nonnegative")
	case opts.DisableBelow < 0:
		return errors.New("adaptivecache: DisableBelow must be nonnegative")
	case opts.TTL < 0:
		return errors.New("adaptivecache: TTL must be nonnegative")
	case opts.IdleTimeout < 0:
		return errors.New("adaptivecache: IdleTimeout must be nonnegative")
	case opts.CacheGetRetryDelay < 0:
		return errors.New("adaptivecache: CacheGetRetryDelay must be nonnegative")
	}

	enableAt := opts.effectiveEnableAt()
	if opts.DisableBelow > enableAt {
		return errors.New("adaptivecache: DisableBelow must not exceed the effective EnableAt")
	}
	if (enableAt > 1 || opts.DisableBelow > 0) && opts.Window == 0 {
		return errors.New("adaptivecache: Window must be positive when frequency measurement is required")
	}
	if opts.CacheGetRetryDelay > 0 && !opts.FallbackOnCacheGetError {
		return errors.New("adaptivecache: CacheGetRetryDelay requires FallbackOnCacheGetError")
	}
	return nil
}

func (opts Options) effectiveEnableAt() int {
	if opts.EnableAt == 0 {
		return 1
	}
	return opts.EnableAt
}
