# Responses WebSocket Transparent Retry

## Background

Codex startup/prompt bursts produce recurring 502s on API-key Responses channels
(`2:520958-Pro`, `3:whisk-pro`). Root cause was isolated on 2026-09-09 and is **not**
a CC-Bridge defect: the upstream relay allows only **one in-flight response per API
key**, and kills the excess connections at the TCP level with no WebSocket close
frame and no error event.

Reproduced with a plain Python `websocket-client` directly against the relay, CC-Bridge
entirely out of the path, replaying real captured Codex frames:

| Concurrency | Keys | Result |
| --- | --- | --- |
| 1 | 1 | succeeds (streamed 60s+) |
| 2 | 1 key | 1 dropped @ 1080ms, zero frames |
| 3 | 1 key | 2 dropped @ 939ms / 1337ms |
| 2 | 2 distinct keys | both survive (repeated twice) |

Idle open connections do not consume the slot; only an in-flight response does.

Two distinct failure modes appear in the request log, separable today via
`firstTokenDurationMs` on an errored row (see `ws-failure-mode-diagnostics`):

- **Mode A — zero upstream frames** (13 of 24 observed). Nothing was relayed
  downstream. No `resp_` id was ever minted. Most likely rejected at the relay's
  own gate before reaching the model.
- **Mode B — frames then EOF** (11 of 24). Upstream returned a real
  `response.created` with a 55-char `resp_...` id and `status: in_progress`, so the
  request **did** reach the model and is probably billed.

Only Mode A is safely retryable: nothing has been forwarded to Codex, and nothing
appears to have been charged upstream.

Rejected alternatives:

