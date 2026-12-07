# LGC Usage Guide

This guide explains how to build, configure, and use `lgc` for interactive
command-line workflows and automated or LLM-driven problem solving.

## Prerequisites and installation

Building `lgc` requires **Go 1.22** or newer.

```sh
# Build with the Makefile (injects the default version)
make build

# Or build directly with Go
go build -o lgc ./cmd/lgc
```

Verify the binary:

```sh
./lgc version
./lgc help
./lgc help submit
```

## Quick start

1. **Inspect or auto-create the default configuration file:**

   Running any configuration-backed command (such as `config show`, `login`,
   `problem`, or `submit`) silently writes the default `config.json` when the
   default file does not yet exist:

   ```sh
   ./lgc config show
   ```

2. **Export the login password and log in:**

   ```sh
   export LGC_PASSWORD='<password>'
   ./lgc login --account '<account>' --captcha-api-key '<api-key>'
   ```

   Or set `plugin_config["lgc.captcha.ocr"].api_key` in `config.json` so you do
   not need to pass `--captcha-api-key` on every invocation.

3. **Fetch a problem statement (works anonymously or with a saved session):**

   ```sh
   ./lgc problem P1001
   ./lgc problem P1001 --json
   ```

4. **Submit source code and wait for the verdict:**

   ```sh
   ./lgc submit P1001 --lang 'C++20' --o2 --source solution.cpp
   ```

   Or with short flags:

   ```sh
   ./lgc submit P1001 -l 'C++20' -o -s solution.cpp
   ```

## Configuration

### File locations

`lgc` stores non-secret configuration separately from authenticated session
snapshots:

| Platform | Configuration file | Session snapshots |
|---|---|---|
| Linux / Unix | `$XDG_CONFIG_HOME/lgc/config.json`, else `~/.config/lgc/config.json` | `$XDG_STATE_HOME/lgc/sessions`, else `~/.local/state/lgc/sessions` |
| macOS | `~/Library/Application Support/lgc/config.json` | `~/Library/Application Support/lgc/sessions` |
| Windows | `%AppData%\lgc\config.json` | `%LOCALAPPDATA%\lgc\sessions` (falls back to `%USERPROFILE%\AppData\Local` or `%AppData%`) |

Inspect configuration with:

```sh
./lgc config path          # Print resolved config file path
./lgc config show          # Print effective non-secret config as JSON (redacts api_key)
```

Use `-c` / `--config <path>` on any command to point to a custom file. A
missing explicit file is a usage error; a missing default file is silently
initialized with built-in defaults on first use.

### Precedence

Every configurable setting follows strict precedence:

1. Explicit command-line flag
2. Value in the configuration file
3. Built-in default

Partial `plugin_config.<id>` objects are merged field-by-field over that
provider's defaults. Unknown top-level or provider-specific fields are rejected.

### Key configuration fields

| Field | Default | Description |
|---|---|---|
| `profile` | `"default"` | Session profile name (`[A-Za-z0-9._-]{1,64}`) |
| `base_url` | `"https://www.luogu.com.cn"` | Luogu origin (plain HTTP allowed only for localhost) |
| `account` | unset | Default account name for `login` |
| `language` | unset | Default language ID or name for `submit` |
| `request_timeout` | `"30s"` | Timeout for a single HTTP request |
| `judge_timeout` | `"180s"` | Total timeout for polling judge results |
| `poll_interval` | `"1s"` | Initial delay between judge polls (backs off with jitter) |
| `captcha_retries` | `2` | Submission CAPTCHA retry bound |
| `captcha_strategy` | `"single"` | `"single"` or `"round_robin"` |
| `captcha_providers` | unset | Provider list for `"round_robin"` (defaults to `["lgc.captcha.ocr", "lgc.captcha.multimodal"]`) |
| `session_dir` | platform state dir | Directory for session snapshot files |
| `plugins.captcha` | `"lgc.captcha.ocr"` | Active CAPTCHA provider when `captcha_strategy` is `"single"` |
| `plugins.session_store` | `"lgc.sessionstore.file"` | Session persistence backend |
| `plugins.record_update` | `""` | Must remain empty (pushed updates are deferred) |
| `plugins.problem_loader` | `"lgc.problem.http"` | Problem statement loader |

