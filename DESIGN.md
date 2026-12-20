# Library design

This document specifies the agreed public API and behavior of `adaptivecache`.
It is the contract for the planned implementation.

## Active expiration

Cache expiration is active. Each wrapper automatically invalidates its cached
value when an applicable expiration condition is reached, even without further
calls to the wrapper. The conditions are the value lifetime (TTL), idle
expiration, and deactivation when the call frequency falls below the configured
threshold.

The following requirements apply.

- Each wrapper uses at most one scheduled timer for the earliest applicable
  expiration condition. A timer is needed only while a cached value has a
  finite expiration deadline. When no such deadline remains, cancel the pending
  timer if one exists. A callback that has already started must still recheck
  the current state.
- The wrapper checks expiration conditions at the point where it assigns a
  cached value to a consumer. It must not assign an already expired value,
  even if a timer callback is delayed. Values already assigned to consumers
  remain subject to the value and borrowing contracts.
- Timer callbacks synchronize with cache access and verify the current state
  before invalidating a value. A callback for an earlier cache state must never
  invalidate a newer, valid cached value.
- The scheduled timer must be due no later than the earliest current deadline.
  An earlier deadline requires rescheduling if necessary. Changes that move
  deadlines later can be handled when the scheduled timer fires. Avoid
  resetting the timer when the existing timer already wakes up early enough.
- Invalidation removes the expired value from cache lookup. For ordinary
  values, it releases the cache's references so that data without other
  references can be reclaimed by Go's garbage collector. Resources requiring
  explicit cleanup follow the resource ownership contract.
- After a retired entry is no longer needed for in-flight result delivery,
  borrowing, or cleanup, the wrapper must release its references to that
  entry and its value storage.
- Timer callbacks perform expiration work only. New values are obtained in
  response to calls to the wrapper.
- Each wrapper operates without a dedicated, permanently running goroutine.

Expiration eligibility is determined by the configured deadlines. The actual
execution of a timer callback is subject to goroutine scheduling and resource
release may also depend on outstanding borrows.

## Cache value creation and release

The API supports two optional callbacks in addition to the original getter.

- `CacheGet` provides the value used to fill or refresh the cache. It has the
  same signature and result type as the original getter. When it is omitted,
  the original getter is used for cache fills and refreshes. The two getters
  may return different concrete implementations of the same interface type.
- `Release` allows the library to release a cache-owned value when it is
  invalidated and can be safely disposed of under the resource ownership
  contract.

The basic wrapper API remains usable without supplying either callback. Values
obtained directly from the original getter while caching is disabled, after
closure, or during fallback follow the original getter's ownership contract.

Each successful cache fill transfers ownership of its result to a distinct
cache entry, including a result that is immediately retired because its
generation has ended. The optional `Release` callback applies to these entries.
The original getter can also transfer ownership when it is used for a cache
fill. Direct, uncached calls remain outside the cache's ownership contract.

If multiple fills return aliases of the same underlying resource, the getters
and release callback must provide compatible ownership semantics. The library
tracks cache entries and borrows independently of the identity or comparability
of `T`.

## Public API

The optional callbacks are passed through one typed `CacheHooks` or
`CacheHooksErr` structure, depending on the getter signature.

```go
type CacheHooks[T any] struct {
    CacheGet func() T
    Release  func(T)
}

type CacheHooksErr[T any] struct {
    CacheGet func() (T, error)
    Release  func(T)
}

func Wrap[T any](
    get func() T,
    opts Options,
    hooks ...CacheHooks[T],
) func() T

func WrapErr[T any](
    get func() (T, error),
    opts Options,
    hooks ...CacheHooksErr[T],
) func() (T, error)

func WrapResource[T any](
    get func() T,
    opts Options,
    hooks ...CacheHooks[T],
) func() (T, func())

func WrapResourceErr[T any](
    get func() (T, error),
    opts Options,
    hooks ...CacheHooksErr[T],
) func() (T, func(), error)

type Control struct {
    // Unexported state.
}

func WrapWithControl[T any](
    get func() T,
    opts Options,
    hooks ...CacheHooks[T],
) (func() T, *Control)

func WrapErrWithControl[T any](
    get func() (T, error),
    opts Options,
    hooks ...CacheHooksErr[T],
) (func() (T, error), *Control)

func WrapResourceWithControl[T any](
    get func() T,
    opts Options,
    hooks ...CacheHooks[T],
) (func() (T, func()), *Control)

func WrapResourceErrWithControl[T any](
    get func() (T, error),
    opts Options,
    hooks ...CacheHooksErr[T],
) (func() (T, func(), error), *Control)

func (c *Control) Invalidate()
func (c *Control) Close()
func (c *Control) Wait(ctx context.Context) error

func (opts Options) Validate() error
```

