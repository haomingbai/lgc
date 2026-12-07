# Submission

## Responsibility

The submission module converts caller input into one final upstream request,
executes it, and returns a RID. It separates construction policy from
serialization and transport execution.

The module owns:

- language and O2 decisions during construction;
- one source trim during construction;
- final submission values;
- deterministic request serialization;
- the submission POST;
- the verified `InvalidCaptchaException` retry branch.

It does not fetch problem content, observe the final verdict, or select a
language provider from command-line state.

## Pipeline

```mermaid
flowchart LR
    Input["SubmissionInput"] --> Builder["SubmissionBuilder"]
    Catalog["runtime language snapshot"] --> Builder
    Builder -->|"final values"| Submission["Submission"]
    Submission --> Encoder["SubmissionEncoder"]
    Encoder --> Executor["SubmissionExecutor"]
    Session["LuoguSession"] --> Executor
    Solver["CaptchaSolver port"] --> Executor
    Executor --> Receipt["SubmissionReceipt"]
```

No later stage repeats language lookup, O2 capability evaluation, source trim,
or source-content policy.

## Input and final values

```go
type SubmissionInput struct {
	Problem           Problem
	RequestedLanguage string
	SourcePath        string
	Code              string
	RequestO2         bool
}

type Submission struct {
	Problem    Problem
	LanguageID LanguageID
	Code       string
	EnableO2   int
}

type SubmissionReceipt struct {
	RID string
}
```

`SubmissionInput` carries parsed caller values. `Submission` contains values
that are ready to encode. It has no validation, normalization, or network
methods. `EnableO2` is already normalized to `0` or `1`.

## Construction

```go
type SubmissionBuilder struct {
	catalog *Catalog
}

func NewSubmissionBuilder(catalog *Catalog) *SubmissionBuilder
func (b *SubmissionBuilder) Build(
	input SubmissionInput,
) (Submission, error)
```

`Build` performs exactly this sequence:

1. capture one current runtime catalog snapshot;
2. if `strings.TrimSpace(RequestedLanguage)` is non-empty, look up
   `RequestedLanguage` once via `LookupLanguage`; otherwise extract
   `filepath.Ext(strings.TrimSpace(SourcePath))` and look up once via
   `LookupLanguageByExtension`;
3. reject a missing language (or missing/unmatched extension) with
   `ErrInvalidLanguage`;
4. reject a disabled language with `ErrInvalidLanguage`;
5. if `RequestO2` is true and `CanO2` is false, return
   `ErrO2Unsupported`;
6. trim the source once with `strings.TrimSpace`;
7. fill `LanguageID` and normalized `EnableO2`.

```mermaid
sequenceDiagram
    participant B as SubmissionBuilder
    participant C as Runtime Catalog

    B->>C: capture snapshot
    alt RequestedLanguage is non-empty
        B->>C: LookupLanguage(input.RequestedLanguage)
    else RequestedLanguage is empty
        B->>C: LookupLanguageByExtension(filepath.Ext(input.SourcePath))
    end
    C-->>B: Language and found
    alt missing or disabled
        B-->>B: ErrInvalidLanguage
    else O2 requested and CanO2=false
        B-->>B: ErrO2Unsupported
    else valid
        B->>B: trim source once
        B->>B: fill LanguageID and EnableO2
        B-->>B: final Submission
    end
```

There is no hard-coded default language: when `RequestedLanguage` is empty,
`SubmissionBuilder` falls back only to data-driven `SourcePath` extension
inference from the runtime catalog. `RequestO2=false` always produces
`EnableO2=0`; `RequestO2=true` produces `EnableO2=1` only after the runtime
snapshot proves support. The explicit lookup uses the catalog's numeric-ID,
exact type/name, and case-insensitive type/name precedence; the builder does not
parse a language label itself.

Upstream can return HTTP 200 for an unsupported O2 request while the resulting
record reports `enableO2: false`. The client's runtime capability check remains
authoritative before the POST; execution never treats HTTP success as proof
that O2 was applied.

The builder does not reject an empty or whitespace-only source string. The
available upstream evidence does not establish a stable local content rule,
and silently adding one would create a second policy not represented by the
runtime data.

## Serialization

