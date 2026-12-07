# Unit Tests

The test tree has two layers: package-level tests that exercise the
implementation, and two category suites that provide a shared harness for
cross-package functional and regression cases.

```text
tests/unit/
  functional/   functional unit-test suite (harness wired; no cases yet)
  regression/   regression unit-test suite (harness wired; no cases yet)

cmd/internal/arguments/        argument grammar and option precedence
cmd/internal/configuration/    configuration loading, validation, secrets
cmd/internal/resources/        provider registry and resource generation
cmd/internal/executor/         command execution, rendering, exit mapping
cmd/lgc/                       end-to-end CLI test against a fake server

lib/captcha/                   shared answer normalization
lib/config/                    runtime configuration parsing and catalogs
lib/judge/                     record parsing, reduction, polling
lib/problem/                   problem rendering
lib/session/                   login flow, snapshot codec, request policy
lib/submission/                construction, encoding, CAPTCHA branch

plugin/captcha/command/        external-command solver and isolation
plugin/captcha/multimodal/     multimodal model client and retries
plugin/captcha/ocr/            OCR API client and retries
plugin/problem/http/           problem HTTP loader
plugin/sessionstore/file/      atomic local snapshot storage
```

The package tests use fake HTTP servers, test doubles, and temporary
directories; they do not contact Luogu. The end-to-end CLI test covers
configuration writing, login, an anonymous problem fetch, the submission
CAPTCHA branch and retry wiring, judge polling with timeout and no-wait
contracts, command-line precedence, and file, string, and standard-input source
modes.

The `functional` and `regression` suites are intentionally empty shells. They
execute the shared harness in `internal/testsuite` and contain no cases yet;
product behavior is currently covered by the package-level tests above.

Coverage is measured across the whole module while running the unit-test
categories:

```sh
go test ./...
go test ./tests/unit/...
go test ./tests/unit/functional
go test ./tests/unit/regression
make coverage        # statement coverage plus branch-body coverage
make branch-gate     # enforce the CI branch threshold
```

`make coverage` uses a count profile for statement coverage and
[gobco](https://github.com/rillig/gobco) for branch coverage. See
[`docs/engineering.md`](../../docs/engineering.md) for the metric definition,
the gobco limitations, and the build-tag workaround. Live upstream verification
is not part of the checked-in test tree. The
release was manually verified on 2026-12-04 for password login with the
multimodal CAPTCHA provider, anonymous problem JSON fetch, and a `P1001` C++20
O2 submission reaching `Accepted 10/10`; the account and record ID are omitted.