The constructors accept zero or one hooks structure. A zero-value structure is
equivalent to omitting it. Each callback field is independently optional.
Construction panics if `get` is nil, more than one hooks structure is supplied,
or the options fail validation.

Each constructor creates an independent wrapper with its own call history,
cache state, and timer. It retains the options and hooks by value. Construction
does not call any user-provided function or arm a timer.

Each `WithControl` constructor has the same arguments and wrapper behavior as
its corresponding constructor without a control handle. It also returns a
control handle tied to that wrapper alone. All methods of a valid control
handle are safe for concurrent use. Control handles must be obtained from a
`WithControl` constructor. Methods panic on nil or uninitialized handles, and
`Wait` panics on a nil context.

## Value semantics and resource borrowing

The wrappers support any type `T`, including zero values and nil values. A
successful cache fill can store a zero or nil result as a valid cached value.
The wrapper returns values using Go's normal assignment semantics. It does not
deep-copy referenced data. Consumers must synchronize access to shared mutable
data as required by its type.

The non-resource wrappers preserve the getter's signature. Any `Release`
callback used with them must be safe when a value assigned to a consumer is
still in use or has yet to be used, as the wrapper has no way to observe when
its consumer finishes using that value.

The resource wrappers support explicit borrowing. On each successful
acquisition, they return the value and a dedicated, idempotent completion
function. The consumer calls that function after it finishes using the value.

- An invalidated value is immediately removed from cache lookup. Existing
  borrowers can continue using it, and new acquisitions follow the current
  cache state.
- For an invalidated cache-owned resource with a configured `Release` callback,
  it is invoked exactly once after all outstanding borrows have completed. An
  invalidated resource without outstanding borrows can be released immediately.
- A retired resource awaiting completion of its borrows can coexist with a
  newly cached value. Retired resources require no additional expiration timers.
- Values obtained in uncached mode remain governed by the original getter's
  ownership contract. Each successful acquisition still supplies a completion
  function for uniform use of the resource wrapper.

| Acquisition outcome | Returned completion function |
| --- | --- |
| Successful cached acquisition, including a retired fill result | The completion function for that borrow. |
| Successful uncached acquisition, including fallback or closed mode | A non-nil no-op function. |
| Getter returns an error | `nil`. |

On error, the error-returning resource wrappers return the getter's value and
error together with a nil completion function. Each borrow's completion
function is safe to call concurrently or repeatedly, completing its borrow at
most once. The consumer
must keep the borrow outstanding for its entire use of the value. Failure to
complete a borrow delays physical release of an invalidated resource. A
completion function retained after the borrow is finished must release the
references it needed solely to manage that borrow, so it cannot unnecessarily
keep the retired entry or wrapper state alive.

## Getter and release errors

Only successful getter results can be cached. The original getter's result and
error are returned unchanged in uncached mode. The fallback policy applies to
errors returned by a separately configured `CacheGet` in the error-returning
wrapper forms, including their controlled variants.

- By default, the failed getter's result and error are returned to the
  consumer.
- When `FallbackOnCacheGetError` is enabled and a separate `CacheGet` is
  configured, the wrapper calls the original getter after `CacheGet` fails.
  The original getter's result and error are returned to the consumer.
  Fallback results are excluded from caching.
