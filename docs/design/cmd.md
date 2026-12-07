# Command Provider

## Responsibility

The `cmd` component is the executable and the only composition root. It turns
process input into at most one library workflow. Internally, `cmd` is a
one-way pipeline of four components:

1. the argument reader;
2. the configuration reader;
3. the resource generator;
4. the executor.

The argument reader owns the process-argument boundary. The configuration
reader consumes its result. The resource generator turns validated values into
live dependencies. The executor runs one command with those dependencies and
owns their cleanup.

`cmd` owns process input, configuration discovery, provider composition,
credential prompting, session persistence, output, and exit classification. It
does not own language capability rules, submission parameter construction, HTTP
record merging, or protocol retry policy.

In this document, a resource means an in-memory execution dependency or command
input, such as a provider instance, session store, restored session, runtime
catalog snapshot, or source input. It does not mean a generated build artifact
or a static asset.

## Internal components

The four components depend in one direction. A downstream component consumes
the output of an upstream component and never calls back into it.

```mermaid
flowchart LR
    Raw["process input"] --> Args["argument reader"]
    Args --> Invocation["Invocation"]
    Invocation --> Config["configuration reader"]
    Config --> Configuration["Configuration"]
    Invocation --> Resources["resource generator"]
    Configuration --> Resources
    Resources --> Bundle["ExecutionResources"]
    Bundle --> Executor["executor"]
    Executor --> Result["result and exit category"]
```

The arrows describe data flow, not ownership of the command's business policy.
The `lib` core still owns protocol behavior after the executor invokes it.

### Argument reader

The argument reader is the only component that interprets raw process
arguments. It validates command grammar and required options and returns an
immutable `Invocation`.

The `Invocation` contains the selected command, normalized options, operands,
and the optional explicit configuration path. It distinguishes an omitted
configuration path from an explicitly supplied one. Every option that can also
appear in configuration records whether the user supplied it explicitly, so
that the configuration reader can apply command-line values over file values
selectively. Parsing does not open files, inspect sessions, prompt for secrets,
or perform network access.

Help and version invocations are recognized here. They bypass configuration and
network work; the executor renders the static text. An argument error is
reported before any file or network work.

### Configuration reader

The configuration reader consumes an `Invocation` and returns an immutable
`Configuration`. It is downstream of the argument reader because the
configuration file location is a command-line concern.

The reader selects the explicit path from `Invocation.ConfigPath` when present.
Otherwise, it uses `os.UserConfigDir()/lgc/config.json`. It loads and validates
non-secret configuration, including the logical schema and the shape of
provider selectors. It does not inspect command operands, read source files,
restore sessions, resolve secret environment references, or construct
providers. Concrete provider IDs and API compatibility are checked against the
bundled set during validation and resource generation.

An explicitly selected file that cannot be read or validated is an error. The
configuration reader does not hide that error by silently falling back to a
default file. A missing default file means built-in defaults. `help` and
`version` never touch configuration storage. `config init` and `config path`
resolve the path but do not read an existing file; `config show` does read it.

### Resource generator

The resource generator consumes one validated `Invocation` and
`Configuration`. It creates an `ExecutionResources` bundle containing the live
dependencies and normalized command input needed by exactly one executor run.

For the selected command, generation may:

- receive the immutable typed registry of bundled providers;
- check selected provider IDs and extension API versions;
- resolve secret references such as `env:<NAME>` at construction time;
- open selected process-scoped providers;
- open the selected session store;
- create a fresh session for `login`, or load and restore a session for
  `submit` and `problem`;
- refresh the runtime catalog for `submit`;
- read non-interactive source input for `submit`;
- construct the `SubmissionBuilder`, `SubmissionExecutor`, and `JudgeObserver`
  with one coherent runtime snapshot;
- keep an ordered close stack for every resource successfully opened.

Resource generation does not perform login, submit source code, wait for a
judge result, or write the final user result. It either returns a complete
bundle or closes every partially created resource and returns an error.

The bundle is owned exclusively by the executor after a successful return. It
contains no literal password. Secret values resolved for provider construction
are redacted from diagnostic representations.

