# Plugin Provider

## Responsibility

The `plugin` component supplies concrete implementations of interfaces declared
by `lib`. It adapts platform-specific or policy-specific behavior without
creating a dependency from the common library back to a provider.

Plugins may:

- recognize a CAPTCHA image through a remote OCR API, a remote multimodal API,
  or a trusted external command;
- load and persist an explicit session snapshot;
- load optional problem content;
- in a future release, supply optional judge-record updates. This build ships
  no record-update provider and rejects a non-empty selection.

Plugins may not:

- import `cmd`;
- redefine submission parameter policy;
- inspect or replace LGC's `Submission` after construction;
- create a second session transport or session state store;
- select or initialize other providers implicitly;
- register themselves through package-level `init` side effects.

## Dependency contract

```mermaid
flowchart LR
    Plugin["plugin implementation"] --> Domain["lib/domain"]
    Plugin --> Port["lib/port"]
    Cmd["cmd plugin host"] --> Plugin
    Cmd --> Port
    Core["lib core"] --> Port
```

An implementation imports the port it implements and the value types in its
signature. It never imports a core implementation package solely to reach
process state. If a plugin needs a capability, that capability is expressed by
its factory input or method parameters.

## Public extension ports

The declarations below are the implemented port shapes.

### CAPTCHA solver

```go
// lib/port
type CaptchaSolver interface {
	Solve(ctx context.Context, challenge domain.CaptchaChallenge) (string, error)
}

// lib/domain
type CaptchaChallenge struct {
	Kind      CaptchaKind
	MediaType string
	Image     []byte
}
```

The solver recognizes an already-fetched challenge. The library fetches the
image, preserves session state, checks the media type and expiry, and decides
when a login or submission needs a challenge. Each challenge and answer is
single-use. The answer is validated again by the shared
`captcha.NormalizeAnswer` contract after the solver returns.

The first release provides an OCR API solver (`lgc.captcha.ocr`), a
multimodal-API solver (`lgc.captcha.multimodal`), and an external-command
solver (`lgc.captcha.command`). Their shared contract and implementation
details are in [captcha.md](plugin/captcha.md). The generated configuration
selects the OCR provider by default. No local recognition model is bundled;
the command provider runs only a user-supplied executable.

### Session store

```go
type SessionStore interface {
	Load(ctx context.Context, profile string) ([]byte, bool, error)
	Save(ctx context.Context, profile string, envelope []byte) error
	Delete(ctx context.Context, profile string) error
}
```

`Load` reports absence separately from an I/O error. `Save` replaces a profile
atomically. `Delete` is idempotent. The envelope comes from the authentication
module's versioned session codec. Stores treat it as opaque secret bytes, may
encrypt the outer storage, and must not log or inspect the payload.

`Save` does not retain the caller's slice after return. `Load` returns a slice
owned by the caller. A store may copy but never alias shared mutable state.

### Record-update source

```go
type RecordUpdateSource interface {
	Follow(ctx context.Context, rid string) (<-chan domain.RecordUpdate, error)
	Close() error
}
```

This port is reserved. No record-update provider is bundled in this build, and
the configuration validator rejects a non-empty `plugins.record_update` value
instead of pretending the selection is active. Polling is the only observation
path in this release.

If the capability is reintroduced, the channel closes when the subscription
ends. Every update is advisory; `JudgeObserver` still obtains canonical
snapshots through HTTP. A source must not block while sending after
cancellation, and polling remains the recovery path when the source is
unavailable or disconnected. `Follow` may parse transport frames but must not
decide that a record is terminal; terminality comes from the runtime status
catalog and the core reducer.

### Problem loader

```go
type ProblemLoader interface {
	Load(ctx context.Context, problemID string) (domain.Problem, error)
}
```

The loader accesses Luogu through an authorized request capability supplied by
its factory. The factory opens the loader after the session capability is
available. The loader returns data only; it does not build or submit a
solution. Problem content is optional for source-code submission but is
exposed by the `problem` command.

## Provider contract

A plugin bundle may contain multiple provider objects. Each provider object
exposes one typed capability:

