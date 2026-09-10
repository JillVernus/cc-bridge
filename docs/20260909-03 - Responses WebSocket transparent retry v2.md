# Responses WebSocket Transparent Retry (v2)

Supersedes `20260909-02 - Responses WebSocket transparent retry.md`. v2 incorporates a
source review by the Codex agent in `w16:p1` plus the follow-up discussion that
resolved four disputed points.

## Background

Codex startup/prompt bursts produce recurring 502s on API-key Responses channels
(`2:520958-Pro`, `3:whisk-pro`). Root cause, isolated 2026-09-09, is **not** a
CC-Bridge defect: the upstream relay allows only **one in-flight response per API
key** and kills the excess connections at TCP level with no WebSocket close frame and
no error event.

Reproduced with a plain Python `websocket-client` directly against the relay,
CC-Bridge entirely out of the path, replaying real captured Codex frames:

| Concurrency | Keys | Result |
| --- | --- | --- |
| 1 | 1 | succeeds (streamed 60s+) |
| 2 | 1 key | 1 dropped @ 1080ms, zero frames |
| 3 | 1 key | 2 dropped @ 939ms / 1337ms |
| 2 | 2 distinct keys | both survive (repeated twice) |

Idle open connections do not consume the slot; only an in-flight response does.

### Two failure modes

- **Mode A — no upstream data message observed** (13 of 24). Nothing was relayed
  downstream and no `resp_` id was seen.
- **Mode B — frames then EOF** (11 of 24). Upstream returned a real
  `response.created` with a 55-char `resp_...` id and `status: in_progress`, so the
  request reached the model and is probably billed.

> **Safety caveat (revised in v2).** Mode A establishes only that *CC-Bridge observed
> no response frames*. It does **not** prove the upstream never accepted, executed, or
> billed the request — the relay may have accepted it before its own response
> connection failed. Replay therefore carries residual duplicate-execution and
> duplicate-billing risk. This is why the feature ships **opt-in and default-off**.

> `firstTokenDurationMs == 0` is a useful triage hint in the admin table but is **not**
> an exact zero-frame detector: terminal events are excluded from `firstPayloadTime`
> (`observeFirstTokenPayload`, ~line 876) and the value is integer milliseconds.
> Retrospective classification must use actual event evidence from the debug log.

### Rejected alternatives

