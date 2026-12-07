# CAPTCHA Providers

## Responsibility

CAPTCHA providers turn one fetched image challenge into one answer. The common
library owns challenge acquisition, session-state updates, expiry, and the
decision to retry a login or submission. A provider owns only image-to-answer
conversion.

The release has three implementations behind the same interface:

| Provider ID | Strategy | Generated-config role | Detailed design |
|---|---|---|---|
| `lgc.captcha.ocr` | Send the image to a remote OCR API backend (DeepSeek `/v1/tools/ocr`) | Default | [captcha-ocr.md](captcha-ocr.md) |
| `lgc.captcha.multimodal` | Send the image and a constrained prompt to a remote multimodal model API (`chat_completions`, `responses`, or `anthropics`) | Alternative | [captcha-multimodal.md](captcha-multimodal.md) |
| `lgc.captcha.command` | Write the image to a private temporary path and invoke a trusted configured program | Alternative; runs a user-supplied executable | [captcha-command.md](captcha-command.md) |

By default (`captcha_strategy: "single"`), configuration selects one provider
for `login` and the conditional submission CAPTCHA branch. Users may also opt
into `captcha_strategy: "round_robin"` to alternate explicitly across a
configured list of providers (`captcha_providers`, defaulting to
`["lgc.captcha.ocr", "lgc.captcha.multimodal"]`). The library never silently
falls back to another solver because the strategies have different privacy,
latency, hardware, and failure behavior.

## Common interface

```go
// lib/domain
type CaptchaKind string

const (
	CaptchaLogin      CaptchaKind = "login"
	CaptchaSubmission CaptchaKind = "submission"
)

type CaptchaChallenge struct {
	Kind      CaptchaKind
	MediaType string
	Image     []byte
}

// lib/port
type CaptchaSolver interface {
	Solve(ctx context.Context, challenge domain.CaptchaChallenge) (string, error)
}
```

The challenge bytes are exactly what the upstream challenge response returned.
The provider does not refetch the image or mutate Luogu session state. The
library retains ownership of the input slice for the duration of the call; a
provider must copy it if work continues beyond return.

```mermaid
flowchart LR
    Core["auth / submission core"] -->|"one challenge"| Port["CaptchaSolver"]
    Port --> OCR["OCR provider"]
    Port --> Model["multimodal provider"]
    Port --> Command["command provider"]
    OCR -->|"image"| OCRAPI["OCR API"]
    Model -->|"image + prompt"| API["multimodal API"]
    Command -->|"image path"| Program["external program"]
    OCRAPI -->|"one answer"| Port
    API -->|"one answer"| Port
    Program -->|"one answer"| Port
    Port -->|"answer or error"| Core
```

## Answer contract

All three providers return the same value shape, and the core applies the same
validation through `captcha.NormalizeAnswer`:

- output must be valid UTF-8;
- surrounding whitespace, line terminators, and internal space separators are
  removed before checking the byte bound;
- remaining characters are not lowercased, reordered, or guessed;
- empty output, multiple lines, control characters, or output above the
  configured bound are failures;
- the shared default bound is 256 bytes; a provider may apply a smaller
  explicit bound, and the command provider also bounds captured stdout;
- no answer is cached or reused after the call.

Answer validation is exercised by the shared `lib/captcha` tests. The core
does not know whether the answer came from a program or a model.

The authoritative normalization helper lives in the common library. The login
and submission workflows call it once immediately after `Solve`; a provider may
call the same helper for early failure, but the core still validates the value
it receives. A custom provider cannot bypass the final answer constraints.

## Configuration

Provider selection is explicit. The generated default selects the remote OCR
provider:

```json
{
  "captcha_strategy": "single",
  "plugins": {
    "captcha": "lgc.captcha.ocr"
  },
  "plugin_config": {
    "lgc.captcha.ocr": {
      "base_url": "https://api.deepseek.com",
      "api": "deepseek",
      "purpose": "text_recognition",
      "api_key": "<api-key>",
      "timeout": "60s"
    }
  }
}
```

The multimodal model provider is also pre-populated with defaults and can be
selected explicitly:

```json
{
  "plugins": {
    "captcha": "lgc.captcha.multimodal"
  },
  "plugin_config": {
    "lgc.captcha.multimodal": {
      "base_url": "https://api.deepseek.com",
      "api": "chat_completions",
      "model": "<model-name>",
      "api_key": "<api-key>",
      "timeout": "60s"
    }
  }
}
```

Set `api_key` directly in `config.json` or override it on the command line with
`--captcha-api-key`, `--captcha-ocr-api-key`, or
`--captcha-multimodal-api-key`; the host redacts `api_key` from `config show`
output.

The external-command provider uses the same selection mechanism:

```json
{
  "plugins": {
    "captcha": "lgc.captcha.command"
  },
  "plugin_config": {
    "lgc.captcha.command": {
      "executable": "<trusted-executable>",
      "args": ["<fixed-argument>", "{image}"],
      "timeout": "20s"
    }
  }
}
```

The command provider has no implicit default executable and no bundled
recognition program. A missing, invalid, or unreachable selected provider fails
during resource generation or when the first challenge is solved.

Provider configuration contains no Luogu password, session state, or CAPTCHA
answer. Remote CAPTCHA providers receive only their configured `api_key` and
challenge image bytes.

## Lifecycle and concurrency

- A solver factory validates configuration before solving a challenge: `login`
  opens the configured solver eagerly during resource generation, while `submit`
  opens it lazily on the first upstream `403 InvalidCaptchaException` challenge
  so unchallenged submissions succeed even when the configured solver has an
  unpopulated `api_key`.
- A solver may receive concurrent `Solve` calls; each call has an independent
  temporary resource and cancellation path.
- One `Solve` call produces at most one answer.
- A timeout, process failure, API failure, or invalid answer returns a typed
  CAPTCHA error.
- Caller cancellation stops a `Solve` call and removes its temporary
  resources.
- The provider never starts a background retry of the submission itself.

## Failure boundaries

| Condition | Result |
|---|---|
| Selected provider invalid or missing configuration (`login`) | `ErrPlugin` or a configuration usage error before login |
| Selected provider invalid or missing configuration (`submit`) | Unchallenged submission proceeds; an upstream challenge opens the solver lazily and fails as `ErrPlugin` |
| No provider selected for `login` | `ErrPlugin` during resource generation, before the password prompt |
| No provider selected for `submit` | Submission proceeds; an upstream challenge then fails as `ErrCaptchaRequired` |
| Challenge image empty | `ErrCaptchaRequired` |
| Solver timeout or cancellation | `ErrCaptchaRequired`, wrapping the cause |
| Solver exits abnormally or the API fails | `ErrCaptchaRequired` |
| Solver produces invalid output | `ErrCaptchaRequired` |
| Login challenge answer rejected | The authentication flow obtains a fresh challenge while login attempts remain |
| Submission CAPTCHA retry rejected | `SubmissionExecutor` stops after its retry bound; it does not submit again |

A transient failure inside the OCR or multimodal HTTP client may be retried
within that solver call. That retry reuses the existing image and does not
resend the Luogu submission.

## Hardware and privacy

- No local recognition model is bundled. The command provider runs a
  user-supplied executable and makes no assumption about the program's
  implementation or hardware; the user is responsible for it.
- The OCR and multimodal providers do not run a local CV model and therefore
  assume no local accelerator. They send the challenge image to the configured
  remote endpoint, which is an explicit user choice.
- None of the implementations receives the account password or authenticated
  Luogu session state.
- The command provider treats the program as trusted local code and passes only
  a restrictive image path plus explicitly configured arguments.
- The OCR and multimodal providers use HTTPS with normal certificate
  verification and reject redirects.
- Images, answers, API credentials, process arguments containing secrets, and
  raw provider responses never appear in normal output or errors.
- Challenge files and in-memory image copies are removed after each attempt.
- A challenge page cannot select, configure, or launch a provider.

## Contract test expectations

The package tests cover the implemented subset of these expectations; every
provider change must preserve the full contract.

- All providers satisfy the same challenge and answer contract.
- Empty, multiline, control-character, and oversized answers fail.
- Surrounding and internal space separators are stripped before length checks.
- Cancellation returns promptly and removes provider resources.
- Concurrent calls do not share challenge files or mutable image buffers.
- Provider errors never include secrets or raw responses.
- A solver failure never causes a duplicate Luogu submission.
- No recognition model or third-party runtime is bundled with LGC.
