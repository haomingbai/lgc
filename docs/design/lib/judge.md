# Judge Observation

## Responsibility

Judge observation acquires the record for an accepted RID, polls until a
terminal runtime status, and returns one coherent `JudgeRecord`. The reducer
can also merge optional advisory pushed updates, but no pushed-update provider
is bundled in this release; polling is the only observation path shipped.

`JudgeObserver` owns acquisition and policy. `RecordReducer` is an in-memory
component that turns canonical snapshots and advisory updates into one record.

The module does not construct submissions or define permanent status numbers.

## Inputs

```go
type JudgeObserver struct {
	session      *LuoguSession
	catalog      *Catalog
	recordRoute  string
	updateSource RecordUpdateSource // optional; unset in this release
	policy       ObservationPolicy
}

type ObservationPolicy struct {
	InitialPollDelay time.Duration
	MaxPollDelay     time.Duration
	PollTimeout      time.Duration
}

func (o *JudgeObserver) Observe(
	ctx context.Context,
	rid string,
) (JudgeRecord, error)
```

`recordRoute` comes from one validated runtime route snapshot. `updateSource`
is an optional public plugin port; the first-release CLI leaves it unset, so
observation uses HTTP polling only. The policy controls delay, backoff, and a
deadline local to observation; it does not change submission timeouts.

## Record model

```go
type JudgeRecord struct {
	RID        string
	Status     RecordStatus
	LanguageID LanguageID
	EnableO2   bool
	Compile    CompileResult
	Judge      JudgeResult
	ReceivedAt time.Time
}

type RecordUpdate struct {
	RID       string
	Fields    map[string]json.RawMessage
	ReceivedAt time.Time
}
```

The concrete model can use typed fields rather than a generic map. It preserves
unknown safe fields only if the public result needs them later. Internal maps
are copied and never shared with callers.

The parser accepts the observed record shape where top-level `score`, `time`,
and `memory` aggregates coexist with `detail.judgeResult`. When a detail value
is zero, the top-level aggregate is used as the fallback.

## Observation flow

```mermaid
sequenceDiagram
    participant J as JudgeObserver
    participant S as LuoguSession
    participant W as RecordUpdateSource
    participant R as RecordReducer
    participant C as Runtime Catalog

    J->>S: GET recordRoute with escaped RID
    S-->>J: canonical snapshot
    J->>R: ApplySnapshot(snapshot)
    opt update source selected (none bundled in this release)
        J->>W: Follow(ctx, RID)
        W-->>J: advisory RecordUpdate
        J->>R: ApplyUpdate(update)
    end
    loop until terminal or timeout
        J->>S: GET recordRoute with escaped RID
        S-->>J: canonical snapshot
        J->>R: ApplySnapshot(snapshot)
        J->>C: classify status
        C-->>J: terminal?
    end
    J->>R: Snapshot()
    R-->>J: coherent JudgeRecord
```

Observation always obtains a canonical snapshot before treating a pushed update
as useful. With no update source configured, as in this release, the loop polls
until terminality or timeout.

## Canonical snapshot precedence

HTTP record snapshots are canonical. Pushed updates are advisory and may be
partial, duplicated, stale, or out of order. The reducer rules below remain in
the code and tests for a future provider; they are not an active input path in
this release.

The reducer obeys these rules:

1. A snapshot for the same RID replaces prior snapshot-derived fields.
2. A terminal record never regresses to a non-terminal status.
3. A late update cannot overwrite fields supplied by a newer canonical
   snapshot.
4. Duplicate updates are idempotent.
5. Updates for a different RID are rejected.
6. Snapshot and update reads expose one coherent value, never a half-merge.

If upstream later exposes a monotonic record revision, the reducer can compare
it. The current verified data does not establish such a revision, so arrival
time and source precedence are explicit rather than guessed from status.

## Status classification

The runtime `RecordStatus` catalog decides whether to poll again.

- Runtime snapshots mark statuses `0` (Waiting) and `1` (Judging) as
  non-terminal and every other observed entry as terminal.
- Captured terminal statuses include compile and judge outcomes such as `2`,
  `6`, and `12`.