- **More API keys** — proven to work, but needs `keyLoadBalance: round-robin`
  (currently empty → defaults to `failover` → always key #1), one key per concurrent
  request, and may conflict with provider tiering.
- **Channel rate limit = 1** — `ChannelRateLimiter` is a fixed-window *RPM* counter,
  not a concurrency gate. Released by wall clock in `releaseLoop`, never by
  completion; there is no `Release()`. Also invoked once per WebSocket *connection*
  at handshake (`responses_websocket.go:100`), not per `response.create`.
- **New per-key concurrency gate at `response.create`** — considered seriously and
  rejected. With one key it cannot admit the interactive request while a background
  response holds the slot, and the Luna memory-consolidation task streams 60s+, so it
  would block the user's turn behind background work. Priority queuing only helps
  before the background work starts; avoiding the blockage needs extra capacity or
  safe preemption. Reviewer concurred and now also prefers bounded retry.
- **Composite model routing** — supported over WebSocket, but the two concurrent Luna
  tasks are the *same* model, so model-based routing cannot separate them.

## Approach

When the upstream connection dies with an **abnormal close** and **no upstream data
message of any kind has been observed** for the pending `response.create`, silently
redial and resend. Codex never sees the failure, no error row is written, and the
circuit breaker sees no failure.

### Retry eligibility (tightened in v2)

All must hold:

1. The relay error is `side == "upstream"`, `operation == "read"`, **and** the
   underlying error is an abnormal closure / unexpected EOF. `responsesWebSocketRelayError`
   preserves *every* read error (`proxyResponsesWebSocketFrames`, ~line 1261), so
   clean close frames and ordinary read errors must be excluded explicitly.
2. **No upstream data message observed at all** for the pending request — including
   `codex.rate_limits`, `codex.response.metadata`, and error messages. Note this is
   *messages observed*, not *frames successfully relayed*: the tracker observes
   upstream events **before** the client write (~line 1283), so a
   completion/error can already have finalised the log while a "relayed" counter is
   still zero.
3. A `response.create` is pending (sent upstream, no terminal event seen).
4. `attempt < maxAttempts`.
5. The client connection has not been closed or cancelled.

**A locally imposed deadline is never a retry trigger.** A slow-but-accepted request
may still be running upstream; resending it would duplicate execution and billing.
Only an observed abnormal transport failure qualifies.

### Retry state ownership (changed in v2)

Retry state lives in **transport-owned** local state, never in
`responsesWebSocketLogTracker`. `observeClientMessage` returns early when
`manager == nil` (~line 769), so storing the pending payload there would make
transport correctness depend on logging being enabled and on exactly one request
being tracked.

Transport state: pending outbound payload, attempt count, and
`upstreamDataMessageObserved`.

The pending payload must be the **exact effective outbound bytes** — after
`sanitizeCodexOAuthWebSocketClientPayload` and any composite model remapping. Do not
re-apply transformations on each attempt.

### Channel and credential (resolved in v2)

**Pin the channel; let the credential rotate.** `buildResponsesWebSocketUpstream`
re-runs `GetNextResponsesAPIKey` on redial (~line 605). Because the limit is
per-key, rotating to another authorised key is exactly what lands the retry on a free
slot — this is a feature here, not a hazard. Rotation does not make replay
duplicate-safe, and continuation state is not portable across keys.

### Session lifecycle (changed in v2)

Register a **session-level close handle** with `activeResponsesWebSockets` *before*
the retry loop begins, not after it settles. Deferring registration would leave a
session invisible to `CloseByChannel` (`responses_websocket_connections.go:68`) while
it waits for its first frame or backs off, after which it could redial and register
behind the admin's back.

The handle must therefore hold a *mutable current upstream* rather than the immutable
pointer in `responsesWebSocketConnection` (`responses_websocket_connections.go:28`),
and closing it must **prevent dialing or installing a replacement**, not merely close
the connection that exists now. `closeOnce` semantics need deliberate handling.

### Client cancellation during backoff (added in v2)

Nothing reads `clientConn` during the confirm/backoff window, so a client disconnect
or cancellation would go unnoticed and we would resend an abandoned request. A
minimal client reader must stay live across the retry window, buffering frames.

This is the one piece of Phase 2 infrastructure that Phase 1 genuinely needs; the
"purely synchronous wrapper" framing in v1 was wrong.

### Retry budget

- `maxAttempts` counts **total attempts**, not retries. Default `1` (= off).
- Short jittered backoff (250–750ms). Production evidence: Codex's own retries
  succeed 1–2s after a drop, repeatedly, so the slot frees quickly in practice.
  Treat this as empirically useful, **not guaranteed** — a 60s+ stream can still hold
  the slot.
- Bound total added latency; a reconnect that also rotates the key has a materially
  better chance than merely waiting, and the two should be distinguishable in logs.
- Keep **one logical log row** and preserve end-to-end duration.

## Phases

### Phase 1 — first-request retry

Covers a drop on the first `response.create` of a connection. Every Mode A failure in
the captured artifacts with recoverable connection identity (3 of 3, keyed by
`sec-websocket-key`) was in this position.

**Stated limitation:** "first create" includes the `generate: false` prewarm. A
successful prewarm followed by a failed real turn on the same connection is **Phase 2**,
not Phase 1 — and that is exactly the `CONN11` / `astra_turn` case from the burst
replay. Phase 1 alone does not cover it.

Reusing `readFirstResponsesCreateFrame` (~line 460) requires three fixes; it is not
transparently reusable:

- It applies a 60s deadline absent from the direct relay — clear the temporary read
  deadline after successful confirmation.
- It caps at 8 preceding messages with **no byte cap** — add one.
- It loses the text/binary message type; the composite replay writes everything as
  `TextMessage` (~line 426). Preserve the original type.

Ordering must be explicit: buffered pre-create messages are replayed **in original
order, before** the create. (The existing composite code already does this correctly —
`append(append([][]byte{}, pendingFrames...), firstFrame)`; only v1's wording was
ambiguous.) The first consumed upstream message must be observed by the tracker and
forwarded **exactly once** before the normal relay takes over. After a Gorilla read
timeout, close that connection rather than resuming reads on it.

### Phase 2 — mid-session retry (optional)

Requires making the upstream swappable while the client connection survives. Both
relay goroutines `defer closeBoth()` and capture the original upstream pointer, and
the client reader can sit blocked in `ReadMessage()` (`proxyResponsesWebSocketFrames`,
~line 1230), so calling the relay again risks two readers on the client connection.
Interrupting it with a read timeout is not a safe reusable-reader mechanism.

A persistent client reader does **not** necessarily need two write mutexes: a
coordinator that exclusively owns upstream writes (including retries) provides
serialisation by ownership.

## Steps

- [ ] Step 1: Transport-owned retry state (pending effective payload, attempt count,
      `upstreamDataMessageObserved`). Not in the log tracker.
- [ ] Step 2: `isRetryableUpstreamDrop` per the tightened eligibility rules above,
      including abnormal-close classification.
- [ ] Step 3: Session-level close handle with mutable current upstream; registered
      before the retry loop; closing blocks replacement dials.
- [ ] Step 4: Live client reader across the confirm/backoff window; abort on client
      cancellation and record 499 without a scheduler failure.
- [ ] Step 5: Phase 1 confirm-and-retry loop, with the three
      `readFirstResponsesCreateFrame` fixes and explicit replay ordering.
- [ ] Step 6: Suppress the failure signal on successful retry; call
      `markUpstreamRequestSent` on the successful attempt; record failure only after
      attempts are exhausted.
- [ ] Step 7: `retryCount` end-to-end — DB migration, insert/update/select, event
      payloads, frontend API types, live-row updates.
- [ ] Step 8: Per-channel `responsesWebSocketRetryAttempts` — create/update DTOs,
      validation, API serialisation, defaults, persistence, round-trip tests. Default
      `1` (off). For composite, the option belongs to the **resolved target**, not the
      composite.
- [ ] Step 9: Ensure the continue-thinking fold branch (~line 158, *after* connection
      setup) bypasses first-frame consumption entirely while it stays out of scope.
- [ ] Step 10: Apply to `serveCompositeResponsesWebSocket`.
- [ ] Step 11 (Phase 2, optional): relay restructure per above.

## Tests

`responses_websocket_retry_test.go`, table-driven, `gin.SetMode(gin.TestMode)` +
`httptest` + a fake upstream that drops with zero frames on attempt 1:

- happy path: client sees one clean stream, one log row, `retryCount=1`, no scheduler failure
- retry disabled (default) — behaviour identical to today
- attempts exhausted → error row + scheduler failure
- **Mode B: frames already observed → must NOT retry**
- clean close frame → must NOT retry
- read timeout / local deadline → must NOT retry
- **logging disabled (`manager == nil`) → retry still works**
- log-manager initialisation failure
- client cancellation during backoff prevents resend; records 499
- admin channel-disable during backoff closes the session and blocks the replacement dial
- pre-create message ordering preserved; binary frames preserved; byte bound enforced
- credential rotation across attempts
- prewarm-vs-second-create behaviour (documents the Phase 1 limitation)
- first upstream message is an error / a completion

## Scope

| Area | File | Size |
| --- | --- | --- |
| Retry loop, transport state, client reader | `internal/handlers/responses_websocket.go` | ~180–220 |
| Session close handle (mutable upstream, blocked replacement) | `internal/handlers/responses_websocket_connections.go` | ~50 |
| `retryCount` end-to-end | `internal/requestlog/*`, migration, events payload | ~90 |
| Channel option end-to-end | `config.go`, `db_storage.go`, DTOs, validation | ~80 |
| Frontend | `AddChannelModal.vue`, `api.ts`, `locales/en.ts` | ~45 |
| Tests | `responses_websocket_retry_test.go` | ~320 |

Phase 1 realistically **~750–800 lines**, roughly double v1's estimate. v1 omitted the
migration/DTO/frontend-type integration work and the expanded test matrix. Phase 2
adds ~150–200 lines concentrated in the hot path.

## Out of scope

- Continue-thinking fold path (`foldResponsesWebSocketFrames`) — separate relay with
  its own per-round logging. Must be explicitly bypassed, not merely ignored.
- Mode B retries — the model already ran and was likely billed.
- Any change to routing, channel status, or key configuration.

## Risks

- **Residual duplicate execution/billing.** Zero observed frames does not prove
  non-execution. Mitigated by default-off, opt-in, bounded attempts, strict
  abnormal-close-only eligibility — not eliminated.
- **Regressing a working hot path.** `proxyResponsesWebSocketFrames` serves all
  Responses WebSocket traffic including OAuth channels currently at 28/28. Phase 1
  avoids touching it; Phase 2 does not.
- **Masking a real upstream outage.** Bounded attempts plus `retryCount` in the log
  keep it visible.
- **Phase 1 is incomplete by construction** — the prewarm-then-failed-turn case needs
  Phase 2.

## Commits

_(added after each commit)_
