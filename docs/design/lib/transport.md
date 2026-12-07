# HTTP Transport

## Responsibility

The transport module performs HTTP exchanges with one shared cookie jar and
consistent request headers. It is responsible for connection reuse, body
lifetime, redirect handling, CSRF injection, and safe error classification.

It does not own language resolution, submission validation, judge polling
policy, or provider selection.

## Components

`LuoguSession` owns:

- one `http.Client`;
- one reusable `http.Transport` that attempts HTTP/2;
- one custom cookie jar scoped to the Luogu origin;
- authenticated state and the cached CSRF token;
- the base URL, browser `User-Agent`, `Accept-Language`, and request timeout
  defaults.

```mermaid
flowchart LR
    Service["session / submission /<br/>judge / loader"] --> Session["LuoguSession"]
    Session --> Client["http.Client"]
    Client --> Transport["shared http.Transport"]
    Transport --> Protocol["HTTP/2 or HTTP/1.1"]
    Client --> Jar["cookie jar"]
    Session --> CSRF["CSRF state"]
```

An internal `HTTPDoer` seam may be used for tests. It is not a public plugin
port because a replacement can accidentally bypass cookie, CSRF, or transport
rules.

## Request pipeline

Each operation follows the same pipeline:

1. Validate that the path is a root-relative, same-origin path.
2. Build a request from the base URL and a verified route.
3. Attach its own `context.Context`, bounded by the configured request timeout
   while preserving an earlier caller deadline.
4. Let the jar attach applicable cookies; reject a caller-supplied `Cookie`
   header rather than letting it bypass the jar.
5. Add the browser `User-Agent` and `Accept-Language` when the caller has not
   supplied them.
6. Send through the shared client.
7. Follow at most ten same-origin redirects with the same cookie jar.
8. Read at most 8 MiB and return the status, headers, and body to the caller,
   except for HTTP `200` `GET` responses matching a short `C3VK` anti-bot
   challenge script, which store `C3VK` in the jar and replay the `GET` once.
9. Close the body and classify transport failures without exposing a
   secret-bearing body.

Requests must not carry a manually reconstructed `Cookie` header while the jar
is also enabled. Header assembly belongs to one helper so core workflows do
not drift from the observed contract.

## Cookies and CSRF

There is one cookie jar for `www.luogu.com.cn`.

- Preserve cookies returned by login, challenge, redirect, and submission
  responses.
- Reject login success when either rotated session cookie is absent.
- Keep `C3VK` updates from each challenge response and from short `C3VK`
  anti-bot scripts returned on `GET` requests.
- Read the current CSRF token from HTML metadata, not from a cookie.
- On any `GET` request (after method normalization), an HTTP `200` response is
  recognized as a `C3VK` challenge only when all of the following hold:
  - the body is non-empty and at most `4096` bytes;
  - the response is HTML (`Content-Type` contains `text/html`, or the trimmed
    body begins with `<`);
  - no `csrf-token` meta element is present;
  - a valid `C3VK=` cookie value is extracted from the script.
  When matched on the first attempt, the transport stores `C3VK` (`Path=/`,
  `Max-Age=300`) in the shared jar and replays the same `GET` request at most
  once while honoring caller context cancellation and timeouts.
- `EnsureCSRF` tries `GET /` first and falls back to `GET /auth/login`; any
  single-shot `C3VK` challenge on either page, on `/problem/{pid}?_contentOnly=1`,
  on `/_lfe/config/auth`, or on `/record/{rid}` is handled transparently by the
  shared `GET` transport.
- Callers set `X-CSRF-Token`; the transport does not inject it implicitly.
- Never fetch a problem page solely to obtain CSRF state.

The CSRF cache is protected by the session's synchronization. A feature may
refresh the token and replay an idempotent request at most once; the judge
record GET uses this rule. Submission replay follows the stricter CAPTCHA rule
in [submission.md](submission.md); a submission POST is never replayed merely
because of a 403.

## Redirects

A `302` self-redirect may occur while obtaining a page or challenge. The client
follows it with the cookie jar only when it is present. A redirect is not a
universal precondition, so code does not add an arbitrary preliminary request.

