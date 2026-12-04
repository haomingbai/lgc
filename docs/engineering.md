# Engineering Guide

This document defines the local quality gates, coverage policy, and repository
structure conventions for LGC.

## Build and test

Building requires Go 1.22 or newer. The Makefile wraps the commands used by CI:

| Target | What it does |
|---|---|
| `make build` | Builds `./cmd/lgc` into `./lgc` |
| `make test` | Runs `go test ./...` |
| `make race` | Runs `go test -race ./...` |
| `make vet` | Runs `go vet ./...` |
| `make fmt` | Fails when any Go file is not `gofmt`-clean |
| `make check` | Runs formatting, vet, and tests |
| `make coverage` | Runs tests with a count profile and prints statement and branch coverage |
| `make branch-coverage` | Prints branch coverage with the uncovered outcomes listed |
| `make branch-gate` | Fails when branch coverage is below the CI threshold |

CI runs the formatting check, `go vet`, the race-enabled test suite, coverage
reporting, and the branch gate on every push to `main` and every pull request.
Two Go versions are tested: the module's minimum (`1.22.x`) and the current
stable release. The branch gate is 90%, below the current repository level so
that unrelated refactors can land without churn, but high enough to catch a
real regression.

## Coverage policy

Statement coverage comes from Go's own profile. Branch coverage is measured by
[`tools/branchcover`](../tools/branchcover), a small AST-based reader of the
same profile. It counts an outcome as covered when at least one basic block
inside that outcome executed:

- each arm of an `if`, including an implicit else measured as
  `condition evaluations - then entries`;
- each `case` and `default` clause of a `switch` or type switch;
- each `case` and `default` clause of a `select`;
- the body of every `for` or `range` loop.

Known limits, by design:

- `&&` and `||` operands are not separate coverage points. The profile keeps a
  whole condition in one basic block.
- A loop's zero-iteration path is not distinguishable from its body in a block
  profile, so only the loop body is counted.
- A `switch` with no `default` has no measurable "no case matched" outcome.
- Test files and the `tools/` development package are excluded from the
  measured set.

The tool merges the duplicate block sections that `go test ./...` writes for
multiple test binaries by summing their counts. This is what makes a single
repository-wide profile usable.

When adding a behavior, add a test that reaches both its success and failure
outcomes. Do not add assertions-free tests solely to raise a number: a branch is
covered only when the test verifies the behavior that branch produces.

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