- **Add more API keys** — works (proven above) but requires `keyLoadBalance:
  round-robin` (currently empty → defaults to `failover` → always key #1), needs one
  key per concurrent request, and may conflict with the provider's tiering.
- **Channel rate limit set to 1** — `ChannelRateLimiter` is a fixed-window *RPM*
  counter, not a concurrency gate. `rpm=1` means one request per 60s, released by
  wall clock (`releaseLoop`), not by completion; there is no `Release()`. It is also
  invoked once per WebSocket *connection* at handshake
  (`responses_websocket.go:100`), not per `response.create`, so it cannot see the
  concurrency that actually matters.
- **Composite model routing** — supported over WebSocket, but the two concurrent
  Luna tasks are the *same* model, so model-based routing cannot separate them.

## Approach

When the upstream connection dies **before any frame of the current in-flight
response has been relayed to the client**, silently redial upstream and resend the
pending `response.create`. Codex never observes the failure, no error row is written,
and the circuit breaker sees no failure.

Delivered in two phases so the risky part is optional.

### Phase 1 — first-request retry (recommended first)

Covers the case where the drop happens on the first `response.create` of a
connection. Every Mode A failure in the captured production artifacts was in this
position (3 of 3 with recoverable connection identity, keyed by `sec-websocket-key`).

Does **not** touch the steady-state relay loop at all:

1. Upgrade the client.
2. Dial upstream.
3. Read client frames until the first `response.create` — reuse the existing
   `readFirstResponsesCreateFrame` helper (already used by the composite path;
   60s deadline, buffers up to 8 preceding frames).
4. Forward it, then wait for the first upstream frame under a short deadline.
5. On upstream read error with **zero** frames received: close the upstream conn,
   sleep a short jittered backoff, redial, resend. Up to `maxAttempts` (2).
6. Once the first upstream frame arrives, replay the buffered frames and hand off to
   `proxyResponsesWebSocketFrames` **unchanged**.

Backoff is required — an immediate retry just hits the same occupied slot.

### Phase 2 — mid-session retry (optional, higher risk)

Covers zero-frame drops on later requests of a reused connection. Observed in the
burst replay (`astra_turn`, position #2), so Phase 1 alone is not complete.

Requires restructuring `proxyResponsesWebSocketFrames` so the upstream connection is
swappable while the client connection survives. Current shape closes both via
`closeBoth()`, and the client-read goroutine is blocked in `clientConn.ReadMessage()`,
so it cannot simply be restarted against a new upstream. Needs:

- a persistent client-reader goroutine feeding a channel,
- a swappable upstream reader/writer,
- serialised writes on both connections (client writes already use `clientWriteMu`;
  upstream writes would need the same).

## Steps

- [ ] Step 1: Add `pendingCreate []byte` and `relayedFrames int` to
      `responsesWebSocketLogTracker`; reset both in `observeClientMessage`, increment
      `relayedFrames` after a successful upstream→client write. Do not reuse
      `debugRequest` (it is debug-scoped by name and intent).
- [ ] Step 2: Add `isRetryableUpstreamDrop(err, tracker, attempt)` — true only when
      the error is a `responsesWebSocketRelayError` with `side=="upstream"` and
      `operation=="read"`, a create is pending, `relayedFrames == 0`, and
      `attempt < maxAttempts`.
- [ ] Step 3: Implement the Phase 1 first-request confirm-and-retry loop in
      `ResponsesWebSocketHandler`. Register with `activeResponsesWebSockets` only
      **after** the loop settles, so the admin force-close path never holds a stale
      upstream conn.
- [ ] Step 4: Suppress the failure signal on a successful retry — no
      `RecordFailureWithStatusDetail`, no error row; call `markUpstreamRequestSent`
      on the successful resend so first-token timing measures the attempt that
      actually ran. Record failure only after attempts are exhausted.
- [ ] Step 5: Add a `retryCount` column to the request log so retries stay visible
      instead of becoming silent, plus an info-level log line.
- [ ] Step 6: Per-channel `responsesWebSocketRetryAttempts` setting (`config.go`,
      `db_storage.go`, `AddChannelModal.vue`, `en.ts`), default 0 = off. Keeps the
      change inert for the OAuth channels that are currently 28/28 clean.
- [ ] Step 7: Tests in `responses_websocket_retry_test.go` — fake upstream that
      accepts the handshake then drops with zero frames on attempt 1 and succeeds on
      attempt 2; assert the client sees one clean stream, one log row, `retryCount=1`,
      and no scheduler failure. Plus: retry disabled, attempts exhausted, Mode B
      (frames already relayed) must **not** retry, and client disconnect mid-retry
      records 499.
- [ ] Step 8: Apply the same path to `serveCompositeResponsesWebSocket` (it calls the
      same relay). The route guard binds the session to one channel and is unaffected
      by a redial.
- [ ] Step 9 (Phase 2, optional): relay restructure per above.

## Scope

| Area | File | Size |
| --- | --- | --- |
| Retry loop + tracker fields | `internal/handlers/responses_websocket.go` | ~120–160 lines |
| Register-after-settle | `internal/handlers/responses_websocket_connections.go` | ~10 lines |
| Request-log `retryCount` | `internal/requestlog/*`, migration | ~40 lines |
| Channel setting | `internal/config/config.go`, `db_storage.go` | ~30 lines |
| Frontend toggle | `AddChannelModal.vue`, `locales/en.ts` | ~25 lines |
| Tests | `responses_websocket_retry_test.go` | ~180 lines |

Phase 1 total: roughly 400 lines, most of it tests and plumbing. Phase 2 adds
~150–200 lines concentrated in the hot path.

## Out of scope

- The continue-thinking fold path (`foldResponsesWebSocketFrames`) — separate relay,
  own per-round logging.
- Mode B retries — the model already ran and was likely billed.
- Any change to routing, channel status, or key configuration.

## Risks

- **Regressing a working hot path.** `proxyResponsesWebSocketFrames` serves all
  Responses WebSocket traffic including the OAuth channels that never fail. Phase 1
  avoids touching it; Phase 2 does not, which is why they are split.
- **Masking a real upstream outage.** A channel that is genuinely down would now be
  retried before being reported. Bounded attempts plus `retryCount` in the log keep
  it visible.
- **Buffering change.** Phase 1 introduces a short buffer-then-replay window on the
  first frames, matching what the composite path already does.

## Commits

_(added after each commit)_
