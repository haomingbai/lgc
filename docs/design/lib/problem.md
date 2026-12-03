# Problem Model

## Responsibility

The problem module keeps problem identity separate from optional content and
from the network operation that fetches content.

```go
type Problem struct {
	ID              string
	Name            string
	Difficulty      int
	Tags            []int
	Content         *ProblemContent
	Samples         []ProblemSample
	Limits          ProblemLimits
	AcceptLanguages []LanguageID
	TotalSubmit     int
	TotalAccepted   int
}

type ProblemContent struct {
	Background   string
	Description  string
	InputFormat  string
	OutputFormat string
	Hint         string
}
```

`ID` is the only field required for source-code submission. `Content == nil`
means content is absent or was not downloaded; absence never blocks
submission. The remaining fields are populated only by a content load.

## Data-only model

`Problem` does not:

- fetch itself;
- tokenize or normalize its ID;
- parse HTML or JSON;
- enforce language restrictions;
- submit source code.

The CLI creates `Problem{ID: pid}` directly for `submit`. This is valid because
the verified direct-submission flow does not request `GET /problem/{pid}`.

## Content loader

Problem-content fetching remains a public plugin port because extraction is
optional and can evolve independently:

```go
type ProblemLoader interface {
	Load(ctx context.Context, problemID string) (Problem, error)
}
```

The bundled `lgc.problem.http` loader implements the port; the CLI registers it
and selects it by default for the `problem` command. The loader receives only
an authorized request capability supplied by its factory. It returns a new
`Problem` and does not mutate an existing value.

## Upstream request

The loader requests the content-only JSON representation:

```http
GET /problem/<pid>?_contentOnly=1 HTTP/2
Host: www.luogu.com.cn
Accept: application/json, text/plain, */*
X-Requested-With: XMLHttpRequest
X-Lentille-Request: content-only
Referer: https://www.luogu.com.cn/
```

The 2026-12-04 verification fetched this document anonymously. When a saved
session exists the CLI passes the same authorized requester, so a logged-in
cookie jar may also be used.

The loader parses `data.problem`:

| Field | Mapping |
|---|---|
| `content.name`, `title` | `Problem.Name`, falling back to the requested ID |
| `content.background` | `ProblemContent.Background` |
| `content.description` | `ProblemContent.Description` |
| `content.formatI` | `ProblemContent.InputFormat` |
| `content.formatO` | `ProblemContent.OutputFormat` |
| `content.hint` | `ProblemContent.Hint` |
| `samples` | `[]ProblemSample` as input/output pairs |
| `limits.time` | `ProblemLimits.TimeMS`; the value is treated as milliseconds |
| `limits.memory` | `ProblemLimits.MemoryKB`; the value is treated as kilobytes |
| `acceptLanguages` | `AcceptLanguages` |
| `difficulty`, `tags` | matching fields |
| `totalSubmit`, `totalAccepted` | matching totals |

The response body is bounded twice: the shared session rejects bodies above
8 MiB, and the loader applies a separate bound (4 MiB by default, configurable
up to 64 MiB).

## Content semantics

- A successful content load returns a non-nil `Content`.
- A response that is HTML, lacks `data.problem`, or has no usable statement
  text is a typed parse or content error; it is not silently returned as empty
  content.
- A malformed sample pair is an error rather than a partially populated
  problem.
- Language hints extracted from a problem response are advisory. The runtime
  catalog remains authoritative for whether the client may submit.
- Content is treated as untrusted text and is not interpolated into logs.
- The loader bounds response size and parsing time.

## Authentication

The loader receives only an authorized request capability; it cannot read a
stored password or replace the session's cookie jar. The observed content-only
JSON request works without an authenticated session, but the same capability is
used when a saved session is available.

## Tests

- `Problem{ID: "<pid>"}` is a valid submission input.
- Submission does not call the loader.
- Loader errors never mutate a supplied problem.
- HTML or a malformed envelope cannot be represented as a successful empty
  load.
- A malformed sample pair cannot be represented as a successful load.
- Advisory page language restrictions cannot override runtime language policy.
- Unauthorized responses map to `ErrUnauthenticated`.