`login` opens the selected CAPTCHA provider during generation, so a missing or
invalid CAPTCHA selection fails before the password prompt. `submit` opens the
CAPTCHA provider only when one is selected; a submission can proceed without one
until upstream issues a challenge. `problem` opens a saved session when a
snapshot exists and otherwise proceeds anonymously.

### Executor

The executor consumes one `ExecutionResources` bundle and runs one command. It
prompts for transient credentials only when the selected workflow needs them.
For `login`, it calls the authentication workflow and saves the returned
session snapshot. For `logout`, it deletes the profile snapshot. For `submit`,
it builds, executes, and observes one submission against the prepared snapshot
and runtime catalog. For `problem`, it calls the selected loader.

The executor owns the final session save, structured result, diagnostics, exit
category, cancellation handling, and resource cleanup. It never reparses
arguments, rereads configuration, selects another provider, or repeats checks
already performed by `lib`.

The executor closes the bundle on every path, including failure and
cancellation. Close order is the reverse of successful construction order.

## Dependency direction

```mermaid
flowchart LR
    Arguments["argument reader"] --> Configuration["configuration reader"]
    Arguments --> Resources["resource generator"]
    Configuration --> Resources
    Resources --> Executor["executor"]
    Resources --> Registry["provider registry"]
    Registry --> Plugin["plugin packages"]
    Registry --> Contract["lib ports"]
    Executor --> Core["lib core services"]
    Plugin -.->|"depends only on"| Contract
    Plugin -.->|"implements"| Contract
```

The argument package must not import configuration, resource, or execution
packages. The configuration package may import argument values. The resource
package may import argument and configuration values. The executor consumes
the resource package's execution bundle. No component imports an earlier
component's implementation package to reach process state.

`cmd` imports `lib` and the providers distributed with LGC. A provider imports
only the public contracts and values it implements. No core package imports
the executable or a concrete provider.

## Package structure

```text
cmd/
  lgc/
    main.go
  internal/
    arguments/
    configuration/
    resources/
    executor/
lib/
  captcha/ config/ domain/ judge/ platform/ port/ problem/ session/ submission/
plugin/
  captcha/command/
  captcha/multimodal/
  captcha/ocr/
  internal/pluginutil/
  problem/http/
  sessionstore/file/
```

`cmd/lgc/main.go` contains process setup only. It installs signal cancellation,
constructs the bundled provider registry, runs the four pipeline stages, and
returns the executor's exit category. Command logic lives under `cmd/internal`;
it is not exported as library API.

## Command surface

| Command | Required input | Optional input | Output |
|---|---|---|---|
| `login` | account, password source, selected CAPTCHA provider, session store | global options | authenticated session snapshot |
| `logout` | saved profile selection | global options | deleted snapshot (idempotent) |
| `submit` | problem ID, language, one source input, saved profile | O2 request, wait control, JSON output | RID and final or pending judge result |
| `problem` | problem ID | saved profile when available, raw/JSON output | problem metadata and statement |
| `config init` | none | explicit path, `--force` | default JSON configuration |
| `config show` | loadable configuration (or defaults) | global options | effective non-secret configuration |
| `config path` | none | explicit path | resolved configuration path |
| `help` | optional command topic | none | usage text |
| `version` | none | `--json` | version text or JSON result |

### Global options

Every command accepts these options. They may appear before or after the
command and positional operands. Long options require two leading hyphens; a
listed single-letter shorthand is equivalent.

