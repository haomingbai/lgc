# LGC

LGC is a Go command-line client for Luogu. It authenticates through the Luogu
web login flow, fetches problem statements, submits source code, and observes
judge results. It is designed for both interactive terminal use and automated
or LLM-driven workflows that need machine-readable verdicts and exit codes.

## Key capabilities

- **Authentication & sessions**: Logs in with a pluggable CAPTCHA solver
  (`lgc.captcha.ocr`, `lgc.captcha.multimodal`, or `lgc.captcha.command`, with
  `single` or `round_robin` strategies) and stores versioned session snapshots.
- **Problem fetching**: Retrieves problem metadata and statements anonymously
  or with a saved session.
- **Runtime-aware submissions**: Refreshes Luogu's live language, O2, route,
  and record-status metadata before submitting source code from a file, inline
  string, or standard input.
- **Judge observation**: Polls judge records until completion or timeout and
  emits text or versioned `--json` envelopes with stable exit codes (`0`–`5`).

## Quick start

Building requires Go 1.22 or newer.

```sh
# Build the binary (the default configuration file is created automatically on first run)
go build -o lgc ./cmd/lgc

# Export the login password and log in (default CAPTCHA provider: lgc.captcha.ocr)
export LGC_PASSWORD='<password>'
./lgc login --account '<account>' --captcha-api-key '<api-key>'

# Fetch a problem statement (works anonymously or with a saved session)
./lgc problem P1001 --json

# Submit source code and wait for the verdict
./lgc submit P1001 --lang 'C++20' --o2 --source solution.cpp
```

You can also store the plaintext `api_key` directly under
`plugin_config.<provider>` in `config.json` (it is redacted by
`lgc config show`), or override it per command with `--captcha-api-key`,
`--captcha-ocr-api-key`, or `--captcha-multimodal-api-key`.

You can also use short flags (`-l`, `-o`, `-s`, `-n`, `-j`, `-c`, `-p`, `-r`,
`-a`, `-h`), switch CAPTCHA providers with `--captcha-provider`, or pass
`--no-wait` to return as soon as the submission is accepted.

For full CLI options, configuration paths, CAPTCHA provider setups, JSON output
schemas, and automation examples, see the [Usage Guide](docs/usage.md).

## Documentation

| Document | Description |
|---|---|
| [Usage Guide](docs/usage.md) | Installation, configuration, CAPTCHA providers, command reference, JSON output, and troubleshooting |
| [Design Overview](docs/design.md) | Architecture, component boundaries, and detailed module designs (`cmd`, `lib`, `plugin`) |
| [Engineering Guide](docs/engineering.md) | Build targets, coverage policy, Go coding standards, documentation & commit rules, and CI gates |
| [Upstream API Reference](docs/upstream.md) | Observed Luogu web protocol contracts and evidence status |