- When no separate `CacheGet` is configured, an error from the original
  getter is returned directly, including when fallback is enabled.
- Consumers waiting for a shared cache fill observe the result of the same
  `CacheGet` attempt. In fallback mode, they invoke the original getter
  independently.
- The optional `CacheGetRetryDelay` determines the minimum interval before
  another `CacheGet` attempt after a failure in fallback mode. The interval
  starts when the failed attempt completes. Calls during this interval use the
  original getter. A zero delay permits another attempt on the next eligible
  call. Retry attempts happen in response to calls, without an additional
  timer.
- `CacheGet` is responsible for disposing of any partially created resources
  on failure. Ownership transfers to the cache only on success. A value
  returned with an error creates no cache entry or borrow and does not trigger
  the cache's `Release` callback. Its error-result semantics remain those of
  the getter.

The optional `Release` callback has the signature `func(T)`. The library
invokes it exactly once for each cache-owned value being disposed of when the
callback is configured, subject to the borrowing contract. This includes
successful zero or nil values. The callback is responsible for handling cleanup
errors and any resource-specific retries. The library guarantees invocation of
the callback, while successful disposal of external resources depends on the
callback itself.

## Configuration

All wrapper constructors share the same non-generic configuration type.

```go
type Options struct {
    Window       time.Duration
    EnableAt     int
    DisableBelow int

    TTL         time.Duration
    IdleTimeout time.Duration

    FallbackOnCacheGetError bool
    CacheGetRetryDelay      time.Duration
}
```

| Field | Zero value |
| --- | --- |
| `Window` | Frequency measurement is unnecessary when both frequency restrictions are disabled. |
| `EnableAt` | Equivalent to `1`, enabling caching on the first call. |
| `DisableBelow` | No deactivation based on frequency. |
| `TTL` | No maximum cached value age. |
| `IdleTimeout` | No idle expiration. |
| `FallbackOnCacheGetError` | Return the failed getter's result and error. |
| `CacheGetRetryDelay` | Permit a new attempt on the next eligible call. |

`Options{}` provides permanent lazy caching of a successful value until an
explicit control operation invalidates or closes the cache, if one is
available. When the effective `EnableAt` is `1` and `DisableBelow` is `0`,
activation is
unconditional on the first call and frequency bookkeeping can be omitted,
regardless of the value of `Window`.

Fallback and retry options have no effect when the wrapper's getter cannot
return an error or when a separate `CacheGet` is omitted.

Frequency thresholds represent numbers of calls within a sliding window.
Caching is enabled when the count reaches or exceeds `EnableAt` and is disabled
when the count falls below a positive `DisableBelow`. Calls are measured at
their start.

The public method `Options.Validate() error` validates the configuration and
returns nil on success. It does not modify the configuration.

- All count and duration fields must be nonnegative.
- `DisableBelow` must be less than or equal to the effective `EnableAt`. Equal
  thresholds are permitted.
- `Window` must be positive when the effective `EnableAt` exceeds `1` or
  `DisableBelow` is positive.
- A positive `CacheGetRetryDelay` requires `FallbackOnCacheGetError`.

## Value lifetime and idle expiration

`TTL` is measured from the time a successful value is stored in the cache.
Subsequent accesses leave its absolute expiration time unchanged.
For any applicable deadline, the value is expired when the current time reaches
or passes that deadline.

The start of the idle interval depends on the wrapper form.

- For `Wrap` and `WrapErr` and their controlled variants, `IdleTimeout` is
  measured from the last successful assignment of the cached value to a consumer,
  including its initial retrieval.
- For `WrapResource` and `WrapResourceErr` and their controlled variants,
  `IdleTimeout` is measured from the completion of the last outstanding borrow.
  A cached resource with outstanding borrows is considered in use and has no
  idle deadline. The idle interval starts again when the last borrow is completed.

TTL and frequency deactivation apply independently of the idle interval and
outstanding borrows. An invalidated resource is released in accordance with
the resource borrowing contract.

When completing the last borrow of an active resource, the wrapper evaluates
TTL and frequency deactivation before starting a new idle interval. Completing
a borrow of a retired resource can trigger its release without affecting the
current cache or its timer.