```go
type SubmissionEncoder interface {
	Encode(submission Submission, captcha *string) ([]byte, error)
}
```

The encoder maps final values directly:

```json
{
  "lang": 27,
  "code": "<final-code>",
  "enableO2": 1
}
```

When a CAPTCHA answer is present, it adds the verified `captcha` field:

```json
{
  "lang": 27,
  "code": "<final-code>",
  "enableO2": 1,
  "captcha": "<one-time-answer>"
}
```

The encoder must not:

- query or inspect a language catalog;
- inspect `CanO2`;
- trim or normalize source;
- reject empty source;
- choose a default language;
- change `EnableO2`;
- parse HTML problem content;
- add retry, authentication, or CAPTCHA policy.

Serialization is deterministic for one `Submission` and optional CAPTCHA
answer. The encoder is an internal implementation seam owned by `lib`, not a
public provider port, because the wire shape is part of LGC protocol policy.

## Execution

```go
type SubmissionExecutor struct {
	encoder SubmissionEncoder
	captcha CaptchaSolver // optional until a challenge is required
	routes  SubmissionRoutes
	// MaxCaptchaRetries bounds fresh-challenge attempts after the verified
	// InvalidCaptchaException signal. NewSubmissionExecutor defaults this to
	// 1; zero or negative values disable CAPTCHA retries.
	MaxCaptchaRetries int
}

type SubmissionRoutes struct {
	Submit            string
	SubmissionCaptcha string
}

func (e *SubmissionExecutor) Execute(
	ctx context.Context,
	session *LuoguSession,
	submission Submission,
) (SubmissionReceipt, error)
```

Execution:

1. verifies that the session is authenticated;
2. resolves the submission path from the validated route template;
3. obtains the CSRF token through `EnsureCSRF`;
4. encodes the submission without a CAPTCHA;
5. sends the first POST;
6. returns a RID on HTTP 200 with a usable `rid`;
7. if the initial POST (`answer == nil`) returns HTTP 403 without
   `InvalidCaptchaException`, CSRF has not yet been refreshed in this `Execute`
   call, and the session supports `ClearCSRF()`, clears the cached CSRF token,
   re-acquires it via `EnsureCSRF`, rebuilds the submission headers, and replays
   the initial POST once (returning a preparation error if refreshing CSRF
   fails; returning `ErrSubmissionRejected` if a non-CAPTCHA 403 persists; or
   entering the CAPTCHA branch with the refreshed token if the replay returns
   `InvalidCaptchaException`);
8. enters the CAPTCHA branch only when HTTP 403 and the verified
   `InvalidCaptchaException` signal are both present;
9. checks that a solver is configured (`ErrCaptchaRequired` if missing) and
   that `MaxCaptchaRetries > 0` (zero or negative disables retries and returns
   `ErrSubmissionRejected`);
10. fetches a fresh challenge from the runtime submission-captcha route using the
    active (possibly refreshed) CSRF token;
11. asks the selected `CaptchaSolver` for one answer and normalizes it; if
    fetching, solving, or normalizing fails while attempts remain and
    `ctx.Err() == nil`, retries with a fresh challenge (each attempt counts
    toward `MaxCaptchaRetries`); otherwise returns that error
    (`ErrCaptchaRequired` for solver or normalization errors);
12. re-encodes the same `Submission` with that answer;
13. sends a bounded retry POST (up to `MaxCaptchaRetries` total challenge
    attempts; if `InvalidCaptchaException` persists after the budget is
    exhausted, returns `ErrSubmissionRejected`; non-CAPTCHA 403 responses on
    CAPTCHA-bearing POSTs are never replayed);
14. validates and returns the resulting RID.