### API key handling

Remote CAPTCHA providers (`lgc.captcha.ocr` and `lgc.captcha.multimodal`)
accept plaintext API keys in `config.json` or via CLI flags:

- **Configuration file (`api_key`):** Set `"api_key": "<api-key>"` inside
  `plugin_config.<provider>` in `config.json`:

  ```json
  {
    "plugin_config": {
      "lgc.captcha.ocr": {
        "api_key": "<api-key>"
      }
    }
  }
  ```

- **Command-line override:** Pass `--captcha-api-key <key>` (for the active API
  provider, or all active API providers under `round_robin`),
  `--captcha-ocr-api-key <key>`, or `--captcha-multimodal-api-key <key>`.
  CLI flags override any `api_key` value in `config.json`, and provider-specific
  flags take precedence over `--captcha-api-key`.

`lgc config show` always redacts `api_key` from its output. Login passwords
remain separate and are still supplied via `LGC_PASSWORD`, `--password-env`,
`--password-stdin`, or a hidden terminal prompt (never as a CLI argument).

## CAPTCHA providers and strategies

LGC bundles no local recognition model and makes no GPU assumption. Three
providers implement the shared `CaptchaSolver` contract.

### 1. Remote OCR API (`lgc.captcha.ocr`, default)

Sends the challenge image to a remote OCR API backend (currently DeepSeek
`/v1/tools/ocr`).

```json
{
  "plugins": {
    "captcha": "lgc.captcha.ocr"
  },
  "plugin_config": {
    "lgc.captcha.ocr": {
      "base_url": "https://api.deepseek.com",
      "api": "deepseek",
      "purpose": "text_recognition",
      "api_key": "<api-key>",
      "timeout": "60s",
      "max_transport_retries": 1
    }
  }
}
```

CLI overrides:

```sh
./lgc login --account '<account>' \
  --captcha-provider lgc.captcha.ocr \
  --captcha-ocr-base-url https://api.deepseek.com \
  --captcha-ocr-api deepseek \
  --captcha-ocr-purpose text_recognition \
  --captcha-ocr-api-key '<api-key>' \
  --captcha-ocr-retries 1
```

### 2. Remote multimodal model API (`lgc.captcha.multimodal`)

Sends the challenge image and a constrained JSON prompt to a multimodal model
API supporting `chat_completions` (default), `responses`, or `anthropics`.

```json
{
  "plugins": {
    "captcha": "lgc.captcha.multimodal"
  },
  "plugin_config": {
    "lgc.captcha.multimodal": {
      "base_url": "https://api.deepseek.com",
      "api": "chat_completions",
      "model": "deepseek-flash",
      "api_key": "<api-key>",
      "timeout": "60s",
      "disable_thinking": true,
      "json_response": true,
      "max_transport_retries": 1
    }
  }
}
```

CLI overrides:

```sh
./lgc login --account '<account>' \
  --captcha-provider lgc.captcha.multimodal \
  --captcha-multimodal-base-url https://api.deepseek.com \
  --captcha-multimodal-api chat_completions \
  --captcha-multimodal-model deepseek-flash \
  --captcha-multimodal-api-key '<api-key>'
```

Pass `--captcha-thinking` (or `--captcha-multimodal-thinking`) to enable model
reasoning and raise the output token budget to `4096` for that invocation.

### 3. External command (`lgc.captcha.command`)

Writes the challenge image to an owner-only temporary file, runs a
user-supplied executable directly (no shell interpolation), reads one answer
line from stdout, and deletes the temporary file.

```json
{
  "plugins": {
    "captcha": "lgc.captcha.command"
  },
  "plugin_config": {
    "lgc.captcha.command": {
      "executable": "/path/to/solver",
      "args": ["--image", "{image}"],
      "timeout": "20s",
      "env_allowlist": ["PATH"]
    }
  }
}
```

CLI overrides:

```sh
./lgc login --account '<account>' \
  --captcha-provider lgc.captcha.command \
  --captcha-command /path/to/solver \
  --captcha-arg '--image' \
  --captcha-arg '{image}'
```

`--captcha-arg` is repeatable and must contain exactly one `{image}` element.
The child process starts with an empty environment unless variables are listed
in `env_allowlist`.

### Round-robin strategy

To alternate explicitly across multiple CAPTCHA providers on each challenge
attempt, set `captcha_strategy` to `round_robin`:

```sh
./lgc login --account '<account>' \
  --captcha-strategy round_robin \
  --captcha-providers lgc.captcha.ocr \
  --captcha-providers lgc.captcha.multimodal
```

When `--captcha-providers` / `captcha_providers` is omitted under
`round_robin`, LGC defaults to `["lgc.captcha.ocr", "lgc.captcha.multimodal"]`.
Passing `--captcha-api-key` under `round_robin` applies that key to every
active API provider (`lgc.captcha.ocr` and/or `lgc.captcha.multimodal`), while
`--captcha-ocr-api-key` and `--captcha-multimodal-api-key` still override it
for their respective providers.

## Command reference

Options follow GNU style and may appear before or after the command and
positional arguments. Short flags:

- `-c` / `--config`
- `-j` / `--json`
- `-h` / `--help`
- `-a` / `--account`
- `-p` / `--problem`
- `-l` / `--lang`
- `-s` / `--source`
- `-o` / `--o2`
- `-n` / `--no-wait`
- `-r` / `--raw`

### `login`

Authenticates with Luogu and saves a versioned session snapshot for the active
profile.

```sh
# Using LGC_PASSWORD
export LGC_PASSWORD='<password>'
./lgc login -a '<account>'

# Using a custom environment variable
export MY_LUOGU_PASS='<password>'
./lgc login -a '<account>' --password-env MY_LUOGU_PASS

# Reading one line from stdin (max 64 KiB)
printf '%s\n' '<password>' | ./lgc login -a '<account>' --password-stdin

# Interactive hidden terminal prompt (when LGC_PASSWORD is unset and stdin is a TTY)
./lgc login -a '<account>'
```

Passwords are never accepted as CLI arguments. `--password-env` and
`--password-stdin` cannot be combined. Use `--profile <name>` to maintain
independent sessions for multiple accounts.

### `logout`

Deletes the saved session snapshot for the active profile. Succeeds even if no
snapshot exists, and performs no network requests.

```sh
./lgc logout
./lgc logout --profile alt
```

### `problem`

Fetches a problem statement and metadata. Uses the saved session when one
exists; otherwise fetches anonymously.

```sh
# Human-readable text
./lgc problem P1001

# Structured JSON envelope (--raw / -r produces the same parsed JSON envelope)
./lgc problem P1001 --json
./lgc problem -p P1001 -r
```

### `submit`

Submits source code to a problem and optionally polls until a terminal verdict.
Requires a saved session from `login`.

Exactly one source input is required:

- `-s` / `--source <file>` — read from a file (max 16 MiB)
- `--code <string>` — inline source text (avoid for sensitive code since
  arguments appear in process listings)
- `--stdin` — read from standard input (max 16 MiB)

Examples:

```sh
# Submit a file with C++20 and O2, waiting for the verdict
./lgc submit P1001 -l 'C++20' -o -s main.cpp

# Submit a file and infer the default language from its file extension
./lgc submit P1001 -o -s main.cpp

# Submit from stdin and return immediately once accepted (prints RID)
./lgc submit P1001 -l 'Python 3' --stdin --no-wait < main.py

# Submit with JSON output and custom observation timeout
./lgc submit P1001 -l 27 -o -s main.cpp --judge-timeout 90s --poll-interval 2s --json
```

Language resolution uses Luogu's live runtime catalog (`GET /_lfe/config/auth`)
in order: numeric ID, exact `type`, exact `name`, case-insensitive `type`,
case-insensitive `name`. When `--lang` is omitted and `language` in
`config.json` is empty, `lgc submit` infers the language from the `--source`
file extension using enabled entries in `CodeLanguage.*.fileExt` (choosing the
matching enabled language with the highest numeric ID when multiple entries
share an extension). Submitting with `--code`, `--stdin`, or an extensionless
`--source` path requires `--lang` or a configured `language` (otherwise `lgc`
exits with code `2` before any network request). Requesting `--o2` on a
language whose runtime `canO2` is `false` fails before any submission is sent.

