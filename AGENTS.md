# Repository guidance

`adaptivecache` is an independent Go library maintained at
`github.com/zhunkoff/adaptivecache`. It aims to provide generic function-result
caching that reacts to the frequency of calls. The root Go module and package
name are `github.com/zhunkoff/adaptivecache` and `adaptivecache`.

Read `AGENTS.local.md` at the repository root if it exists. Keep
machine-specific instructions there. Git ignores that file.

## Design and implementation

- Treat planned capabilities in the README as goals until their contracts are
  agreed. Distinguish design proposals and unresolved questions from supported
  behavior.
- Prefer a small public API and the Go standard library. Avoid unnecessary
  dependencies and abstractions.
- Document exported types and functions in English. Keep public behavior,
  examples, and the README consistent with the implementation.
- Define the semantics of frequency measurement, threshold boundaries, TTL,
  idle expiration, concurrent cache fills and refreshes, and error handling
  explicitly before relying on them. Consider zero values, nil results, and
  changes in call frequency.
- Keep changes focused and preserve documented public API contracts. Document
  changes affecting compatibility, including changes to the minimum Go version.

## Issues and pull requests

- Write issue and PR titles, descriptions, and public repository documentation
  in English by default. Use another language when the user requests it.
- Read and follow the relevant [task form](.github/ISSUE_TEMPLATE/task.yml),
  [bug report form](.github/ISSUE_TEMPLATE/bug_report.yml), or
  [pull request template](.github/pull_request_template.md), including when
  creating an issue or PR through a CLI or API.
- Check existing issues for duplicates. Describe the goal, agreed scope,
  verifiable acceptance criteria, and any open design questions.
- Prefer the official `gh` CLI for GitHub operations. Verify the repository from
  its remote and use `--repo zhunkoff/adaptivecache` where supported.
- Describe the resulting behavior and validation in pull requests. Use
  `Closes #N` when the PR completes an issue or `Refs #N` for partial work.
- Read back newly created or updated GitHub issues and PRs to verify the result.

## Verification

Run `gofmt` on changed Go files. Use the standard Go development commands from
the repository root.

```sh
go test ./...
go test -race ./...
go vet ./...
go mod tidy -diff
```

- Use focused tests for exported behavior, time and threshold boundaries, errors,
  and concurrent access. Prefer deterministic time-based tests where practical.
- Use benchmarks when evaluating overhead or performance-sensitive changes,
  including low and high call frequencies and concurrent callers.
- Check documentation links, examples, and correspondence with the public API.
- Report checks actually performed and their results. Identify environment
  failures and checks that remain pending.

## Repository hygiene and license

- Keep credentials, private configuration, local agent notes, editor files,
  generated binaries, coverage outputs, profiles, and scratch files out of Git.
  Use the ignored `.local/` directory for local scratch work.
- Preserve attribution to Sergey Zhunkov and the [MIT License](LICENSE).