| Option | Meaning |
|---|---|
| `-c`, `--config <path>` | Explicit configuration file. A missing explicit file is an error. |
| `--profile <name>` | Session profile name; overrides `profile` from configuration. |
| `-j`, `--json` | Emit the versioned JSON result envelope instead of text. |
| `--request-timeout <duration>` | Bound for one HTTP exchange; must be positive. |
| `--judge-timeout <duration>` | Bound for record observation; must be positive. |
| `--poll-interval <duration>` | Initial record-poll delay; must be positive. |
| `--captcha-provider <id>` | Select the CAPTCHA provider (`lgc.captcha.ocr`, `lgc.captcha.multimodal`, or `lgc.captcha.command`). |
| `--captcha-strategy <mode>` | CAPTCHA provider strategy: `single` (default) or `round_robin`. |
| `--captcha-providers <id>` | CAPTCHA provider IDs for `round_robin` strategy; repeatable. |
| `--captcha-retries <n>` | Fresh submission-challenge retry bound; must not be negative. |
| `--captcha-command <path>` | Executable for `lgc.captcha.command`. |
| `--captcha-arg <value>` | Argument for `lgc.captcha.command`; repeatable. Exactly one argument must be `{image}`. |
| `--captcha-endpoint <url>` | Explicit endpoint URL for the selected API CAPTCHA provider (`lgc.captcha.ocr` or `lgc.captcha.multimodal`). |
| `--captcha-api-key-env <name>` | Environment variable holding the API credential for the selected API CAPTCHA provider; stored as `env:<name>`. |
| `--captcha-model <name>` | Model name for `lgc.captcha.multimodal` (alias of `--captcha-multimodal-model`). |
| `--captcha-thinking` | Enable model thinking for `lgc.captcha.multimodal` (alias of `--captcha-multimodal-thinking`; sets a 4096-token output budget). |
| `--captcha-ocr-base-url <url>` | Base URL for `lgc.captcha.ocr` (clears any configured explicit `endpoint`). |
| `--captcha-ocr-api <name>` | OCR API backend for `lgc.captcha.ocr`: `deepseek`. |
| `--captcha-ocr-purpose <mode>` | OCR purpose for `lgc.captcha.ocr`: `text_recognition` or `rich_layout_recognition`. |
| `--captcha-ocr-api-key-env <name>` | Environment variable holding the API key for `lgc.captcha.ocr`. |
| `--captcha-ocr-retries <n>` | Transport retry bound for `lgc.captcha.ocr`. |
| `--captcha-multimodal-base-url <url>` | Base URL for `lgc.captcha.multimodal` (clears any configured explicit `endpoint`). |
| `--captcha-multimodal-api <name>` | Multimodal API protocol: `chat_completions`, `responses`, or `anthropics`. |
| `--captcha-multimodal-model <name>` | Model name for `lgc.captcha.multimodal`. |
| `--captcha-multimodal-api-key-env <name>` | Environment variable holding the API key for `lgc.captcha.multimodal`. |
| `--captcha-multimodal-thinking` | Enable model thinking for `lgc.captcha.multimodal` (sets a 4096-token output budget). |
| `--captcha-multimodal-retries <n>` | Transport retry bound for `lgc.captcha.multimodal`. |
| `-h`, `--help` | Show help, or help for the selected command. |

The CAPTCHA option groups are provider-specific: `--captcha-command` and
`--captcha-arg` require `lgc.captcha.command`; `--captcha-endpoint` and
`--captcha-api-key-env` require `lgc.captcha.ocr` or `lgc.captcha.multimodal`;
`--captcha-ocr-*` flags require `lgc.captcha.ocr` or `round_robin` strategy;
`--captcha-model`, `--captcha-thinking`, and `--captcha-multimodal-*` flags
require `lgc.captcha.multimodal` or `round_robin` strategy. Supplying a flag
incompatible with the selected provider/strategy is a usage error.

### Command options

| Command | Options and operands |
|---|---|
| `login` | `-a`, `--account <name>`; `--password-env <name>`; `--password-stdin` |
| `logout` | no command-specific options |
| `submit` | positional `<pid>` or `-p`, `--problem <pid>`; exactly one of `-s`, `--source <file>`, `--code <string>`, `--stdin`; `-l`, `--lang <id-or-name>`; `-o`, `--o2`; `-n`, `--no-wait` |
| `problem` | positional `<pid>` or `-p`, `--problem <pid>`; `-r`, `--raw` |
| `config init` | `-f`, `--force` |
| `config show` | no command-specific options |
| `config path` | no command-specific options |
| `help` | optional topic: a command name or `config init|show|path` |
| `version` | no command-specific options |