## Automation and LLM-driven workflows

### Machine-readable JSON envelope

Pass `-j` / `--json` on any command to emit a single versioned JSON document on
`stdout`. Progress messages and diagnostics always go to `stderr`. Even errors
raised before command execution (bad flags, invalid config, missing session)
emit the same JSON error envelope when `--json` is active.

Success example (`submit`):

```json
{
  "schema_version": 1,
  "command": "submit",
  "ok": true,
  "data": {
    "problem_id": "P1001",
    "rid": "<rid>",
    "submit_accepted": true,
    "language_id": 27,
    "o2_requested": true,
    "o2_effective": true,
    "status": 12,
    "verdict": "Accepted",
    "terminal": true,
    "compile_success": true,
    "score": 100,
    "time_ms": 12,
    "memory_kb": 3456,
    "finished_case_count": 10
  }
}
```

Terminal verdicts (`terminal: true`) always include `compile_success`, `score`,
`time_ms`, `memory_kb`, and `finished_case_count` even when `false` or `0` (such
as `Wrong Answer` with score `0` or `Compile Error`), and include
`compile_message` when upstream provides compiler diagnostics. Non-terminal
(`judge_timeout`) and `--no-wait` results omit unset zero-valued verdict
metrics.

Timeout partial-success example (`judge_timeout`, exit code `5`):

```json
{
  "schema_version": 1,
  "command": "submit",
  "ok": false,
  "data": {
    "problem_id": "P1001",
    "rid": "<rid>",
    "submit_accepted": true,
    "language_id": 27,
    "o2_requested": true,
    "o2_effective": true,
    "status": 1,
    "terminal": false
  },
  "error": {
    "category": "judge_timeout",
    "message": "observe judge record: judge timeout"
  }
}
```

### Exit codes

| Exit code | Meaning | Error categories |
|---:|---|---|
| `0` | Success | — |
| `1` | Internal failure or cancellation | `internal`, `canceled`, `deadline_exceeded` |
| `2` | Invalid CLI usage or configuration | `usage` |
| `3` | Authentication, session, plugin, or CAPTCHA failure | `unauthenticated`, `plugin`, `captcha_required` |
| `4` | Submission rejected, invalid language/O2, or malformed upstream | `submission_rejected`, `invalid_language`, `o2_unsupported`, `malformed_upstream` |
| `5` | Submission accepted, but judge polling timed out (`rid` is preserved) | `judge_timeout` |

## Troubleshooting

- **Exit code `3` with `unauthenticated`:** Run `lgc login` to create or
  refresh the session snapshot for the active `--profile`.
- **Exit code `3` with `plugin` on `api_key`:** Verify that a non-empty
  `api_key` is set under `plugin_config.<provider>` in `config.json` or passed
  via `--captcha-api-key` / `--captcha-ocr-api-key` /
  `--captcha-multimodal-api-key`.
- **Exit code `4` with `o2_unsupported`:** The selected language has
  `canO2: false` in Luogu's live runtime catalog (for example Python, Java, or
  Go). Omit `--o2` / `-o`.
- **Exit code `2` with incompatible CAPTCHA flags:** Provider-specific flags
  such as `--captcha-ocr-*`, `--captcha-multimodal-*`, or `--captcha-command`
  must match the selected `--captcha-provider` (or `--captcha-strategy round_robin`
  for OCR/multimodal flags).
- **Exit code `5` (`judge_timeout`):** The submission was accepted; do not
  blindly resubmit. Read `data.rid` from `--json` output or increase
  `--judge-timeout`.

## Further reading

- [Architecture and Design](design.md)
- [CAPTCHA Providers Design](design/plugin/captcha.md)
- [Engineering Guide](engineering.md)
- [Luogu Upstream API Reference](upstream.md)