## Call frequency measurement

When frequency measurement is required, it uses an exact sliding window. At
time `t`, the window contains calls whose registration times are in
`(t - Window, t]`. A call exactly `Window` old has left the window. The
registration point is at wrapper entry, when its short state operation orders
the call with respect to other concurrent calls. Elapsed time is measured
using a monotonic clock.

- When frequency measurement is required, every call to the returned wrapper
  before it enters the closed mode contributes one observation, including cache
  hits, fallback calls, and calls that fail. Internal getter calls, cleanup
  callbacks, borrow completion functions, and control operations contribute no
  separate observations. Closed wrappers no longer track calls.
- The effective activation threshold `EnableAt` is the maximum number of
  recent call timestamps retained in a circular buffer. Since `DisableBelow`
  is at most that threshold, the age of the relevant timestamp determines
  whether either threshold is satisfied. Both threshold checks remain exact
  even when the actual number of calls exceeds the buffer's capacity.
- Registering a call and checking either threshold take constant time. The
  buffer requires storage proportional to `EnableAt`, independent of the
  actual call frequency.
- For a positive deactivation threshold, while there are enough calls in the
  window, the deactivation deadline is the timestamp of the `DisableBelow`-th
  most recent call plus `Window`. If no further calls occur, the frequency
  falls below the threshold at that deadline. It participates in choosing the
  earliest expiration deadline for the wrapper's timer.

## Cache modes and transitions

Caching mode is distinct from the presence of a cached value. Each wrapper
starts disabled and enables caching when the activation threshold is met.
The call that reaches the threshold uses the cache-enabled path. A controlled
wrapper can enter a terminal closed mode through `Control.Close()`.

| Mode | Cache state | Behavior on a call |
| --- | --- | --- |
| Disabled | No active value | Invoke the original getter. |
| Enabled | Valid value | Return the cached value. |
| Enabled | No value and no pending fill or retry delay | Fill using `CacheGet`, or the original getter if `CacheGet` is omitted. |
| Enabled | Fill in progress | Join the concurrent fill. |
| Enabled | No value, retry delay in effect | Invoke the original getter without caching its result. |
| Closed | No active value | Invoke the original getter without frequency tracking or caching. |

An open wrapper evaluates frequency deactivation and value expiration before
registering the current call. It then records the call and evaluates the
activation threshold if caching is disabled. The checks, logical invalidation,
and call registration are state operations completed before invoking any user
callback for that call. This ordering prevents a new call from extending the
lifetime of a value that should already have been invalidated, even if a timer
callback is delayed, and ensures that callback panics cannot skip observations.

When the frequency falls below a positive `DisableBelow`, caching is disabled
and the active cached value is invalidated. When TTL or idle expiration occurs,
the value is invalidated while the caching mode remains enabled if the frequency
still satisfies the deactivation threshold. The next eligible call fills the
cache without having to reach the activation threshold again. A failed fill
does not itself change the caching mode.

Frequency-based transitions, TTL, and idle expiration preserve the recent call
history. Its contents age out according to the sliding window. Manual
invalidation also preserves that history, while closure discards it.

In the absence of a cached value, a timer is unnecessary for tracking the mode
alone. The mode is re-evaluated at the next call or at the completion of an
in-progress fill, before that fill can publish a value. Disabling caching when
no value exists still ends the generation. A closed wrapper cannot reactivate.

## Concurrent fills and cache generations

Each transition from disabled to enabled starts a new cache generation.
Frequency deactivation ends that generation. TTL and idle expiration
invalidate its value while leaving the generation active. Manual invalidation
ends the current generation and starts a successor if the mode remains enabled.
Closure ends the current generation permanently.

- At most one cache fill is in progress within the active generation.
  Concurrent calls in that generation join the same fill and observe the same
  getter outcome. The first participating call invokes the cache getter in
  its own goroutine in response to demand.
- When a generation ends, its ongoing fill continues for the callers already
  participating in it. A new generation can start its own fill while an
  earlier generation's fill remains in progress.