`--force` is rejected for any `config` subcommand other than `init`. A problem
identifier is limited to letters, digits, `_`, `-`, and `.`; surrounding
whitespace and other characters are rejected.

### Credential input

The login account comes from `--account` or the `account` configuration field.
The password is never accepted as an ordinary command-line argument. The
executor resolves it in this order:

1. `--password-stdin` reads one line from standard input, trims trailing
   carriage returns and newlines, rejects an empty value or an embedded line
   break, and bounds the input at 64 KiB.
2. When `--password-env <name>` is supplied, the named environment variable is
   read. An unset or empty explicitly named variable is an error.
3. Otherwise, the `LGC_PASSWORD` environment variable is read when present.
4. When the default variable is absent and standard input is a terminal, the
   executor prompts for a hidden password.
5. Otherwise, the executor reports a usage error.

`--password-env` and `--password-stdin` cannot be combined. The password exists
only for the login operation and is cleared after use.

### Source input

`submit` requires exactly one source input:

- `--source <file>` reads a file;
- `--code <string>` supplies the source as an option value;
- `--stdin` reads standard input.

File and standard-input reads are bounded at 16 MiB. The source is read exactly
once during resource generation and is never echoed to progress output. Because
`--code` is an ordinary process argument, `--source` or `--stdin` avoids
exposing source text in a process listing.

## Configuration

### Path and loading

The configuration is one JSON document. `--config <path>` overrides the
platform default. The platform policy is implemented once in
[`lib/platform`](../../lib/platform/paths.go) and follows the documented
conventions:

| Platform | Configuration | Session state |
|---|---|---|
| Linux / Unix | `$XDG_CONFIG_HOME/lgc/config.json`, else `~/.config/lgc/config.json` | `$XDG_STATE_HOME/lgc/sessions`, else `~/.local/state/lgc/sessions` |
| macOS | `~/Library/Application Support/lgc/config.json` | `~/Library/Application Support/lgc/sessions` |
| Windows | `%AppData%\lgc\config.json` | `%LOCALAPPDATA%\lgc\sessions`, else `%USERPROFILE%\AppData\Local\lgc\sessions` or `%AppData%\lgc\sessions` |

The configuration location is the Go `os.UserConfigDir` convention; state is
not configuration. Relative `XDG_CONFIG_HOME` and `XDG_STATE_HOME` values are
invalid and ignored per the XDG Base Directory specification. Windows
configuration uses roaming AppData, while session snapshots use local AppData.

- A missing default file is not an error; built-in defaults apply.
- A missing explicitly selected file is a usage error.
- Unknown fields anywhere in the top-level document are rejected.
- Only one JSON value is accepted; trailing data is rejected.
- Durations use Go syntax such as `"30s"` or `"3m"` and must be positive.
- `config init` writes a new file with mode `0600` and creates its parent
  directories with mode `0700` on Unix. It refuses to overwrite without
  `--force`. On Windows the per-user AppData profile ACL is the effective
  boundary because `os.Chmod` has limited semantics there.

### Schema

