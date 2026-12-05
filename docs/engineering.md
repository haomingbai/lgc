# Engineering Guide

This document defines the local quality gates, coverage policy, and repository
structure conventions for LGC.

## Build and test

Building requires Go 1.22 or newer. The Makefile wraps the commands used by CI:

| Target | What it does |
|---|---|
| `make build` | Builds `./cmd/lgc` into `./lgc` (supports `VERSION=...` override via `-ldflags -X`) |
| `make test` | Runs `go test ./...` |
| `make race` | Runs `go test -race ./...` |
| `make vet` | Runs `go vet ./...` |
| `make fmt` | Fails when any Go file is not `gofmt`-clean |
| `make check` | Runs formatting, vet, and tests |
| `make statement-coverage` | Runs tests with a count profile and prints statement coverage |
| `make coverage` | Runs statement coverage and gobco branch coverage |
| `make coverage-summary` | Writes the combined statement/branch Markdown report and applies the branch gate |
| `make branch-coverage` | Prints branch coverage per package with uncovered conditions listed |
| `make branch-gate` | Fails when gobco branch coverage is below the CI threshold |

CI runs the formatting check and `go vet` once, then builds and runs the
race-enabled test suite on Linux with both Go versions: the module's minimum
(`1.22.x`) and the current stable release. macOS runs the suite with the
stable release because race-enabled Go 1.22 test binaries fail at startup on
current macOS runners. A separate matrix cross-compiles the CLI for Linux,
macOS, and Windows on `amd64` and `arm64` and uploads each binary as a build
artifact. Windows binaries are compile checked; the behavioral suite runs on
Linux and macOS because several tests assert Unix permission bits and execute
a `/bin/sh` helper.

The coverage job runs on Linux and writes `coverage/coverage-summary.md` with
statement coverage from Go's profile and branch coverage from gobco. The
report is appended to the GitHub Actions job summary and uploaded with
`coverage.out`. The branch gate is 90%, below the current repository level so
that unrelated refactors can land without churn, but high enough to catch a
real regression.

Pushing a `v*` tag after all jobs pass creates a GitHub release with generated
notes. The release carries no binary assets: GitHub attaches the generated
source tarball and zip for the tag automatically, and the cross-compiled
binaries remain CI build artifacts.

## Coverage policy

Statement coverage comes from Go's own profile. Branch coverage comes from
[gobco](https://github.com/rillig/gobco), pinned to `v1.3.4` in `go.mod` and
kept as a development dependency by [`tools/tools.go`](../tools/tools.go). The
Go project's [branch-coverage proposal](https://github.com/golang/go/issues/70306)
cites gobco as the existing prior art, and the curated
[Awesome Code Coverage](https://github.com/myzhan/awesome-code-coverage) list
marks it as the Go tool that supports branch coverage. Those references are why
this repository uses it instead of maintaining a bespoke analyzer.

gobco instruments conditions and counts each true and false outcome as one
branch point. A condition that is only ever true leaves its false outcome
uncovered. This catches short-circuit decisions that a block profile cannot
distinguish, including `&&`, `||`, and comparisons.

Known limits:

- gobco does not instrument `select` statements. `make statement-coverage`
  still exercises those paths, but they are absent from the branch percentage.
- gobco reports conditions, not unused functions; statement coverage remains
  the check for dead code.
- gobco v1.3.4 parses every file in a package directory without honouring
  build constraints. A package with `file_unix.go` and `file_other.go` variants
  panics with a redeclaration error. [`tools/gobco-coverage.sh`](../tools/gobco-coverage.sh)
  stages a copy of the module, removes the files the current `GOOS`/`GOARCH`
  would not build, and runs gobco per package in that copy.
- gobco handles one package per invocation and exits zero even when
  conditions are uncovered. The wrapper aggregates the per-package
  `Branch coverage` lines and applies the threshold itself.
- Test files and the `tools/` development package are excluded from the
  measured statement set. gobco only instruments production files.

When adding a behavior, add a test that reaches both its success and failure
outcomes. Do not add assertions-free tests solely to raise a number: an outcome
is covered only when the test verifies the behavior that outcome produces.

## Repository conventions

- Every Go file stays below 500 lines. Split by responsibility, not by line
  count alone, and keep the package boundary unchanged when splitting.
- Every package with production behavior has behavioral tests in the same
  package. Tests may use unexported helpers; use `httptest` and temporary
  directories instead of live network or user state.
- One package's tests must not depend on another package's test internals.
- Errors use the stable categories in `lib/domain`; exit codes derive from
  those categories, never from error strings.
- No test may require credentials, a Luogu account, or network access.

## Continuous integration

[`.github/workflows/ci.yml`](../.github/workflows/ci.yml) is the authoritative
gate. A change is not complete until the same commands pass locally. The
`coverage.out` file is a local artifact and is ignored by Git.