- These numbers are observations, not permanent client enums.
- An unknown status is `ErrMalformedUpstream`; it is not silently terminal.

The top-level response envelope status and the record's judge status are
different fields. Only the record status controls observation.

`compileResult.success=false` on a pending record does not imply Compile Error.
The overall record must be terminal before the verdict is finalized.

## Polling

Polling is the only observation path in this release and the required recovery
path for any future update provider.

- Perform the first canonical read immediately.
- Start later polls with a finite configured delay.
- Apply bounded exponential backoff with jitter.
- Respect the caller's cancellation and the observation timeout.
- Bound and decode each response independently.
- Refresh CSRF through the normal idempotent GET path when required.
- Stop when the runtime catalog marks the current status terminal.
- Do not spin when the record endpoint returns a retryable failure; propagate
  or back off within the stated policy.

The initial HTTP read is deliberately separate from later polling. It provides
a baseline even when a pushed update would arrive early; with no update source,
it is simply the first poll.

## Timeout

When a valid RID exists but the observation deadline elapses:

- return the latest coherent `JudgeRecord`;
- return an error wrapping `ErrJudgeTimeout`;
- preserve `terminal=false` in the safe result representation;
- never discard the RID or relabel the submission as failed.

The CLI maps this case to its dedicated observation-timeout exit status.

## Optional pushed updates (deferred)

Pushed updates are deferred in this release. No update provider is bundled or
selected, and the CLI rejects a non-empty `plugins.record_update`
configuration rather than silently ignoring it. The port and reducer remain so
a future provider can add advisory updates without changing canonical polling.

The historical capture used a WebSocket with a separate HTTP/1.1 upgrade
connection from the main HTTP/2 requests. It is evidence for a future provider,
not an available capability.

```mermaid
sequenceDiagram
    participant W as update provider
    participant N as underlying connection
    participant J as JudgeObserver

    W->>N: read message
    Note over W,N: blocking read is outside the provider lock
    N-->>W: payload
    W->>W: lock, snapshot handler and generation, unlock
    W->>J: deliver update
    Note over W,J: delivery is outside the lock
```

A future provider must follow these lifecycle rules:

- one reader owns the underlying read at a time;
- locks never cover blocking reads or callbacks;
- `Close` marks the provider closed and detaches the connection before closing;
- a generation value prevents late messages from an old connection;
- a closed channel is distinguishable from a temporary pause;
- provider work honors the observation context and does not outlive `Close`.

The captured evidence does not establish subscription messages, heartbeat
semantics, reconnect guarantees, or message ordering. A future provider must
not invent these. Any reconnect must be bounded, obtain a fresh canonical poll,
and preserve polling as the source of truth.

After one decompressed frame, the capture observed:

```text
0x10 + "Record:<rid>" + 0x01 + <record-json>
```

That framing is verified for the capture, not all future messages. Unknown
frames are ignored or classified by the provider without turning them into
verdicts.

## Errors

| Error | Meaning |
|---|---|
| `ErrUnauthenticated` | Record endpoint rejects the session |
| `ErrMalformedUpstream` | Invalid envelope, missing record, or unknown status |
| `ErrJudgeTimeout` | RID remains valid but no terminal status was observed |
| Context cancellation/deadline | Caller canceled observation |
| Transport error | A poll could not complete |

A future optional pushed-update provider error must not stop canonical polling.
If it is surfaced to the caller, it must be marked non-fatal and never replace
the terminal record. A canonical record read failure follows the configured
poll policy.

## Tests

- Polling-only observation reaches a terminal runtime status.
- Runtime status metadata, not a hard-coded verdict list, controls termination.
- A pending compile result is not prematurely classified as Compile Error.
- Terminal records cannot regress under a late update.
- Stale updates do not overwrite newer canonical fields.
- Updates for another RID are rejected.
- The reducer is race-free under concurrent snapshot and update inputs.
- Observation timeout returns the latest record plus `ErrJudgeTimeout` and
  preserves the RID.
- Cancellation ends observation and returns the caller's context error.
- The advisory reducer rules remain tested for a future update provider.