| Field | Type | Default | Purpose |
|---|---|---|---|
| `profile` | string | `default` | Selects separate session state; must match `[A-Za-z0-9._-]{1,64}`. |
| `base_url` | string | `https://www.luogu.com.cn` | Luogu origin. Plain HTTP is allowed only for localhost test servers. Credentials, query strings, and fragments are rejected. |
| `account` | string | unset | Default login account. |
| `request_timeout` | duration | `30s` | Bound for one HTTP exchange. |
| `judge_timeout` | duration | `180s` | Bound for terminal observation. |
| `poll_interval` | duration | `1s` | Initial record-poll delay; polling backs off with jitter. |
| `captcha_retries` | integer | `2` | Fresh submission-challenge retry bound; must not be negative. |
| `captcha_strategy` | string | `single` | CAPTCHA selection strategy: `single` or `round_robin`. |
| `captcha_providers` | array of strings | unset | Provider IDs used when `captcha_strategy` is `round_robin` (defaults to `["lgc.captcha.ocr", "lgc.captcha.multimodal"]` when omitted). |
| `session_dir` | string | unset | Session snapshot directory. When unset, the platform state directory is used: `XDG_STATE_HOME/lgc/sessions` or `~/.local/state/lgc/sessions` on Linux, `~/Library/Application Support/lgc/sessions` on macOS, and `%LOCALAPPDATA%\lgc\sessions` on Windows. |
| `language` | string | unset | Default language ID or name for `submit`. |
| `plugins.captcha` | string | `lgc.captcha.ocr` | Selected CAPTCHA provider for `single` strategy. |
| `plugins.session_store` | string | `lgc.sessionstore.file` | Selected session store. |
| `plugins.record_update` | string | unset | Must be empty in this build; non-empty values are rejected because pushed updates are deferred. |
| `plugins.problem_loader` | string | `lgc.problem.http` | Selected problem-content loader. |
| `plugin_config.<id>` | object | provider defaults | Provider-scoped non-secret configuration. Unknown provider IDs are rejected, and the selected provider's decoder rejects unknown fields. |

A minimal user-authored document can select the providers and language
explicitly:

```json
{
  "profile": "default",
  "account": "<account>",
  "language": "C++20",
  "captcha_strategy": "single",
  "plugins": {
    "captcha": "lgc.captcha.ocr",
    "session_store": "lgc.sessionstore.file",
    "record_update": "",
    "problem_loader": "lgc.problem.http"
  },
  "plugin_config": {
    "lgc.captcha.ocr": {
      "base_url": "https://api.deepseek.com",
      "api": "deepseek",
      "purpose": "text_recognition",
      "api_key_ref": "env:<API_KEY_VARIABLE>",
      "timeout": "60s"
    }
  }
}
```

The generated default configuration includes defaults for the OCR CAPTCHA
provider (`lgc.captcha.ocr`), the multimodal CAPTCHA provider
(`lgc.captcha.multimodal`), the file store, and the HTTP problem loader. The
external-command CAPTCHA provider has no default program and must be configured
explicitly. Provider-specific fields are documented in the
[CAPTCHA](plugin/captcha.md), [problem-loader](lib/problem.md), and plugin
documents.

### Precedence

Precedence is explicit and uniform:

1. An explicitly set command-line option wins.
2. Otherwise, the value from the configuration file applies.
3. Otherwise, the built-in default applies.

The argument reader records whether each option was set, so a deliberately
empty result is distinguishable from an omitted option. A partial
`plugin_config.<id>` object is merged field by field over the built-in defaults
for that provider rather than replacing the whole default object.

### Secrets and provider configuration

A secret may be stored literally in configuration as a convenience, but the
`env:<NAME>` reference form remains the recommended option.

- `plugin_config.<id>.api_key` may contain a literal API key. When both
  `api_key` and `api_key_ref` are present, the literal key takes precedence and
  no environment lookup is performed.
- `plugin_config.<id>.api_key_ref` holds an `env:<NAME>` reference. The
  resource generator resolves the selected CAPTCHA provider's references when
  it opens that provider. A missing, empty, or invalid referenced variable
  fails before network work with the plugin error category unless a literal
  `api_key` is configured.
- Resolved secrets are never written back to configuration. `config show`
  removes any `api_key` field, whether literal or resolved, and does not
  resolve `env:` references.
- Provider configuration is plain data. Providers do not read the main
  configuration file or scan the process environment for unrelated secrets.

## Startup order

```mermaid
flowchart TD
    Arguments["read and validate<br/>process arguments"] --> Config["select path, load,<br/>and validate config"]
    Config --> Generate["build provider graph,<br/>session, catalog, and inputs"]
    Generate --> Execute["run one command<br/>workflow"]
    Execute --> Cleanup["save session and close<br/>resources in reverse order"]
    Cleanup --> Exit["emit result and<br/>exit category"]
    Arguments -->|"invalid"| Exit
    Config -->|"invalid"| Exit
    Generate -->|"partial failure"| Cleanup
```