```mermaid
sequenceDiagram
    participant E as SubmissionExecutor
    participant N as SubmissionEncoder
    participant S as LuoguSession
    participant U as Luogu
    participant P as CaptchaSolver

    E->>N: Encode(submission, nil)
    N-->>E: request body
    E->>S: POST submission
    S->>U: request
    U-->>S: response
    opt HTTP 403 without InvalidCaptchaException (at most once, if ClearCSRF supported)
        E->>S: ClearCSRF() + EnsureCSRF()
        S->>U: GET / (refresh CSRF token)
        U-->>S: fresh CSRF token
        E->>S: replay initial POST once with fresh CSRF
        S->>U: request
        U-->>S: response
    end
    alt success
        S-->>E: RID
    else verified InvalidCaptchaException (bounded retries)
        S->>U: GET submission-captcha route
        U-->>S: image and updated cookies
        S-->>E: challenge
        E->>P: Solve(challenge)
        P-->>E: answer
        E->>N: Encode(same submission, answer)
        N-->>E: retry body
        E->>S: one retry POST
        S->>U: request
        U-->>S: response
        S-->>E: RID
    else other rejection
        S-->>E: ErrSubmissionRejected
    end
```

The executor does not inspect the language catalog, check O2 capability,
enforce source length, trim source, reject empty source, or fetch problem
content.

The problem ID is escaped and substituted as one path segment in the validated
submission route. A route cannot redirect the request to another origin.

## Retry safety

Automatic replay is limited to two bounded cases:

- **Initial stale-CSRF refresh**: if the initial POST (`answer == nil`) returns
  HTTP 403 without `InvalidCaptchaException`, CSRF has not already been
  refreshed in this `Execute` call, and the session supports `ClearCSRF()`,
  `SubmissionExecutor` clears and refreshes the CSRF token via `EnsureCSRF`,
  rebuilds the request headers, and replays the initial POST at most once.
  CAPTCHA-bearing POSTs (`answer != nil`), HTTP 401, HTTP 5xx, and transport
  errors never trigger this refresh or replay.
- **Verified CAPTCHA retry**: reuses the built submission and adds the
  challenge answer. Challenge attempts (fetching, solving/normalizing, and
  re-POSTing) are bounded by `MaxCaptchaRetries` (with zero or negative values
  disabling retries); solver, normalization, or fetch failures retry with a
  fresh challenge while the budget and context allow, and an exhausted budget
  returns `ErrCaptchaRequired` or `ErrSubmissionRejected` without starting an
  unbounded answer loop.

Transport errors are never retried at this layer. A lost success response may
already have created a RID, so blind replay can create a duplicate submission.
If the first response is ambiguous, report the transport failure without
claiming that no submission occurred. No generic HTTP layer may retry a
submission POST.

## RID handling

A successful submission response yields a non-empty opaque RID. The executor
does not parse it as a permanent numeric range or expose it in logs by default.

The RID is returned even when later judge observation times out. The CLI result
must preserve it so the caller can query the record later.

## Errors

| Error | Source |
|---|---|
| `ErrInvalidLanguage` | Builder found no enabled language |
| `ErrO2Unsupported` | Builder found false runtime `CanO2` |
| `ErrUnauthenticated` | Session cannot authorize submission or challenge |
| `ErrCaptchaRequired` | Challenge exists but no solver/valid answer is available |
| `ErrSubmissionRejected` | Upstream rejects the structurally valid request |
| `ErrMalformedUpstream` | Success envelope has no usable RID |
| Transport/TLS error | Shared HTTP transport |

Errors never include source text, cookies, CSRF values, or CAPTCHA answers.

## Tests

- The builder performs one catalog lookup per build.
- When `RequestedLanguage` is empty, the builder infers an enabled language from
  `SourcePath`'s file extension, while an explicit `RequestedLanguage` takes
  precedence over `SourcePath`.
- Unknown language fails before encoding.
- Disabled language fails before encoding.
- O2 requested with `CanO2=false` fails before any POST.
- O2 support is not inferred from language family.
- Source is trimmed exactly once.
- Whitespace-only source is not rejected by the library.
- The encoder does not read the catalog.
- The executor performs no construction-time checks.
- Submission and CAPTCHA paths come from one validated runtime route snapshot.
- Initial non-CAPTCHA 403 refreshes a stale CSRF token at most once when
  `ClearCSRF()` is supported, updates headers for any subsequent CAPTCHA
  challenge/retry, wraps refresh errors as preparation errors, and never replays
  CAPTCHA-bearing POSTs or sessions without `ClearCSRF()`.
- CAPTCHA retry reuses the same final `Submission` and adds only the answer.
- CAPTCHA retries stop at the configured bound.
- A transport failure after a POST is reported, not replayed.
- A RID survives judge timeout at the application boundary.
