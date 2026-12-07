# External Command CAPTCHA Provider

## Provider identity

Provider ID: `lgc.captcha.command`

The provider writes one challenge image to a restrictive temporary file and
invokes a configured executable with the absolute image path. It reads one
answer from standard output.

This provider intentionally provides an automation boundary, not a sandbox.
The configured executable is trusted local code chosen by the user. No
recognition model is bundled; the program is entirely user-supplied and LGC
makes no assumption about its implementation or hardware.

## Configuration

```json
{
  "executable": "<trusted-executable>",
  "args": ["<fixed-argument>", "{image}"],
  "timeout": "20s",
  "working_dir": "<optional-directory>",
  "env_allowlist": ["<explicit-variable>"],
  "max_stdout_bytes": 4096,
  "max_stderr_bytes": 4096
}
```

| Field | Rule |
|---|---|
| `executable` | Required; resolved with `exec.LookPath` at provider construction, never a shell expression |
| `args` | Required array of literal arguments containing exactly one argument that is `{image}` |
| `timeout` | Optional positive duration; defaults to `20s` when omitted; further bounded by the caller context |
| `working_dir` | Optional existing directory used as the child's working directory |
| `env_allowlist` | Optional exact environment variable names inherited by the child |
| `max_stdout_bytes` | Positive answer-size bound; default 4096, maximum 16 MiB |
| `max_stderr_bytes` | Positive diagnostic-size bound; default 4096, maximum 16 MiB; stderr is not normally printed |

The command host does not interpolate shell syntax, redirects, pipes, globs, or
environment variables. The image path replaces the `{image}` array element
verbatim.

Literal arguments are non-secret configuration. A program that needs a
credential must obtain it from an explicitly allowlisted child environment or
its own platform credential store, not from an argument that could appear in a
process listing.

For example, the effective process invocation is equivalent to:

```text
<trusted-executable> <fixed-argument> <absolute-image-path>
```

No `sh -c` or equivalent is used. This prevents challenge data or a filename
from becoming executable shell syntax.

## Challenge file

For each call the provider:

1. rejects an empty challenge image or one larger than 8 MiB;
2. creates an unpredictable per-call directory with owner-only permissions;
3. writes the image bytes unchanged to an owner-only file;
4. resolves and passes the absolute file path;
5. runs the program;
6. removes the file and directory on every return path.

The captured challenge is JPEG, so `image/jpeg` maps to `.jpg`. Other media
types use a safe extensionless file; the extension is never guessed from
untrusted input. The path is an ephemeral capability. It is not written to
ordinary logs, and the child process must finish reading it before exit.

## Process contract

```mermaid
sequenceDiagram
    participant S as CaptchaSolver
    participant F as temporary file
    participant P as child program

    S->>F: write image, owner-only permissions
    S->>P: CommandContext(executable, args, image path)
    P-->>S: stdout answer or nonzero exit
    S->>S: validate bounded single-line answer
    S->>F: delete file and directory
```

Execution rules:

- `exec.CommandContext` is created directly with an executable and argument
  array.
- The child receives an environment containing only names in `env_allowlist`
  that are present in the parent environment; otherwise the environment is
  empty.
- The image path is not passed through an additional shell parser.
- Standard input is empty; the provider does not forward its own input.
- Standard output and standard error are read into bounded buffers.
- A zero exit status and a valid answer are both required.
- A nonzero exit error reports only the exit status and a safe message. Captured
  stderr is never echoed.
- Timeout or cancellation terminates the child. On Unix the child runs in its
  own process group and the whole group is killed; on other platforms the direct
  child is killed. A two-second wait delay bounds descendant cleanup.
- Cleanup runs after success, nonzero exit, timeout, and cancellation.

## Answer handling

The provider passes standard output to `captcha.NormalizeAnswer` with the
configured stdout bound. Surrounding whitespace and internal spaces are
stripped before checking length; an empty, multiline, control-bearing, or
oversized answer fails.
If the output buffer overflowed, the call fails even if the captured prefix
would otherwise look valid. The provider never returns partial stdout as a
successful answer.

## Secret and environment handling

The child does not inherit the full coordinator environment by default. This
prevents accidental exposure of Luogu credentials, unrelated API keys, proxy
credentials, or test variables.

`env_allowlist` names exact variables the program needs. Values are inherited
only when present, and variable names or values are never printed. The library
does not pass session state or request-authentication metadata through
environment variables.

The executable can still read any resource available to its operating-system
user. Documentation must not describe this provider as a security sandbox.

## User-supplied program

LGC ships no local recognition model or third-party runtime for this provider.
Any executable that follows the contract can be configured:

```text
<executable> <configured-args-with-one-{image}-placeholder>
```

The program must read the image path, print exactly one answer line to
standard output, and exit zero. It may implement any recognition strategy and
run on any hardware the user chooses; LGC neither bundles nor evaluates it.
Because the generated configuration no longer contains a command-provider
program, select the provider explicitly and supply at least `executable` and
`args`. `timeout` defaults to `20s` when omitted; `max_stdout_bytes` and
`max_stderr_bytes` default to 4096. Use `env_allowlist` for any environment
variables the program needs; the child starts with an otherwise empty
environment.

The OCR (`lgc.captcha.ocr`, default) and multimodal (`lgc.captcha.multimodal`)
providers are intended for deployments where an API credential and remote image
egress are acceptable.

## Errors

| Condition | Error path |
|---|---|
| Missing executable or invalid arguments | `ErrPlugin` at provider construction, or a configuration usage error |
| Temporary file creation or write failure | `ErrCaptchaRequired` |
| Program cannot start | `ErrCaptchaRequired` |
| Nonzero exit | `ErrCaptchaRequired` with the exit status only |
| Timeout or cancellation | `ErrCaptchaRequired`, wrapping context state |
| Empty or malformed answer | `ErrCaptchaRequired` |
| Standard output exceeds its bound | `ErrCaptchaRequired` |
| Standard error exceeds its bound | Truncated at the bound; never surfaced or treated as an answer |

The provider never returns partial stdout as a successful answer.

## Test expectations

The package tests cover the implemented subset of these expectations.

- The argument array is preserved without shell expansion.
- Exactly one image path placeholder is required.
- The assigned image path is absolute and exists only for the call.
- File and directory permissions are owner-only on supported platforms.
- Cleanup occurs after success, failure, timeout, and cancellation.
- A process that ignores cancellation is terminated by the provider.
- The child environment contains only explicitly allowed names.
- Large or multiline stdout is rejected.
- Concurrent calls receive distinct paths and answers.
- Error text contains neither the answer nor a secret environment value.