Provider registries are immutable after selection. Session-bound factories,
such as problem loading, open only after the session they use has been created.
Services with operation-scoped state are closed at the end of that operation,
and process-scoped providers are closed at exit. Cleanup runs even when command
execution fails. A failed resource generator closes only the resources it
successfully created; a bundle returned to the executor is owned by the
executor.

## Common application pipeline

1. The argument reader converts process arguments into an `Invocation`.
2. The configuration reader uses the invocation's configuration path to produce
   a validated `Configuration`.
3. The resource generator creates one command-specific
   `ExecutionResources` bundle.
4. The executor runs the selected workflow, saves any updated session snapshot,
   renders exactly one result, returns an exit category, and closes the bundle.

Progress information goes to standard error. A structured result goes to
standard output. Errors may be shown as diagnostics, but secrets and source
text are redacted. Exactly one writer produces the structured result.

## `login`

```mermaid
sequenceDiagram
    participant A as argument reader
    participant C as configuration reader
    participant G as resource generator
    participant E as executor
    participant P as plugin registry
    participant S as LuoguSession
    participant T as session store
    participant O as output

    A-->>C: Invocation with optional config path
    C-->>G: Invocation and Configuration
    G->>P: select CAPTCHA and store providers
    P-->>G: validated provider instances
    G->>S: create session with CAPTCHA provider
    G-->>E: ExecutionResources
    E->>E: resolve account and transient password
    E->>S: Login(ctx, credentials)
    S-->>E: authenticated state
    E->>S: Snapshot()
    S-->>E: opaque versioned snapshot
    E->>T: Save(profile, envelope)
    E->>O: write login result
    E->>E: close ExecutionResources
```

The library login performs at most three password submissions for one call.
Each attempt fetches a fresh single-use image challenge, asks the selected
solver for one answer, and posts the credentials. A solver failure, invalid
answer, or upstream CAPTCHA rejection consumes another attempt while attempts
remain. A non-CAPTCHA rejection is an authentication failure.

A successful login saves the versioned session snapshot atomically. The
snapshot is secret state, not configuration: the file store uses owner-only
permissions and replacement by rename. A failed login does not replace an
existing snapshot.

## `logout`

`logout` opens the session store and deletes the snapshot for the selected
profile. Deleting an absent snapshot succeeds. The command performs no network
work and does not require a saved session.

## `submit`

```mermaid
sequenceDiagram
    participant A as argument reader
    participant C as configuration reader
    participant G as resource generator
    participant E as executor
    participant T as session store
    participant S as LuoguSession
    participant R as runtime catalog
    participant B as SubmissionBuilder
    participant X as SubmissionExecutor
    participant J as JudgeObserver
    participant O as output

    A-->>C: Invocation with optional config path
    C-->>G: Invocation and Configuration
    G->>T: Load(profile)
    T-->>G: session envelope
    G->>G: decode and validate snapshot
    G->>G: read source exactly once
    G->>S: Restore(snapshot, provider dependencies)
    G->>R: Refresh(ctx, session)
    R-->>G: routes, languages, and statuses
    G->>B: construct with runtime snapshot
    G->>X: construct with runtime routes
    G->>J: construct with record route
    G-->>E: ExecutionResources
    E->>B: Build(SubmissionInput)
    B-->>E: final Submission
    E->>X: Execute(session, submission)
    X-->>E: SubmissionReceipt
    E->>J: Observe(session, receipt.RID)
    J-->>E: terminal or pending JudgeRecord
    E->>E: encode updated session snapshot
    E->>T: Save(profile, envelope)
    E->>O: write submit result
    E->>E: close ExecutionResources
```

A submit run requires a saved snapshot for the selected profile. The resource
generator fails with an unauthenticated error when none exists. It then:

- reads the source input once and keeps it out of progress output;
- opens the CAPTCHA provider if one is selected;
- restores the session without network I/O;
- refreshes `GET /_lfe/config/auth` through the restored session;
- constructs the submission builder, executor, and judge observer from one
  coherent runtime snapshot.

