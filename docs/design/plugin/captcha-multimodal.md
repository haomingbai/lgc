# Multimodal CAPTCHA Provider

## Provider identity

Provider ID: `lgc.captcha.multimodal`

The provider sends one challenge image and a constrained recognition prompt
through a configured multimodal model API (`chat_completions`, `responses`, or
`anthropics`), then returns one CAPTCHA answer. It is an alternative to the
default `lgc.captcha.ocr` provider (and is included in the default
`round_robin` provider pair) for deployments where remote image egress and an
API credential are acceptable.

The provider does not run a CV model locally. It makes no CUDA, GPU, or Torch
assumption; inference happens at the configured remote endpoint.

The wire protocol is owned by this plugin. The common library depends only on
`CaptchaSolver`; it does not know the model vendor, request schema, or prompt.

## Configuration

```json
{
  "base_url": "https://api.deepseek.com",
  "api": "chat_completions",
  "model": "<model-name>",
  "api_key_ref": "env:<API_KEY_VARIABLE>",
  "timeout": "60s",
  "max_response_bytes": 65536,
  "max_answer_bytes": 256,
  "max_output_tokens": 128,
  "max_transport_retries": 1,
  "disable_thinking": true,
  "json_response": true,
  "prompt": "<optional fixed instruction>"
}
```

| Field | Rule |
|---|---|
| `base_url` | Base URL used to derive `endpoint` when `endpoint` is omitted; HTTPS, or HTTP only for a loopback test server |
| `endpoint` | Optional explicit URL overriding `base_url` + API path; HTTPS, or HTTP only for a loopback test server; credentials must not be embedded |
| `api` | Model API protocol: `chat_completions` (default), `responses`, or `anthropics` (selectable via `--captcha-multimodal-api`) |
| `model` | Required non-empty provider-specific model identifier |
| `api_key` | Optional literal API key; when non-empty it takes precedence over `api_key_ref` |
| `api_key_ref` | Optional `env:<NAME>` secret reference; required when `api_key` is absent |
| `timeout` | Required positive duration, including response-body read; generated default `60s` |
| `max_response_bytes` | Positive bound before JSON decoding; default 65536, maximum 64 MiB |
| `max_answer_bytes` | Positive bound after answer extraction; default 256, maximum 1 MiB |
| `max_output_tokens` | Small positive model-output budget; default 128, maximum 4096 |
| `max_transport_retries` | Non-negative bound for transient failures; default 0 in the provider, 1 in the generated configuration, maximum 10 |
| `disable_thinking` | Boolean; default true |
| `json_response` | Boolean; default true |
| `prompt` | Optional fixed instruction; an empty value uses the built-in prompt |

At least one of `api_key` and `api_key_ref` is required. The command host
resolves `api_key_ref` and passes the secret through a transient `api_key`
field; a literal `api_key` in the configuration file is used directly. The
plugin does not scan the process environment for unrelated variables, and
resolved keys are never written back to configuration. The generated
configuration references the `LGC_CAPTCHA_API_KEY` environment variable by
name; the referenced value is never documented or printed.

The generated `config init` document populates default settings for
`lgc.captcha.multimodal` using `base_url: "https://api.deepseek.com"`,
`api: "chat_completions"`, and `model: "deepseek-flash"` (while `plugins.captcha`
defaults to `lgc.captcha.ocr`). Change `base_url` (or `endpoint`), `api`,
`model`, and `api_key_ref` (or set `api_key` directly) to target another
compatible service.

## Internal client seam

The provider normalizes vendor-specific APIs through one internal `ModelProvider`
interface:

```go
type ImageRequest struct {
	Prompt    string
	MediaType string
	Image     []byte
}

type ModelProvider interface {
	Recognize(ctx context.Context, req ImageRequest) (rawText string, retryable bool, err error)
}
```

`ModelProvider` is not a public library port. It decouples CAPTCHA OCR
orchestration (validation, retries, answer extraction) from vendor wire
protocols, with bundled implementations for `chat_completions`, `responses`, and
`anthropics`.

## Request design

The adapter sends one JSON `POST` to the configured endpoint:

- the configured model identifier;
- one user message containing a text instruction and an `image_url` content
  part whose value is a `data:<media-type>;base64,<image>` URI;
- `max_tokens` from `max_output_tokens`;
- `temperature` fixed at `0`;
- `thinking: {"type": "disabled"}` when `disable_thinking` is true (the
  default);
- `response_format: {"type": "json_object"}` when `json_response` is true (the
  default);
- `Authorization: Bearer <resolved-key>`.

The default prompt is:

```text
Transcribe the characters shown in this CAPTCHA image exactly. Reply with only a JSON object of the form {"answer":"<text>"} and nothing else.
```

`prompt` may override it through trusted provider configuration. The request
does not ask for chain-of-thought, explanations, confidence, translation, or
code.

