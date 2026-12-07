# LGC Design

## Status

Status: implemented (`v0.2.0-dev`).

This document is the entry point for the LGC design. LGC is a Go Luogu client
whose primary consumers are command-line workflows and LLM-driven tools. The
repository contains a working CLI and library; this document and the command
and plugin documents describe the implemented boundaries. The library module
documents describe core protocol responsibilities. The [Luogu upstream API
reference](upstream.md) remains authoritative for observed upstream behavior,
and marks unverified protocol details as such.

The implementation was verified live on 2026-12-04: password login with a
remote CAPTCHA provider, anonymous problem JSON fetch, and a `P1001` C++20 O2
submission reaching `Accepted 10/10`. Pushed record updates were not part of
that verification and are not shipped in this release; the verification account
and record ID are intentionally omitted.

## Scope

The CLI exposes:

- `login`, which authenticates a profile and persists a versioned session
  snapshot;
- `logout`, which deletes a saved snapshot;
- `submit`, which submits source code and optionally waits for the judge result;
- `problem`, which fetches metadata and statement content anonymously or with a
  saved session;
- `config init|show|path`, `help`, and `version`.

The reusable library also contains the problem loader used by `problem`, the
runtime catalog, the submission builder and executor, and the judge observer.

Answer-file submission, contest submission, alternate login providers, pushed
record updates, and unverified interactive challenge protocols are out of
scope. LGC bundles no local CAPTCHA recognition model and makes no GPU
assumption: the default OCR provider (`lgc.captcha.ocr`) and the alternative
multimodal provider (`lgc.captcha.multimodal`) perform remote API calls, while
the command provider (`lgc.captcha.command`) runs a user-supplied executable or
custom model.

## Component model

The system has three top-level components:

| Component | Role | May depend on |
|---|---|---|
| `cmd` | Executable and composition root; reads invocation input, generates runtime resources, and executes one workflow | `lib`, `plugin` |
| `lib` | Common library; owns domain values, stable ports, public workflows, and protocol policy | External modules and its own packages |
| `plugin` | Concrete implementations of library ports | `lib` |

The `cmd` component is itself a one-way pipeline of four internal components:
an argument reader, a configuration reader, a resource generator, and an
executor. `resources` is the sole composition root that imports concrete
plugins and registers them through `port.Provider.Register`. The configuration
reader receives a `ProviderCatalog` interface from the registry so it never
imports concrete plugin packages, delegating plugin defaults and schema
validation to each plugin's `port.DefaultConfigProvider` and
`port.ConfigValidator`. The resource generator produces a command-scoped
execution bundle without performing live network I/O, and the executor receives
only that bundle without importing `arguments` or `configuration`. Pre-executor
errors still flow through the executor's `WriteError` formatter so `--json`
emits a versioned error envelope on every failure path.

The dependency direction is deliberate:

- `cmd` references both `lib` and `plugin`.
- `plugin` implements interfaces declared by `lib`.
- `lib` never imports `cmd` or a concrete plugin.
- A plugin never imports `cmd`; command concerns stay outside the extension API.

```mermaid
flowchart TB
    subgraph CMD["cmd component"]
        Main["main"]
        Args["argument reader"]
        Config["configuration reader"]
        Generate["resource generator"]
        Execute["executor"]
        Main --> Args
        Args --> Config
        Args --> Generate
        Config --> Generate
        Generate --> Execute
    end

    subgraph LIB["lib component"]
        Contracts["stable ports<br/>and domain values"]
        Core["session / catalog /<br/>submission / judge"]
        Contracts --> Core
    end

    subgraph PLUGINS["plugin component"]
        Captcha["CAPTCHA providers"]
        Store["session stores"]
        Updates["record-update port<br/>(deferred)"]
        Problem["problem-content providers"]
    end

    Execute --> Core
    Generate --> Contracts
    Generate --> Captcha
    Generate --> Store
    Generate --> Problem
    Captcha -.->|"implements"| Contracts
    Store -.->|"implements"| Contracts
    Updates -.->|"implements"| Contracts
    Problem -.->|"implements"| Contracts
```

The component boundary is also an execution boundary:

```mermaid
sequenceDiagram
    participant A as argument reader
    participant C as configuration reader
    participant R as resource generator
    participant E as executor
    participant P as plugin
    participant L as lib
    participant U as Luogu

    A-->>C: Invocation with optional config path
    C-->>R: Invocation and Configuration
    R->>P: select and initialize providers
    P-->>R: interfaces declared by lib
    R->>L: construct core services
    R-->>E: ExecutionResources
    E->>L: run one workflow
    L->>P: call a selected interface
    L->>U: perform the protocol operation
    L-->>E: typed command result
    E->>E: persist state, render output, and close resources
```

## Module map

Details are kept in module-specific documents so the overview remains stable
while implementation decisions evolve.

| Module | Responsibility | Detailed design |
|---|---|---|
| Command provider | Four-stage CLI pipeline: argument read, configuration read, resource generation, execution, output, and exit status | [cmd.md](design/cmd.md) |
| Common library | Public contracts, package boundaries, shared invariants, and core workflow integration | [lib.md](design/lib.md) |
| Plugin provider | Provider contract, registration, selection, lifecycle, compatibility, and built-in adapters | [plugin.md](design/plugin.md) |
| Authentication | Credentials, login exchange, independent user and session state, and session snapshots | [lib/auth.md](design/lib/auth.md) |
| HTTP transport | Shared client, connection reuse, session state, request authentication, redirects, and request lifetime | [lib/transport.md](design/lib/transport.md) |
| Runtime catalog | Runtime language and record-status metadata, immutable snapshots, and lookups | [lib/catalog.md](design/lib/catalog.md) |
| Problem model | Problem identity, optional content, and the problem-loader boundary | [lib/problem.md](design/lib/problem.md) |
| Submission | Parameter construction, serialization, CAPTCHA retry, and execution | [lib/submission.md](design/lib/submission.md) |
| Judge observation | Record snapshots, reduction, polling, and timeout semantics; pushed updates are deferred | [lib/judge.md](design/lib/judge.md) |
| CAPTCHA providers | Shared solver contract, OCR API, multimodal API, and external-command implementations; no recognition model is bundled | [plugin/captcha.md](design/plugin/captcha.md) |