The builder resolves the language from `--lang` or the `language`
configuration field, rejects an unknown or disabled language, checks O2
capability, trims the source once, and produces the final submission. The
executor posts it to the runtime `api.problem.submit` route, falling back to the
verified `/fe/api/problem/submit/{pid}` template.

Submission behavior:

- HTTP 200 must contain a non-zero record ID. A malformed response is an
  upstream failure.
- HTTP 401 is an authentication failure.
- HTTP 403 is treated as a CAPTCHA challenge only when the body carries the
  `InvalidCaptchaException` signal. The executor fetches a fresh image from the
  runtime `api.verify.captcha` route, solves it, and replays the same final
  submission with the answer attached.
- Transport failures are never retried after the POST, because a lost success
  response may already have created a record. The CAPTCHA branch is the only
  automatic replay.
- `captcha_retries` bounds fresh-challenge attempts. The executor treats a value
  below one as one retry, so the default of `2` permits two retries after the
  first rejection.

By default the executor polls `GET /record/{id}` (or the runtime `record.show`
template) until a terminal status or `judge_timeout`. The first read is
immediate; later reads use bounded exponential backoff with jitter. A `403`
record response triggers at most one request-authentication refresh and one
replay of the idempotent GET. Authentication and malformed-record failures stop
observation; other record-read failures are retried until the deadline.

`--no-wait` returns immediately after the submission is accepted, with
`waiting: true` when an observer exists. The executor saves the session on the
success path, on the no-wait path, and even when submission execution fails,
because session state may rotate during the exchange. A save failure is
reported as a warning and does not change the command result.

A judge timeout is a partial success. The result has `ok: false`, category
`judge_timeout`, and data that still contains `submit_accepted: true` and the
accepted RID. The submission is never relabeled as rejected.

## `problem`

`problem` loads one problem statement through the selected problem loader
(`lgc.problem.http` by default). When the session store contains a snapshot for
the selected profile, the loader uses the restored session; when the snapshot is
absent, the command proceeds anonymously. A corrupt snapshot is an error rather
than a silent anonymous fallback.

The bundled loader requests `GET /problem/{pid}?_contentOnly=1`, parses the
JSON envelope, and returns metadata, samples, limits, accepted languages, and
statement sections. It rejects HTML responses, missing problem data, and
statements with no content.

- `--json` emits the versioned result envelope containing the parsed problem.
- `--raw` also selects JSON output. It emits the parsed problem document, not
  the unparsed upstream response body; for the bundled loader it produces the
  same result envelope as `--json`.
- Without either flag, the command prints a human-readable summary and
  statement.

## `config`, `help`, and `version`

- `config init` writes the built-in defaults to the resolved path. An existing
  file is not overwritten unless `--force` is supplied. The command does not
  read the existing file first.
- `config show` loads and validates configuration, applies explicit
  command-line overrides, resolves the session directory, merges provider
  defaults, and prints the effective non-secret document as JSON. It removes any
  transient `api_key` field and leaves `env:` references unresolved. In text
  mode it prints the JSON document; with `--json` it is wrapped in the normal
  result envelope.
- `config path` prints the resolved path without reading or creating a file.
- `help` prints the general usage text or the help for one command. Help text
  is generated from the same option definitions the reader uses.
- `version` prints the release version (`0.2.0-dev`). With `--json` it emits the
  result envelope.

Basic input validation happens during argument parsing. Configuration shape,
provider selection, provider configuration, and duration validation happen
before resource generation. Provider construction and secret resolution happen
during resource generation. No command repeats these checks in the executor.

## Result contract

Every command can emit a versioned JSON envelope. A successful submission
result looks like:

```json
{
  "schema_version": 1,
  "command": "submit",
  "ok": true,
  "data": {
    "problem_id": "<pid>",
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

Fields marked `omitempty` in the implementation are omitted when zero, false,
or empty. `status`, `terminal`, `submit_accepted`, `o2_requested`, and
`problem_id` are always present for a submission result. With `--no-wait`, the
data carries the RID and `waiting: true` while `o2_effective`, `status`, and
`terminal` remain at their zero values.

An error result keeps safe data and adds a category:

```json
{
  "schema_version": 1,
  "command": "submit",
  "ok": false,
  "data": {
    "problem_id": "<pid>",
    "rid": "<rid>",
    "submit_accepted": true,
    "language_id": 27,
    "o2_requested": true,
    "o2_effective": true,
    "status": 0,
    "terminal": false
  },
  "error": {
    "category": "judge_timeout",
    "message": "observe judge record: judge timeout"
  }
}
```

The stable error categories are `usage`, `unauthenticated`, `plugin`,
`captcha_required`, `invalid_language`, `o2_unsupported`,
`submission_rejected`, `malformed_upstream`, `judge_timeout`, `canceled`,
`deadline_exceeded`, and `internal`.

An error raised before the executor (during argument parsing, configuration
reading, or resource generation) flows through the executor's `WriteError`
formatter and uses the same exit mapping: when `--json` (or `problem --raw`) is
active, it emits the versioned JSON error envelope on standard output;
otherwise it writes a diagnostic on standard error.

## Exit status

| Code | Meaning |
|---:|---|
| `0` | Command completed its requested operation |
| `1` | Unexpected internal failure, including an unclassified cancellation |
| `2` | Invalid command line or configuration |
| `3` | Authentication, session, or plugin/CAPTCHA selection failure |
| `4` | Submission was not accepted, or an upstream response was invalid |
| `5` | Submission succeeded but observation timed out; the RID is preserved |

The mapping is implemented by stable error category:

- `ErrUsage` maps to `2`;
- `ErrUnauthenticated`, `ErrPlugin`, and `ErrCaptchaRequired` map to `3`;
- `ErrSubmissionRejected`, `ErrMalformedUpstream`, `ErrInvalidLanguage`, and
  `ErrO2Unsupported` map to `4`;
- `ErrJudgeTimeout` maps to `5`;
- every other error maps to `1`.

## Security and lifecycle

- Credentials and CAPTCHA answers are transient and never serialized. The
  password is never accepted in `os.Args`, never written to configuration, and
  never included in output or errors.
- CAPTCHA provider selection is explicit (`single` selects one provider;
  `round_robin` alternates across the configured provider list); there is no
  implicit silent fallback between providers.
- Session snapshots are secret state, not configuration. The file store writes
  them atomically with owner-only permissions and treats the envelope as opaque
  bytes.
- The command does not print passwords, session state, request-authentication
  metadata, CAPTCHA answers, source text, or full upstream error bodies.
- Context cancellation propagates to every network and provider operation.
  Selected providers and sessions close on all exit paths, and the bundle's
  close operation is idempotent.
- Secret references are resolved only while generating selected resources and
  never appear in the resolved configuration model.
- `plugins.record_update` must be empty. Polling is the only observation path;
  pushed record updates are deferred.
- No CAPTCHA recognition model is bundled. The command provider runs only a
  user-supplied executable; the OCR and multimodal providers perform remote API
  calls. None of these paths assumes local GPU hardware.

## Tests

Package-level tests cover the command pipeline:

- the argument reader accepts options before or after the command, enforces the
  one-source rule, validates required operands, and rejects conflicting login
  input;
- the configuration reader applies defaults, rejects unknown fields, accepts
  literal `api_key` values, merges partial provider configuration, and honors
  command-line precedence;
- resource generation validates provider registration, reads source once, and
  requires a saved session for `submit`;
- the executor renders help, version, configuration, and error results and maps
  error categories to stable exit codes;
- provider tests cover command CAPTCHA process isolation, multimodal request
  shape and retries, session-store atomicity, and problem parsing;
- library tests cover answer normalization, snapshot encoding, runtime catalog
  parsing, submission construction, and judge reduction/polling.

The `tests/unit/functional` and `tests/unit/regression` suites currently
provide the category harness but contain no cases. See
[tests/unit/README.md](../../tests/unit/README.md).