- Calls that invoke the original getter in disabled or closed mode run
  independently. Their results remain uncached even if a new generation starts
  before they complete.
- User-provided getters and release callbacks execute outside the wrapper's
  internal state locks. Calls to the original getter can run concurrently,
  fills from different generations can overlap, and cleanup of a retired value
  can overlap operations involving other values. Callbacks must be safe for
  these cases.

When a fill completes, the wrapper evaluates the current frequency and
generation before publishing the result.

| Outcome | Behavior |
| --- | --- |
| Success in the active generation | Store the value and return it to the participating callers. |
| Success in an ended generation | Return the value to its original participants as a retired value, without storing it in the current cache. |
| Failure | Apply the agreed error policy to the participants of that fill. |

Only a fill belonging to the current active generation can publish a cached
value. An earlier fill cannot overwrite the value of a later generation.
The TTL of a stored value starts when it is published.

The outcome of a shared fill is assigned to its participants when the fill
completes. Delivery may occur later if a participant's goroutine is delayed.
An assignment made while a value is valid represents an acquisition at that
time and is already complete for the purposes of expiration. An
explicitly retired fill result is assigned only to its original participants.
New calls can never join a completed or ended generation's fill to acquire an
invalidated value.

For resource wrappers, borrows for all participants of a successful fill are
accounted for before the result becomes available to them. Each participant
receives its own completion function. A successful result from an ended
generation is already retired and follows the same borrowing and release
contract as any other invalidated resource. If `Release` is configured, an
invalidated cache-owned value is released exactly once after all its borrows
have completed.

The shared fill outcome is distinct from any subsequent per-caller fallback
invocation or cleanup callback. Such callbacks retain their own error and panic
behavior as specified in this document.

Errors from ended generations affect only those generations' participants.
They cannot modify the current cache state or its retry deadline. A retry
deadline established by a failure in the active generation is preserved across
mode transitions and manual invalidation until it expires or the wrapper closes.

## Manual cache control

The control operations participate in the same synchronized cache state as
normal wrapper calls, borrow completions, and timer callbacks. They apply the
same invalidation and ownership rules, including the single release claim per
entry.

### Invalidate

`Control.Invalidate()` removes the current cached value from lookup and ends
any active generation, including an in-progress fill that has yet to produce a
value. If frequency deactivation is already due, it takes effect when the
operation evaluates the current mode. If caching remains enabled, a new empty
generation starts immediately. The next eligible wrapper call fills it in
response to demand.

Manual invalidation preserves the call history, the enabled or disabled mode
after any due frequency deactivation, and any active retry deadline. It cancels
the previous entry's pending expiration timer. Repeated invalidation cannot
release the same entry more than once. Invalidation of a closed wrapper is a
no-op.

### Close

`Control.Close()` permanently moves the wrapper to the closed mode. It ends the
active generation, invalidates the current entry, clears the frequency history
and retry deadline, and cancels pending expiration. It is idempotent and can be
called when the cache is already disabled, empty, or closed. Calls to the
wrapper after closure invoke the original getter independently, without using
`CacheGet`, recording call frequency, or caching any result.

### Logical invalidation and physical release

Both operations complete their logical state changes synchronously. When either
returns, a new wrapper call cannot acquire the invalidated entry or join the
ended generation's fill. Calls that were already assigned a value or had
already joined a fill continue according to the existing generation and
borrowing contracts.

`Invalidate` and `Close` do not invoke getters, revoke outstanding borrows, or
cancel a running getter. They register any resulting retirement work before
returning. If a configured `Release` is immediately eligible, the operation
schedules its invocation asynchronously, outside the state lock. It does not
wait for that invocation, for outstanding borrows, or for in-progress fills.
Release of a resource that becomes eligible later follows the usual borrowing
contract. The release claim prevents duplicate work even if a timer, control
operation, and borrow completion race. Manual control requires no additional
expiration timer or permanently running goroutine.

### Wait

