# Runtime Catalog

## Responsibility

The runtime catalog converts time-sensitive Luogu configuration into immutable
snapshots for language selection and judge-status interpretation.

It owns:

- fetching and parsing `GET /_lfe/config/auth`;
- runtime route templates;
- language metadata, including availability and O2 capability;
- record-status metadata, including terminality;
- the observed timestamp and provenance of a snapshot;
- atomic snapshot replacement.

It does not construct submissions, perform record observation, or contain a
network client for every caller.

## Why runtime data

Language IDs, disabled flags, O2 capability, and record statuses can change
without a client release. A compiled enumeration would eventually submit the
wrong language or misinterpret a record.

The offline snapshot is therefore a fallback and a test fixture. Before a
network submission, the CLI refreshes runtime configuration through an
authenticated session. Unknown or unproven O2 capability fails closed.

## Snapshot model

```go
type RuntimeSnapshot struct {
	ObservedAt time.Time
	Source     SnapshotSource
	Routes     map[string]string
	Languages  map[LanguageID]Language
	Statuses   map[int]RecordStatus
}

type Language struct {
	ID       LanguageID
	Type     string
	Name     string
	Family   string
	Disabled bool
	CanO2    bool
	FileExts []string
}

type RecordStatus struct {
	ID       int
	Type     string
	Name     string
	Short    string
	Terminal bool
}
```

The 2026-12-04 fetch produced 35 language entries, including the sentinel ID
`0` named `Invalid`, and 16 record-status entries.

The snapshot is immutable after publication. Collections are copied on entry so
callers cannot mutate shared state.

```mermaid
flowchart TD
    Embedded["embedded fallback"] --> Candidate["validated snapshot"]
    Runtime["GET /_lfe/config/auth"] --> Parse["bounded JSON parser"]
    Parse --> Validate["validate routes, IDs,<br/>names, and status data"]
    Validate --> Candidate
    Candidate --> Publish["atomic current snapshot"]
    Publish --> Language["language lookup"]
    Publish --> Status["status lookup"]
```

## Loading

```go
type Loader interface {
	Refresh(ctx context.Context, session *LuoguSession) (RuntimeSnapshot, error)
}

type Catalog struct {
	// private atomic snapshot
}

func NewCatalog(initial RuntimeSnapshot) (*Catalog, error)
func (c *Catalog) Current() RuntimeSnapshot
func (c *Catalog) Replace(snapshot RuntimeSnapshot) error
func (c *Catalog) LookupLanguage(value string) (Language, bool)
func (c *Catalog) LookupLanguageByExtension(extension string) (Language, bool)
func (c *Catalog) LanguageByID(id LanguageID) (Language, bool)
func (c *Catalog) RecordStatus(id int) (RecordStatus, bool)
```

`Refresh` uses the authenticated transport and a bounded response body. It
does not publish a partially parsed result. `Replace` validates the complete
candidate before one atomic swap.

The embedded fallback supplies the verified route table and status table but
no language entries. A submission therefore requires a successful runtime
refresh; the fallback cannot resolve a language by itself.

`Current` returns an immutable snapshot value. Long-running operations capture
one snapshot at the start so a concurrent refresh cannot change a decision
halfway through.

### No `_version` requirement

The 2026-10-24 capture included a `_version` query value supplied by the site's
client runtime. The 2026-12-04 verification requested
`GET /_lfe/config/auth` without that query and received the full route,
language, and status document. The loader therefore sends the path directly and
does not perform version discovery.

A failed refresh leaves the previous snapshot intact and returns an error. The
embedded snapshot is a route/status fallback, not a reason to accept stale
language metadata for a new submission.

## Language lookup

`LookupLanguage` resolves in this order:

1. a decimal numeric ID;
2. an exact, case-sensitive `type`;
3. an exact, case-sensitive `name`;
4. a case-insensitive `type`;
5. a case-insensitive `name`.

Each tier must produce a unique match. An ambiguous tier falls through to the
next, narrower tier. The lookup returns `found=false` when no tier resolves; it
never chooses a default language and never performs substring or fuzzy
matching.

Validation rejects:

- duplicate numeric IDs;
- duplicate case-insensitive names that would make name lookup ambiguous;
- missing IDs or names;
- language keys that do not match the embedded `id` field;
- invalid file-extension metadata if present.

Disabled languages remain available by explicit ID for diagnostics, but a
caller must check `Disabled` before submission. `SubmissionBuilder` performs
that check once as part of construction.

`LookupLanguageByExtension` resolves an enabled language from a file extension
using the `FileExts` metadata in `Current().Languages`:

1. normalize the input (and candidate extensions) with
   `strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))`;
2. return `found=false` immediately if the normalized extension is empty;
3. ignore entries with `Disabled == true`;
4. if one or more enabled languages match, return a copy of the matching
   language with the highest numeric `ID`.

This keeps extension inference deterministic and data-driven from the runtime
catalog without hardcoding language IDs or names.

## O2 capability

`canO2` is language metadata, not an inference from language family. The
captured configuration showed O2 capability for Pascal, C, C++ variants, Rust,
Haskell, and OCaml, and no capability for Java, Python, Go, Node.js, and several
other entries. On 2026-12-04, a C++20 submission with `enableO2: 1` reached
Accepted.

The rules are:

- an O2 request is rejected when the language is missing;
- an O2 request is rejected when `Disabled` is true;
- an O2 request is rejected when `CanO2` is false;
- execution never relies on an HTTP 200 response to imply that O2 was applied;
- the result's effective O2 state comes from the returned record.

See the [upstream O2 evidence](../../upstream.md#o2-capability).

## Record statuses

Status IDs, types, names, and short names come from `RecordStatus`. The client
does not hard-code a permanent verdict table.

The 2026-12-04 document contained 16 status entries. During parsing, statuses
`0` (Waiting) and `1` (Judging) are marked non-terminal and every other entry
is marked terminal. The embedded fallback uses the same rule. These values
remain runtime data rather than a compiled enum of verdicts.

If a returned status is absent from the snapshot or its metadata is malformed,
observation fails with `ErrMalformedUpstream` instead of guessing that it is
terminal. This avoids returning a partial judge result as a verdict.

## Route templates

Routes are parsed from runtime configuration into named templates. The client
substitutes only validated path parameters such as `pid` or `rid`. Runtime
routes must remain same-origin HTTPS paths; a route that changes origin or
scheme is rejected unless a future security decision permits it. The
configuration request itself uses the fixed same-origin path
`/_lfe/config/auth` and no query string.

Static protocol facts such as known headers remain code constants. Mutable
endpoint paths remain configuration.

## Atomicity and concurrency

- Parsing and validation happen outside the publish lock.
- Publication swaps one immutable snapshot.
- Readers never observe one map from an old snapshot and another from a new one.
- `ObservedAt` records when the upstream response was captured, not when a
  process started.
- A failed refresh leaves the previous snapshot intact and returns an error.

## Tests

- Embedded and runtime snapshots both validate through the same path.
- A malformed or partial refresh never replaces the current snapshot.
- Concurrent readers always observe a coherent snapshot.
- Numeric ID, exact type/name, and case-insensitive type/name tiers resolve the
  same language.
- An ambiguous lookup tier falls through to the next tier.
- Extension lookup normalizes whitespace, leading dots, and case, skips disabled
  languages, and picks the highest ID among enabled matches.
- Unknown and disabled languages remain distinguishable.
- O2 capability is taken from metadata, not family or name heuristics.
- Status terminality follows the snapshot rule (statuses `0` and `1` are
  non-terminal), not a compiled verdict list.
- Runtime routes cannot redirect credentials to another origin.
