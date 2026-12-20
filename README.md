# adaptivecache

Adaptive, concurrency-safe function result caching for Go with generics,
configurable call frequency thresholds, TTL, and idle expiration.

## Overview

`adaptivecache` is a Go library for functions whose results can be temporarily
reused when call frequency increases. It helps reduce the load on expensive
computations, databases, and external services while allowing fresh reads when
demand is low.

The intended API wraps zero-argument functions returning either `T` or
`(T, error)`. Basic wrappers preserve the getter's signature, while resource
wrappers return a value together with a function that completes its borrow.
Each wrapper tracks its own call frequency and manages its cached value.

## Planned behavior

- Invoke the original function at low call frequencies.
- Enable caching when the configured activation threshold is reached.
- Disable caching when the call frequency falls below a separate deactivation
  threshold.
- Support configurable value expiration (TTL) and idle expiration with active
  eviction.
- Support optional callbacks for obtaining and releasing cache-owned values.
- Support borrowing cached resources and releasing them after use.
- Support explicit cache invalidation, closure, and context-aware waiting for
  retired resources through optional control handles.
- Support configurable fallback and retry delay after a cache-specific getter
  fails.
- Support concurrent callers and coordinate cache fills and refreshes.
- Support permanent lazy caching through configuration.

Typical use cases include shared statistics, configuration reads, and expensive
computations with variable demand.

## Project status

The repository is in the design stage. The agreed public API, behavior, and
implementation acceptance criteria are specified in [DESIGN.md](DESIGN.md).
Implementation and compatibility testing are pending.

The module path is `github.com/zhunkoff/adaptivecache`. The initial Go version
in `go.mod` is 1.18, the first version with generics. The minimum supported
version will be confirmed during implementation and compatibility testing.

## Development

Run the following checks from the repository root with a current Go toolchain.

```sh
go test ./...
go test -race ./...
go vet ./...
```

## License

Released under the [MIT License](LICENSE).