The `thinking` and `response_format` fields are part of the OpenAI-compatible
shape used by the default endpoint. Whether another compatible endpoint honors
them is endpoint-specific and unverified; the answer validation still applies
when they are ignored. `--captcha-thinking` enables thinking and raises the
output-token budget to 4096 for that invocation, because reasoning tokens are
consumed before the final JSON object is emitted.

## Response handling

The response must be HTTP 200. The provider requires exactly one choice. It
first looks for a JSON object containing a non-empty `answer` field, accepting
only that field and tolerating surrounding or trailing prose. If no such object
exists, it accepts a single non-empty plain line only when the content contains
no structural characters such as braces, brackets, quotes, or backticks. The
extracted value is passed to the shared `captcha.NormalizeAnswer` contract.

The provider rejects:

- an empty or refusal response;
- multiple choices, or prose with no explicit `answer` object;
- a bare answer wrapped only in a code fence, without the required object;
- multiple non-empty lines when no answer object is present;
- control characters, internal whitespace, or an oversized result.

An explicit `{"answer":"..."}` object may be surrounded by harmless decoration
such as a code fence or trailing prose; only the structured field is used. The
first valid answer object wins.

The provider does not use confidence claims or chain-of-thought. A model saying
that it solved the CAPTCHA is not evidence; only a valid answer returned by a
successful HTTP exchange can be submitted.

## Request flow

```mermaid
sequenceDiagram
    participant P as multimodal provider
    participant C as protocol client
    participant A as model API
    participant V as answer validator

    P->>P: validate challenge and bounds
    P->>C: prompt, MIME type, image bytes
    C->>A: authenticated chat-completions request
    A-->>C: bounded response
    C->>C: extract structured answer
    C-->>P: answer text
    P->>V: validate single-line answer
    V-->>P: accepted answer
```

The provider owns a dedicated HTTP client and does not reuse the Luogu
session's client, transport, connection pool, or session state. Redirects are
not followed, so the authorization header and image cannot be forwarded to
another origin. The API credential is sent only in the authorization header,
never in the URL.

## Retry policy

The client may retry transport failures, HTTP 429, and HTTP 500, 502, 503, or
504 within `max_transport_retries`, using bounded exponential backoff starting
at 200 ms and capped at 2 seconds. Each retry reuses the same request body and
challenge image.

It does not:

- retry malformed model output, an empty answer, or an invalid extracted value;
- retry authentication failures or non-transient HTTP statuses;
- follow a redirect;
- submit to Luogu again;
- reuse an answer for another challenge.

The total attempt count is `max_transport_retries + 1`. A failure remaining
after the bound returns `ErrCaptchaRequired`. If the submission CAPTCHA branch
remains unsolved, `SubmissionExecutor` stops after its own retry bound; the
caller can start a new submission operation later.

## Privacy and security

Sending a challenge to an external model is explicit opt-in through provider
selection. Configuration and diagnostics must make that egress visible.

- The provider sends the image, fixed prompt, model name, and API credential.
- It does not send the Luogu password, session state, request-authentication
  metadata, problem ID, source code, or session snapshot.
- No Luogu session state is attached to the model request.
- It never logs the image, base64 request body, authorization header, raw model
  response, or final answer.
- Request and response bodies are bounded.
- The API key exists only as a resolved secret in memory and is redacted from
  errors. A literal `api_key` may be supplied in configuration files; it is
  redacted from `config show` output.
- No challenge image is persisted by default after the request completes.
- External provider retention and training behavior remains outside LGC's
  control and must be described by the chosen service.
- If challenge images must not leave the machine, use the command provider with
  a user-supplied local program instead. No local model is bundled.

## Errors

| Condition | Error path |
|---|---|
| Missing endpoint, model, or API credential (literal key or reference) | `ErrPlugin` at construction |
| Secret resolution failure | `ErrPlugin` without revealing the reference value |
| Request timeout or cancellation | `ErrCaptchaRequired` |
| TLS, authentication, redirect, or non-retryable HTTP failure | `ErrCaptchaRequired` |
| Response above bound or malformed JSON | `ErrCaptchaRequired` |
| No single structured answer | `ErrCaptchaRequired` |
| Invalid or oversized answer text | `ErrCaptchaRequired` |
| Transient failures exhausted | `ErrCaptchaRequired` with the attempt count |

Provider diagnostics may include the operation, a safe HTTP status, and the
attempt count. They never contain the key, prompt/image body, or raw response.

## Test expectations

The package tests cover the implemented subset of these expectations.

- The exact challenge MIME type and bytes reach the request body as a data URI.
- The request uses the configured model, `temperature: 0`, the output-token
  bound, disabled thinking, and JSON response mode by default.
- HTML, multiline, prose, and multiple-answer outputs are rejected.
- A valid structured answer passes shared validation.
- API keys are absent from errors, fixtures, logs, and configuration dumps.
- Transient failures respect the retry bound and cancellation.
- Authentication failures and redirects are not retried.
- Response size is bounded before decoding.
- Concurrent calls do not share result state or image buffers.
- A model failure never triggers an extra Luogu submission.
- The same challenge and answer contract applies as for the command provider.