For controlled wrappers, every automatic or manual retirement of an entry and
every ending of a generation with an unfinished fill registers its unresolved
work atomically with the corresponding state change. A successful result of an
already tracked ended fill continues the same retirement record. The transition
from its pending fill to its retired value must be atomic, without any gap in
which the work appears complete before the new value and its borrows have been
registered.

`Control.Wait(ctx)` takes a snapshot of all unresolved retirement work
registered by the time of its synchronized state check. It waits for the
completion of that snapshot without holding the wrapper's state lock.
The snapshot includes the following work.

- Invalidated entries that still have outstanding borrows, pending release
  callbacks, or release callbacks in progress.
- Fills of ended generations whose outcome has yet to be finalized, including
  fills ended by frequency deactivation, manual invalidation, or closure. A
  successful result of such a fill and its subsequent borrowing and release
  remain part of the same retirement work. A failed or abnormally terminated
  fill completes its retirement work when its shared outcome is finalized.

A retired entry's work completes when its outstanding borrows have been
completed, its configured `Release` invocation has finished (normally or
abnormally), and the wrapper has relinquished its ownership references. If
`Release` is omitted, there is no callback to wait for. For non-resource
wrappers, values assigned to consumers can still be in use after retirement
work completes, subject to their release contract.

`Wait` captures work that has already been retired. It does not independently
invalidate a current entry or end an active generation, even if an expiration
callback is delayed. Retirement work registered after its snapshot is excluded,
except for the continuation of an already included fill. Cached values and fills
that remain active at the snapshot point, independent uncached getter calls,
and per-caller fallback invocations are outside the wait. `Wait` only observes
completion. It invokes neither getters nor release callbacks.

Call `Invalidate()` before `Wait(ctx)` to wait for retirement work while allowing
subsequent generations to serve new calls. Call `Close()` before `Wait(ctx)` to
wait for the entire outstanding cache-owned workload. Once closed, future
wrapper calls cannot create new cache-owned work. If the operations are invoked
concurrently, the snapshot contains whichever retirements were registered by
its own state operation.

For example, generation A can be ended by `Invalidate` while its fill is still
running. A wait started at that point includes A. Generation B may fill and
retire after the snapshot, independently of the wait. If A later succeeds,
its assigned borrows and release must complete before the wait succeeds,
regardless of B's state.

Each `Wait` invocation has an independent snapshot. It returns nil once that
snapshot completes, including when it was already empty. If the context ends
while the snapshot is still incomplete, it returns `ctx.Err()`. If completion
and cancellation race, an observed completed snapshot takes precedence.
Cancellation stops only the wait, so cleanup continues and another `Wait`
invocation can be made with a fresh context. A successful wait guarantees the
end of the included library-managed work and the completion of applicable
release invocations. Resource-specific cleanup errors remain the callback's
responsibility, and the timing of garbage collection is independent of `Wait`.
If a release callback starts its own asynchronous cleanup and returns, that
work is outside the wait unless the callback itself waits for its completion.

Completed retirement work must be removed from wait tracking without retaining
its value or completed fill. Multiple concurrent waits and canceled waits must
preserve independent progress. Wait tracking needs no additional scheduled
timer or dedicated goroutine. Constructors without control handles need no
bookkeeping solely for `Wait`.

A callback must avoid synchronously waiting on a snapshot that includes its own
unfinished work. Such a dependency cannot complete until the callback exits.

## Panics and abnormal goroutine exit

Panics in user callbacks retain Go's panic semantics. The wrapper must preserve
its internal consistency and allow subsequent calls if the application recovers.

- A panic in the original getter during an uncached or fallback call propagates
  to the caller. The call still contributes its frequency observation when
  frequency measurement is active.
- A panic during a shared cache fill ends that fill, unblocks its participants,
  and propagates the same panic value in each participant's goroutine. This
  also applies when the original getter is used for a cache fill.
- A panicking fill publishes no cached value, establishes no retry delay, and
  triggers no error fallback. A subsequent eligible call can start another
  fill. The getter is responsible for any resources created before it panics.
