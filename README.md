# LGC

LGC is a Go command-line client for Luogu. It authenticates through the Luogu
web login flow, fetches problem statements, submits source code, and observes
the judge result. It targets both interactive command-line use and LLM-driven
workflows that need to test code against real problems rather than only local
unit tests.

The implemented workflow is:

1. Authenticate with the selected CAPTCHA solver and save a versioned session
   snapshot.
2. Fetch problem metadata and statement content anonymously or with a saved
   session.
3. Refresh Luogu's runtime configuration for route templates, language IDs,
   O2 capability, and record statuses.
4. Build and submit source code, then receive a record ID.
5. Poll the judge record until it is terminal or the observation deadline
   expires.
6. Return a machine-readable verdict, diagnostics, and test progress.

Pushed record updates are deferred in this release. Polling is the only
observation path, and `plugins.record_update` must be left empty.

## Project status

The project is implemented as a working Go CLI (version `0.2.0-dev`). The
commands `login`, `logout`, `submit`, `problem`, `config init|show|path`,
`help`, and `version` are implemented; the command pipeline contains no
not-implemented stubs.

The implementation was verified live on 2026-12-04: password login with the
multimodal CAPTCHA provider, anonymous problem JSON fetch, and a `P1001` C++20
O2 submission reaching `Accepted 10/10`. The verification account and record
ID are intentionally omitted.

CAPTCHA recognition makes no local hardware assumption. The generated
configuration selects the remote multimodal provider, which sends one image to
a configured API. The generic command provider remains available for a
user-supplied executable or custom model; no local recognition model is
bundled. Provider details are in
[the CAPTCHA provider design](docs/design/plugin/captcha.md).

## Quick start

Building requires Go 1.22 or newer.

```sh
go build -o lgc ./cmd/lgc
./lgc config init
```

`config init` writes the per-user configuration file and refuses to overwrite
an existing file unless `--force` is given. The location follows the platform
convention:

| Platform | Configuration file | Session snapshots |
|---|---|---|
| Linux / Unix | `$XDG_CONFIG_HOME/lgc/config.json`, or `~/.config/lgc/config.json` when unset | `$XDG_STATE_HOME/lgc/sessions`, or `~/.local/state/lgc/sessions` when unset |
| macOS | `~/Library/Application Support/lgc/config.json` | `~/Library/Application Support/lgc/sessions` |
| Windows | `%AppData%\lgc\config.json` | `%LOCALAPPDATA%\lgc\sessions` (falls back to `%USERPROFILE%\AppData\Local` or `%AppData%`) |

Relative `XDG_CONFIG_HOME`/`XDG_STATE_HOME` values are ignored, as required by
the XDG Base Directory specification. `lgc config path` prints the resolved
configuration path. On Unix, configuration files and session directories are
created with owner-only permissions. On Windows, the per-user AppData profile
ACL is the effective boundary; `os.Chmod` semantics are limited.

With the generated multimodal default, provide the password and the CAPTCHA API
credential through environment variables, then log in:

```sh
export LGC_PASSWORD='<password>'
export LGC_CAPTCHA_API_KEY='<api-key>'
./lgc login --account '<account>'
```

Alternatively, place the key directly in
`plugin_config.lgc.captcha.multimodal.api_key` in `config.json`; a literal key
takes precedence over `api_key_ref`, and `lgc config show` still redacts it.

The generic command provider can invoke a user-supplied executable for a local
or custom recognition service. It receives the challenge image path and must
print one answer. Configure it explicitly; no executable or model is bundled:

```sh
./lgc login --account '<account>' \
  --captcha-provider lgc.captcha.command \
  --captcha-command '<executable>' \
  --captcha-arg '{image}'
```

`--captcha-arg` is repeatable and must contain exactly one `{image}`
placeholder. Add `env_allowlist` in the configuration if the program needs
selected environment variables.

Fetch a problem anonymously, or with the saved session when one exists:

```sh
./lgc problem P1001 --json
```

Submit a source file and wait for the result:

```sh
./lgc submit P1001 --lang 'C++20' --o2 --source solution.cpp
```

Options use the GNU convention: long options take two hyphens, and many have a
single-letter shorthand. The submission above can also be written as:

```sh
./lgc submit P1001 -l 'C++20' -o -s solution.cpp
```

The shorthands are `-c`/`--config`, `-j`/`--json`, `-p`/`--problem`,
`-l`/`--lang`, `-s`/`--source`, `-o`/`--o2`, `-n`/`--no-wait`,
`-r`/`--raw`, `-a`/`--account`, `-f`/`--force`, and `-h`/`--help`.

Use `--no-wait` (or `-n`) to return as soon as the submission is accepted. The
exit status distinguishes usage, authentication, submission, and observation
failures; `--json` (or `-j`) emits a versioned result envelope for command
results.

## Repository layout

```text
cmd/       CLI entry point and four-stage command pipeline
lib/       domain values, provider ports, and core workflows
plugin/    bundled CAPTCHA, problem-loader, and session-store providers
tools/     development-only tooling (branch-coverage measurement)
tests/     unit-test suites and shared harness
docs/      design, engineering, and upstream API documentation
```

## Development

The repository uses a small Makefile so local commands and CI run the same
checks:

```sh
make check            # gofmt, go vet, and go test
make race             # go test -race ./...
make coverage         # statement coverage plus gobco branch coverage
make coverage-summary # combined Markdown report with the branch gate
make branch-gate
```

The equivalent direct commands are:

```sh
gofmt -l .
go vet ./...
go test ./...
go test -race ./...
go test ./... -coverpkg="$(go list ./... | grep -v '/tools/' | paste -sd, -)" \
  -covermode=count -coverprofile=coverage.out
go tool cover -func=coverage.out
./tools/gobco-coverage.sh
```

Go's coverage profile measures statements and basic blocks, not branch
outcomes. Branch coverage is measured by [gobco](https://github.com/rillig/gobco),
pinned as a development dependency in `go.mod`. gobco v1.3.4 does not honour
build constraints, so `tools/gobco-coverage.sh` stages a copy of the module and
removes files the current platform would not build before running gobco per
package. The script aggregates the per-package `Branch coverage` lines and
enforces the gate. gobco counts each condition's true and false outcome and
does not instrument `select`; statement coverage is still required to detect
unused functions. See [`docs/engineering.md`](docs/engineering.md) for the
policy and threshold.

Behavioral tests live next to the packages under `cmd/internal`, `lib`, and
`plugin`. [`cmd/lgc/main_test.go`](cmd/lgc/main_test.go) and
[`cmd/lgc/cli_e2e_test.go`](cmd/lgc/cli_e2e_test.go) contain an end-to-end CLI
test with a fake Luogu server covering config writing, login, anonymous problem
fetch, the submission CAPTCHA branch and retry wiring, judge polling and
timeout/no-wait contracts, command-line precedence, and file/string/stdin source
input. The `tests/unit/functional` and
`tests/unit/regression` suites provide the shared category harness and
currently contain no cases. See [tests/unit/README.md](tests/unit/README.md).

All project documentation is maintained under [`docs/`](docs/). The
architecture overview is [`docs/design.md`](docs/design.md); upstream protocol
observations are collected in [`docs/upstream.md`](docs/upstream.md).