```go
type Descriptor struct {
	ID         string
	Version    string
	APIVersion int
	Kind       ProviderKind
}

type Provider interface {
	Descriptor() Descriptor
	Register(ctx context.Context, registrar Registrar) error
}
```

`Provider`, `Registrar`, the descriptor, and the factory types are declared by
`lib/port`. `cmd` implements the host-side `Registrar`; a plugin implements
`Provider` and the selected capability interface. This keeps both dependencies
pointing to `lib` instead of making every plugin import command internals.

`ProviderKind` identifies one of `captcha`, `session_store`, `record_update`,
or `problem_loader`. A provider registers with the matching method:

```go
type Registrar interface {
	RegisterCaptcha(Descriptor, CaptchaFactory) error
	RegisterSessionStore(Descriptor, SessionStoreFactory) error
	RegisterRecordUpdateSource(
		Descriptor,
		RecordUpdateSourceFactory,
	) error
	RegisterProblemLoader(Descriptor, ProblemLoaderFactory) error
}
```

`Registrar` is implemented by the `cmd` plugin host. It rejects a descriptor
whose kind does not match the registration method, a duplicate ID for the same
kind, a nil factory, and an extension API version other than `1`.

Factories open a capability when their dependencies are ready. A CAPTCHA or
session-store factory needs only its own configuration. A problem loader also
receives a narrow authorized-request capability from the session. A
record-update source, if one is added later, would receive the same kind of
narrow capability. Factories return a typed interface or an error; they never
return an untyped registry value.

The provider abstraction deliberately avoids a registry of `any`. Each
capability remains statically typed at the boundary.

## Registration and selection

First-release plugins are ordinary Go packages linked into `cmd`. At start-up:

1. `cmd` creates an empty, typed registry.
2. The bundled distribution manifest constructs each provider and registers
   its descriptor and typed factory explicitly.
3. The registry validates descriptor kind, extension API version, duplicate
   IDs, and factory presence.
4. `cmd` validates configuration and chooses one provider ID per required
   capability.
5. Selected factories receive only their own configuration and, where
   required, a narrow session capability.
6. The application uses the resulting interface values.

```mermaid
sequenceDiagram
    participant C as cmd
    participant R as provider registry
    participant P as bundled provider
    participant F as provider factory
    participant A as application

    C->>R: create typed registry
    C->>P: construct bundled provider
    C->>R: register descriptor and typed factory
    C->>R: validate descriptors
    C->>R: select configured IDs
    R->>F: open selected provider
    F-->>A: interface declared by lib
```

No provider is activated merely because its package was imported. Importing a
provider affects the build manifest; explicit registration and configuration
determine runtime behavior.

## Built-in provider set

| Capability | Provider ID | Status | Purpose |
|---|---|---|---|
| CAPTCHA | `lgc.captcha.ocr` | Default in generated configuration | Sends the image to a remote OCR API backend (DeepSeek `/v1/tools/ocr`) |
| CAPTCHA | `lgc.captcha.multimodal` | Alternative | Sends the image and a constrained prompt to a multimodal model API (`chat_completions`, `responses`, or `anthropics`) |
| CAPTCHA | `lgc.captcha.command` | Alternative | Writes the challenge image and invokes a configured trusted program with its path |
| Session store | `lgc.sessionstore.file` | Yes | Atomic, permission-restricted local snapshots |
| Record updates | none | Deferred | `plugins.record_update` must be empty; polling is the only observation path |
| Problem loading | `lgc.problem.http` | Yes | Fetches and parses problem content |

No local CAPTCHA recognition model ships with LGC. The command provider is a
generic contract for a user-supplied executable or custom model; the user is
responsible for its behavior and hardware requirements. The OCR and multimodal
providers perform remote API calls and do not run models locally.

Exact provider IDs are compatibility commitments once persisted in user
configuration. Test providers are not part of the distribution manifest. The
CAPTCHA providers are detailed in [captcha.md](plugin/captcha.md).

## Configuration and compatibility