- Before invoking `Release`, the wrapper removes the invalidated value from
  lookup and claims its one allowed release invocation. A panic in `Release`
  propagates in the goroutine executing it, including a timer or asynchronous
  manual release goroutine. The release is never retried, and the panic cannot
  corrupt other cache states, strand fill participants, or permit a duplicate
  release invocation. Completion bookkeeping for retirement work must also run
  on abnormal exit so that `Wait` can observe the invocation's completion.

Any borrow that is reserved for a call but cannot be delivered because the
call terminates abnormally must be completed internally. The completion
function records completion before invoking any release callback, so a panic
or `Goexit` in that callback cannot cause a subsequent call to the completion
function to decrement the same borrow again.

The panic contract includes `panic(nil)` under both current Go behavior and
legacy compatibility behavior. A shared fill terminated through
`runtime.Goexit` must restore the wrapper's state and unblock its participants,
propagating `Goexit` in each participant's goroutine. An uncached getter or a
release callback that calls `Goexit` retains the ordinary behavior of that
operation in its executing goroutine. A release callback's abnormal exit must
leave other callers able to complete a fill or start a new one. In particular,
it must never leave a fill marked in progress that will never execute.

An unrecovered panic in a release callback executed by a timer or asynchronous
manual release goroutine follows Go's ordinary process-termination behavior.
`Wait` does not convert callback panics into returned errors or intercept their
propagation.

## Lifetime and callback boundaries

- The wrapper's timer actively handles configured expiration conditions. A
  controlled wrapper additionally supports manual invalidation and closure.
  When all expiration conditions are disabled and no control operation is
  applied, a cached value remains owned by the wrapper for its lifetime and no
  expiration-driven `Release` is scheduled. Discarding a wrapper or control
  handle does not guarantee invocation of its release callback. Use closure
  followed by a successful wait when deterministic completion of cache-owned
  work is required.
- The number of current cached values is at most one per wrapper. Retired
  resources can remain outstanding as long as consumers retain their borrows,
  and fills from ended generations can remain outstanding until their getters
  complete.
- The wrapper has no separate cancellation or execution timeout for a user
  callback. The application controls deadlines and cancellation within its
  getter and release implementations. Participants of an in-progress fill
  wait for its outcome, while a later generation can start independently.
- A cache getter must avoid directly or indirectly waiting on another call
  that joins its own in-progress fill. Such a dependency cannot complete until
  the getter itself completes.

## Acceptance criteria and verification

The implementation must be verified against the following observable behavior.