Redirect behavior is restricted to the configured Luogu origin. Authentication
headers or tokens must not be forwarded to an unrelated origin.

## Connection reuse

The client reuses one transport rather than creating a client per request.
HTTPS transport attempts HTTP/2. Go's transport owns connection selection and
multiplexing; LGC does not model a TCP-like HTTP/2 stream.

```mermaid
sequenceDiagram
    participant A as Request A
    participant B as Request B
    participant C as http.Client
    participant T as shared transport

    par concurrent calls
        A->>C: Do(ctxA)
        C->>T: route request A
    and
        B->>C: Do(ctxB)
        C->>T: route request B
    end
    T-->>C: two independent responses
    C-->>A: response A
    C-->>B: response B
```

The design does not promise that two requests share one physical connection.
HTTP/2 multiplexing depends on connection state; HTTP/1.1 may reuse a
connection serially or open another connection.

When custom dialing or TLS settings are supplied, HTTP/2 must be explicitly
attempted if the custom transport would otherwise disable it. Proxy and
verification-policy behavior is configuration, not plugin code.

## Timeouts and cancellation

- Every public network method accepts `context.Context`.
- The default request timeout is 30 seconds; the session preserves an earlier
  deadline supplied by the caller.
- Judge observation may outlive one request while each poll remains bounded.
- Body reads happen inside the operation deadline.
- Cancellation drains only within a short bounded cleanup window.

Code never uses a background context for a user-triggered operation.

## Error classification

| Condition | Result |
|---|---|
| Invalid or cross-origin request path | `ErrUsage` or `ErrMalformedUpstream` |
| Cross-origin redirect or more than ten redirects | `ErrMalformedUpstream` |
| Response body exceeds 8 MiB | `ErrMalformedUpstream` |
| Context cancellation | The caller's `context.Canceled` |
| Deadline elapsed | The caller's or derived `context.DeadlineExceeded` |
| Transport/TLS failure | A wrapped transport error |
| Any HTTP status, including 4xx and 5xx | Returned unchanged to the caller |

The transport does not decide whether a non-2xx status means an expired
session, a rejected submission, or a transient upstream failure. Each feature
maps statuses and envelope fields using the evidence in
[upstream.md](../../upstream.md).

Raw HTML and HTML fragments are parsed by their owning feature, not exposed in
errors. Large or unexpected bodies are bounded before decoding.

## Retry boundary

Retry belongs to the operation, not a universal transport interceptor. The only
transport-level replay is the single-shot `C3VK` anti-bot challenge replay on
HTTP `200` `GET` requests described above; it never replays `POST` or other
non-`GET` methods and never replays more than once per `Do` call.

- Judge polling repeats idempotent record GETs under its observation policy.
- A 403 on the record GET may trigger one CSRF refresh and one replay.
- A submission POST is never replayed because a lost response may already have
  created a RID.
- The only submission retry is the verified `InvalidCaptchaException` branch
  in `SubmissionExecutor`, bounded by `MaxCaptchaRetries`.

## WebSocket relationship

The main HTTP/2 request connection is not assumed to carry WebSocket traffic.
The historical capture used a separate HTTP/1.1 upgrade connection. Pushed
record updates are deferred in this release: no update provider is bundled,
and the CLI leaves the optional source unset. If a future provider is added, it
receives authentication material only through an explicit, narrow input.

## Tests

- The same transport and cookie jar survive across requests.
- Redirects preserve appropriate cookies and reject cross-origin forwarding.
- CSRF recovery follows the root C3VK script or falls back to the login page.
- `GET` requests transparently solve a single-shot `C3VK` anti-bot script,
  persist `C3VK` in the jar, and stop after one replay on repeated challenges.
- Non-`GET` requests, oversized HTML (> 4096 bytes), and JSON responses
  containing `C3VK=` are never replayed.
- Response bodies are drained and closed on success and failure.
- Concurrent requests cancel independently.
- HTTP/2 is attempted when the transport would otherwise disable it.
- A lost submission response is not replayed by generic transport retry.
- Errors never include cookie or CSRF values.
