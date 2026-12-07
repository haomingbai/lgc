# OCR CAPTCHA Provider

## Provider identity

Provider ID: `lgc.captcha.ocr`

The provider sends one challenge image to a configured remote OCR API backend
and returns one CAPTCHA answer. It is the generated default provider
and is intended for deployments where remote image egress and an API credential
are acceptable.

The provider does not run a CV model locally. It makes no CUDA, GPU, or Torch
assumption; inference happens at the configured remote endpoint.

The wire protocol is owned by this plugin. The common library depends only on
`CaptchaSolver`; it does not know the OCR vendor or request schema.

## Configuration

```json
{
  "base_url": "https://api.deepseek.com",
  "api": "deepseek",
  "purpose": "text_recognition",
  "api_key": "<api-key>",
  "timeout": "60s",
  "max_response_bytes": 65536,
  "max_answer_bytes": 256,
  "max_transport_retries": 1
}
```

| Field | Rule |
|---|---|
| `base_url` | Base URL used to derive `endpoint` when `endpoint` is omitted; HTTPS, or HTTP only for a loopback test server; generated default `https://api.deepseek.com` |
| `endpoint` | Optional explicit URL overriding `base_url` + `/v1/tools/ocr`; HTTPS, or HTTP only for a loopback test server; credentials must not be embedded |
| `api` | OCR API backend; currently `deepseek` (default, selectable via `--captcha-ocr-api`) |
| `purpose` | Recognition mode: `text_recognition` (default) or `rich_layout_recognition` (selectable via `--captcha-ocr-purpose`) |
| `api_key` | Plaintext API key (generated default `""`; required non-empty when opening the solver, overrideable via `--captcha-api-key` or `--captcha-ocr-api-key`) |
| `timeout` | Required positive duration, including response-body read; generated default `60s` |
| `max_response_bytes` | Positive bound before JSON decoding; default 65536, maximum 64 MiB |
| `max_answer_bytes` | Positive bound after answer extraction; default 256, maximum 1 MiB |
| `max_transport_retries` | Non-negative bound for transient failures; default 0 in the provider, 1 in the generated configuration, maximum 10 |

A non-empty `api_key` is required when opening the solver (`NewSolver`), while
`ValidateConfig` allows an empty default placeholder so automatic default
configuration initialization, `config show`, and non-CAPTCHA commands succeed
before an API key is configured.
The plugin does not read environment variables for API keys.

## Internal client seam

The provider decouples CAPTCHA orchestration (challenge validation,
deadline/retry backoff, and answer normalization) from vendor wire protocols
through one internal `OCRProvider` interface:

```go
type OCRRequest struct {
	MediaType string
	Image     []byte
	Purpose   string
}

type OCRProvider interface {
	Recognize(ctx context.Context, req OCRRequest) (rawText string, retryable bool, err error)
}
```

`OCRProvider` is not a public library port. The current build ships the
`deepseek` backend; future OCR backends can be added behind `api` without
changing `Solver.Solve`.

## Request and response handling

For the `deepseek` backend, the adapter sends one `multipart/form-data` `POST`
to `endpoint` (or `<base_url>/v1/tools/ocr`) with:

- `purpose` form field (`text_recognition` or `rich_layout_recognition`);
- the challenge image file part with its verified MIME type;
- `Authorization: Bearer <api-key>` and `Accept: application/json`.

The response must be HTTP 200 JSON with a `pages` array. The recognized text is
extracted from the response and passed to the shared `captcha.NormalizeAnswer`
contract. Redirects are not followed, so the authorization header and image
cannot be forwarded to another origin.

## Retry policy

The client retries transport failures, HTTP 429, and HTTP 500, 502, 503, or 504
within `max_transport_retries`, using bounded exponential backoff starting at
200 ms and capped at 2 seconds. Each retry reuses the same challenge image and
never resubmits to Luogu.

It does not retry malformed responses, invalid answers, authentication
failures, non-transient HTTP statuses, or redirects.

## Privacy and security

- The provider sends only the challenge image, purpose, and API credential.
- It does not send the Luogu password, session state, CSRF token, problem ID,
  source code, or session snapshot.
- It owns a dedicated HTTP client and does not reuse the Luogu session
  transport.
- Images, answers, API credentials, and raw provider responses never appear in
  normal output or errors.
- If challenge images must not leave the machine, use
  [`lgc.captcha.command`](captcha-command.md) with a user-supplied local
  program instead.

## Errors

| Condition | Error path |
|---|---|
| Missing `base_url`/`endpoint`, unsupported `api` or `purpose`, or missing `api_key` | `ErrPlugin` at construction, or `ErrUsage` during config validation |
| Request timeout or cancellation | `ErrCaptchaRequired` |
| TLS, authentication, redirect, or non-retryable HTTP failure | `ErrCaptchaRequired` |
| Response above bound or malformed JSON | `ErrCaptchaRequired` |
| Invalid or oversized answer text | `ErrCaptchaRequired` |
| Transient failures exhausted | `ErrCaptchaRequired` with the attempt count |

## Planned extensions

1. **Additional OCR backends**: Add more `OCRProvider` implementations behind
   `--captcha-ocr-api` / `"api"` (for example, PaddleOCR, Tesseract HTTP
   services, or other hosted OCR APIs) with backend-specific path resolution
   from `base_url` when `endpoint` is omitted, without modifying `Solver.Solve`,
   retry/backoff, or answer normalization.
2. **Optional shared transport helpers**: Extract bounded response reading,
   transient HTTP status classification, and exponential backoff into
   `plugin/internal/` if additional HTTP CAPTCHA plugins are introduced.