## End-to-end flows

The CLI is intentionally thin. It selects components but does not duplicate
library policy.

```mermaid
flowchart LR
    Login["login"] --> Session["authenticated<br/>session snapshot"]
    Session --> Store["selected session-store plugin"]
    Store --> Restore["restored session"]
    Problem["problem"] --> Loader["selected problem loader"]
    Submit["submit"] --> Restore
    Restore --> Catalog["runtime catalog"]
    Catalog --> Build["SubmissionBuilder"]
    Build --> Execute["SubmissionExecutor"]
    Execute --> Observe["JudgeObserver<br/>(polling)"]
    Observe --> Result["structured result"]
```

Two rules apply to every flow:

1. Parsers and adapters produce plain values. Core policy is applied once by
   the library component that owns it.
2. A plugin supplies an implementation at a port; it does not redefine core
   submission, authentication, or record-merging rules.

## Crosscutting invariants

- Submission construction is the only layer that resolves a language, checks
  O2 capability, trims source once, and fills final submission parameters.
- Runtime language IDs, disabled flags, O2 capability, and record statuses are
  read from upstream configuration rather than compiled in as permanent
  enumerations.
- HTTP record snapshots are canonical. Polling is the only observation path in
  this release; pushed updates are deferred.
- Passwords, CAPTCHA answers, and authenticated session state are transient
  secrets. They are never included in normal output, errors, metrics, or
  documentation. A password is never accepted as an ordinary command-line
  argument.
- No local CAPTCHA recognition model is bundled. The OCR and multimodal
  providers perform remote API calls; the command provider runs a
  user-supplied executable through a fixed contract. None of these paths
  assumes local GPU hardware.
- `lib` has no process-global mutable state. `cmd` owns process lifetime and
  selected provider lifetime.
- Plugin selection is deterministic. Missing, duplicate, or incompatible
  providers fail before a command performs network work.
- All blocking operations accept cancellation through `context.Context`.

## Design decisions

1. The extension unit is a typed provider, not a bag of unrelated callbacks.
2. Service interfaces live with `lib`; concrete implementations live in
   `plugin`.
3. `cmd/internal/resources` is the only composition root importing concrete
   plugins; `cmd/internal/configuration` depends only on the `ProviderCatalog`
   interface, and `cmd/internal/executor` never imports `arguments` or
   `configuration`.
   Inside `lib`, core workflow packages (`lib/config`, `lib/submission`,
   `lib/judge`) depend on narrow session interfaces rather than the concrete
   `*session.LuoguSession` transport type.
4. First-release providers are registered at build time. This avoids Go dynamic
   library ABI and platform constraints; the same capability boundaries can
   support a separate process protocol later.
5. Core protocol workflows remain ordinary library code rather than plugin
   implementations. CAPTCHA recognition, session persistence, and optional
   problem-content loading are replaceable boundaries. The record-update port
   remains reserved, but no provider ships in this release.
6. CAPTCHA has three interchangeable implementations behind `CaptchaSolver`: a
   remote OCR API client (`lgc.captcha.ocr`, the default in generated
   configuration), a remote multimodal model API client
   (`lgc.captcha.multimodal`), and a trusted external command
   (`lgc.captcha.command`). Users may select a single provider or alternate
   explicitly across configured providers via `captcha_strategy: "round_robin"`.
   No local recognition model is bundled; the selected implementation never
   changes submission retry policy.
7. `cmd` composes resources before execution and runs exactly one command. Its
   argument, configuration, resource, and executor layers communicate in one
   direction; the executor never reads arguments or configuration again.
8. CAPTCHA tooling is hardware-neutral. The command-provider contract lets a
   user install any external recognizer, including a CPU-trained model, without
   changing LGC; the remote OCR and multimodal providers do no local inference.

## Open technical risks

- CAPTCHA recognition quality remains empirical. No model is bundled; the
  remote OCR and multimodal providers add network latency, cost, and explicit
  image egress, while a user-supplied command recognizer must be evaluated and
  operated by the caller.
- Upstream request and response shapes can change. Runtime route templates are
  refreshed from `GET /_lfe/config/auth`, but the parser still relies on the
  observed document shape.
- The runtime configuration request works without a `_version` query in this
  build. Whether upstream later requires version negotiation remains
  unverified.
- The file session store uses owner-only permissions and atomic replacement,
  but it does not encrypt snapshots at rest. A platform-specific secure store
  is not implemented.
- Pushed record updates are deferred. Their subscription, heartbeat, and
  reconnect semantics would need a new design and verification before they are
  reintroduced.
- Dynamic third-party plugins would require serialization, isolation, and a
  separate compatibility policy; they are not part of the first release.

## Review checklist

Reviewed against the implementation and the package-level test suite:

- [x] Each component respects the dependency direction in the architecture
      diagram.
- [x] The `cmd` argument, configuration, resource, and executor stages keep
      their documented input, output, and lifecycle ownership boundaries.
- [x] Each crosscutting rule has one authoritative module.
- [x] Every plugin implements an interface declared by `lib`.
- [x] Command behavior does not add a second validation or policy layer.
- [x] Upstream claims link to evidence rather than being inferred from this
      design, and unverified claims are marked.