| Area | Required verification |
| --- | --- |
| Construction and options | All eight constructors infer `T`, support omitted and populated hooks, and validate arguments before invoking a getter. Invalid configuration is rejected as specified and validation leaves options unchanged. Controlled constructors return a handle bound to their own wrapper and preserve the corresponding wrapper signature. |
| Default cache | `Options{}` performs lazy, permanent caching after the first successful result. Values of zero or nil are cached successfully. |
| Frequency boundaries | With `Window = 10s`, `EnableAt = 5`, and `DisableBelow = 3`, calls at seconds 0 through 4 activate on the fifth call, assuming an immediate successful fill. Without further calls, deactivation is due at second 12. A new call exactly at second 12 observes deactivation before registering itself. |
| Frequency bookkeeping | When frequency measurement is required, each wrapper call contributes once. Exact threshold results are preserved when more than the effective `EnableAt` calls fall within the window, without storing additional call timestamps. A zero deactivation threshold prevents frequency-based deactivation. |
| Active expiration | TTL and idle expiration invalidate values without further wrapper calls. Delayed timer callbacks, coincident deadlines, updates to idle and frequency deadlines, and callbacks for earlier entries cannot assign an expired entry to a new consumer or invalidate a valid replacement. |
| Basic idle expiration | Each cached acquisition updates the idle deadline. The original TTL deadline remains unchanged. |
| Resource idle expiration | A borrowed resource has no idle deadline. Completing the last outstanding borrow starts its idle interval. TTL and frequency can still retire a borrowed resource. |
| Hooks and ownership | Cold and fallback calls use the original getter. A separate `CacheGet` is used for fills and refreshes when configured. A configured `Release` is invoked exactly once per invalidated cache-owned value when eligible, including retired successful fill results. |
| Borrowing | Successful resource calls return a callable completion function. Uncached and fallback completion functions are no-ops, error results supply nil, and completing a borrow repeatedly or concurrently cannot affect its count more than once. |
| Concurrent acquisition | Cold calls execute independently. Hot calls in the same generation share a fill, including its error or panic outcome. All successful resource participants have borrows reserved before result delivery. |
| Expiration during delivery | A timer can invalidate a result while an already assigned participant has yet to resume. Its reserved borrow protects the resource until completion, and new calls cannot acquire the retired value. |
| Callback isolation | A blocked getter or release of an earlier resource does not hold the wrapper's state lock or block a new generation from progressing. |
| Generation transitions | An ended generation's ongoing fill cannot publish a value or alter a later generation, including when its last call ages out while the fill is in progress and no cached value has a timer. Its original participants receive its outcome, and its successful resource remains usable by its borrowers until completion. |
| Manual invalidation | Invalidation preserves frequency history and retry delay, ends the enabled generation even with an in-progress fill and no cached value, creates an empty successor when enabled, and prevents old results from affecting the successor. It does not count as a wrapper call or refresh on its own. |
| Manual closure | Closing ends the active generation, invalidates the current entry, stops expiration, and permanently disables caching and frequency bookkeeping. Closure itself invokes no getter. Subsequent wrapper calls use the original getter, repeated closure is safe, and invalidation after closure is a no-op. |
| Asynchronous control cleanup | With a blocked `Release` callback, `Invalidate` and `Close` return after logical retirement, and a wait remains pending. Concurrent timer and control invalidations and borrow completions claim release exactly once. |
| Wait snapshot | A wait after invalidation includes earlier retired entries and ended fills through successful retired results and their borrows. Retirement registration and the transition from an ended fill to its retired result are atomic. Current values and later independent retirements are excluded, even if the wait is still pending. Waiting alone does not force an overdue timer's pending invalidation. |
| Wait after closure | A wait after closure covers every outstanding cache-owned resource and earlier fill through disposal, including previously retired generations. Uncached or fallback getter calls after or before closure are not awaited. |
| Wait cancellation and concurrency | Empty or completed snapshots succeed, pending snapshots respect context cancellation and deadlines, cleanup continues, and repeat and concurrent waits observe their own snapshots. Invalid control handles and nil contexts are rejected as specified. |
| Wait completion | Wait observes release invocation completion even on abnormal exit, without duplicating release, retaining completed entries, or reporting resource-specific cleanup errors. Retired resources with unfinished borrows or fills still in progress remain pending. |
| Error and retry policy | Direct errors are preserved. Failed fills remain uncached. Configured fallback invokes the original getter per participant, respects the retry delay across mode transitions, and creates no separate retry timer. Errors from ended generations cannot extend the current retry deadline. |
| Panics and abnormal exits | Direct and shared getter panics, including legacy nil panics, and `Goexit` preserve the stated propagation behavior. Fills that complete normally or abnormally unblock their participants. Release panics leave state consistent and cannot strand a fill, leak an undelivered borrow, or cause repeated release. |
| Instance independence | Separate wrappers maintain independent frequency history, values, generation state, and timer state. Control operations and waits affect only their associated wrapper. |

Use deterministic time-based tests where practical, and include concurrent
tests with the race detector. Verify fatal, unrecovered timer and asynchronous
manual release callback panics in an isolated test process.

Benchmarks must cover disabled caching, cached hits, fills and refreshes,
resource borrowing, concurrent calls, and the overhead of controlled wrappers.
Compare duration and allocation overhead with direct getter calls. Verify
bounded frequency history, at most one scheduled timer per wrapper, and the
absence of a persistent goroutine per wrapper. Record the Go toolchain and platform used for measurements. The minimum
supported Go version will be confirmed by implementation and compatibility tests.