A provider descriptor identifies its capability, stable ID, provider version,
and extension API version. Configuration is scoped to the provider:

```json
{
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

Rules:

- Unknown provider IDs fail during configuration validation.
- Unknown fields in a selected provider's configuration fail validation or
  provider construction.
- An incompatible extension API version fails before command execution.
- Registering the same ID for the same capability is an error.
- A plugin receives only the configuration section addressed to its ID.
- `plugins.record_update` must be empty in this build; a non-empty value is
  rejected rather than silently ignored.
- A literal `api_key` may be configured as a convenience. Secret-bearing fields
  otherwise use `env:<NAME>` references that the command host resolves only for
  the selected provider.
- Configuration is data, not an interface through which a provider reaches
  command internals.

The extension API follows the `lib` module's compatibility policy. Additive
interfaces require a new optional interface or a version bump; changing method
semantics is a compatibility change even if the Go signature is unchanged.

## Lifecycle and concurrency

- Registration completes before any command performs network work.
- The registry is read-only after start-up.
- Registration creates typed factories; it does not eagerly create capability
  instances.
- A factory opens its capability only after required inputs are available. A
  capability that borrows a session opens after that session is created.
- An operation-scoped capability is closed at the end of the operation. A
  stateless process-scoped provider may be reused and closed at exit.
- Factories validate configuration and return an error instead of partially
  initialized state.
- A provider implementing `io.Closer` is closed once in reverse initialization
  order.
- Methods may be called concurrently unless their interface documents a
  narrower contract.
- All blocking methods honor `context.Context`.
- A provider does not spawn background work that outlives `Close`.
- Provider errors use the shared `ErrPlugin` category and add only safe context.

In-process plugins are trusted code. The host catches construction errors, not
arbitrary panics or hostile resource use. Isolation is added only if an
external-plugin threat model is adopted.

## Dynamic loading decision

The first release does not use Go's `plugin.Open`.

Reasons:

- Go plugins require exact toolchain and dependency compatibility.
- The mechanism has limited platform support and complicates static release
  artifacts.
- A stable Go interface is not automatically a stable binary ABI.
- Loading arbitrary native code would broaden the security boundary without
  process isolation.

A future external-process plugin system can expose the same capability
semantics through a versioned JSON or RPC protocol. It is a separate design
because it needs discovery, serialization, transport, isolation, timeouts, and
new compatibility rules. It should not silently change the in-process ports.

## Security

- Plugin selection comes from trusted configuration.
- Provider errors and logs redact credentials, session state,
  request-authentication metadata, CAPTCHA answers, source code, and response
  bodies.
- A session-store plugin owns persistence but not password collection.
- The CAPTCHA plugin sees one image and returns one answer; it does not receive
  the password or authenticated session state. The command provider receives a
  restrictive temporary path, not a reusable session file. The OCR and
  multimodal providers receive image bytes and a resolved API credential, never
  Luogu session state.
- The problem-loader plugin gets authorized HTTP access but cannot ask the
  submission core to resubmit or change final parameters.
- Record updates are not available in this build. If reintroduced, they must
  not bypass reduction or promote an advisory frame to a canonical terminal
  record.
- Provider configuration paths are resolved according to an explicit policy;
  plugins do not inherit process-global home-directory assumptions.
- No CAPTCHA recognition model is bundled. The command provider treats the
  external executable as trusted user code; the OCR and multimodal providers
  send one image to their configured APIs. None of these paths assumes local
  GPU hardware.

## Contract tests

The provider contract is checked by package tests; each new provider must
satisfy these expectations.

- Missing capability and duplicate registration fail deterministically.
- Unknown or incompatible IDs fail during selection.
- Cancellation returns promptly and closes owned work.
- `Close` is idempotent.
- Secret values never appear in `fmt` output or errors.
- A fake CAPTCHA solver receives only the advertised challenge fields.
- A session store distinguishes absent data from read failure and replaces
  profiles atomically.
- A problem loader returns data without invoking the submission workflow.
- The record-update port has no bundled implementation in this release; its
  contract remains reserved for a future release.
