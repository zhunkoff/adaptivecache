package adaptivecache

// CacheHooks provides optional callbacks for a getter returning T. Each
// callback may be omitted independently.
type CacheHooks[T any] struct {
	// CacheGet obtains values to fill or refresh the cache. If nil, the original
	// getter is used.
	CacheGet func() T
	// Release is called once for each invalidated cache-owned entry. With
	// non-resource wrappers, the callback must be safe even if a consumer is
	// still using the assigned value or has yet to use it. Resource wrappers
	// call Release only after all outstanding borrows of the entry complete.
	// If nil, no release callback is invoked.
	Release func(T)
}

// CacheHooksErr provides optional callbacks for a getter returning (T, error).
// Each callback may be omitted independently.
type CacheHooksErr[T any] struct {
	// CacheGet obtains values to fill or refresh the cache. If nil, the original
	// getter is used. Only successful results transfer ownership to the cache.
	CacheGet func() (T, error)
	// Release is called once for each invalidated cache-owned entry. With
	// non-resource wrappers, the callback must be safe even if a consumer is
	// still using the assigned value or has yet to use it. Resource wrappers
	// call Release only after all outstanding borrows of the entry complete.
	// If nil, no release callback is invoked.
	Release func(T)
}
