# Suppress Circuit Breaker on Upstream Abnormal Drops

Chosen over `20260909-03 - Responses WebSocket transparent retry v2.md`, which is
shelved. See "Why not v2" below.

## Background

Codex startup bursts produce recurring 502s on API-key Responses channels. Root
cause, isolated 2026-09-09 and reproduced with CC-Bridge entirely out of the path:
the upstream relay admits only **one in-flight response per API key** and kills the
excess connections at TCP level with no close frame and no error event.

| Concurrency | Keys | Result |
| --- | --- | --- |
| 1 | 1 | succeeds |
| 2 | 1 key | 1 dropped @ 1080ms, zero frames |
| 3 | 1 key | 2 dropped @ 939ms / 1337ms |
| 2 | 2 distinct keys | both survive (repeated twice) |

The provider allows **3–5 concurrent connections per user**, so the account allowance
is not the binding constraint — the per-key in-flight limit is. Provisioning 3–5 keys
stays inside the allowance and covers the observed 3-wide Codex burst.

The failure is **self-healing**: Codex reissues the dropped requests and they succeed
1–2 seconds later. The residual harms are therefore not the dropped requests
themselves but:

1. **Circuit-breaker pressure.** Every drop calls `RecordFailureWithStatusDetail(502)`.
   The breaker suspends a channel at ≥50% failures in a 10-request window, and
   `gpt-5.6-luna` was 9/9 failed on `2:520958-Pro`. A channel that is perfectly
   healthy can be taken out of rotation.
2. Log noise that masks real upstream problems.

## Approach

Two parts, one of them config-only.

### Part 1 — dedicated channel toggle for WebSocket key rotation

Reusing the existing `keyLoadBalance` is **rejected**. That field is already
per-channel, so it would not leak to other channels — but `GetNextResponsesAPIKey` is
shared by three call sites:

| Call site | Path |
| --- | --- |
| `responses_websocket.go:605` | WebSocket dial — rotation wanted |
| `responses.go:932` | HTTP Responses — rotation unwanted |
| `responses.go:2144` | HTTP Responses — rotation unwanted |

All three share `cm.responsesRequestCount`. Setting `keyLoadBalance: round-robin` on
the channel would therefore rotate keys for that channel's **HTTP** traffic too. Where
an upstream scopes its prompt cache per key, that scatters cache hits and raises cost.
For these relay channels the operator knows the keys share a cache; for other channels
they may not. That judgement belongs to the operator, per channel — hence a toggle.

New field `ResponsesWebSocketKeyRotation bool` (`responsesWebSocketKeyRotation`):

- Consulted **only** at `responses_websocket.go:605`. The HTTP Responses path and
  `keyLoadBalance` are untouched.
- When enabled, force `round-robin` via a **separate** counter
  (`responsesWSRequestCount`), not the shared `responsesRequestCount`. A shared
  counter would let interleaved HTTP requests advance it between two concurrent WS
  dials, which can land both on the same key. A dedicated counter gives concurrent
  dials strictly consecutive keys.
- Default `false` → today's behaviour exactly.
- Normalised off for non-Responses pools and whenever `ResponsesWebSocketEnabled` is
  false, mirroring `normalizeUpstreamResponsesWebSocket` (`config.go:139`).
- UI toggle rendered only when the WebSocket toggle is on, with a hint that it needs
  ≥2 keys to do anything.

Operator action after shipping: enable the toggle on `2:520958-Pro` and provision 3–5
keys. The provider allows 3–5 concurrent per user, so this stays inside the allowance.

**Cache impact is smaller than it first appears.** Key selection happens once per
WebSocket **connection**, not per request, so every turn on a given connection reuses
the same key and keeps its cache locality. Only separate connections draw separate
keys. A Codex session does open several connections, so the effect is real but bounded
— which is why the toggle is opt-in rather than default-on.

This part alone removes the user-visible failures.

### Part 2 — do not feed the circuit breaker (small code change)

An upstream abnormal drop with **no upstream data message observed** is a transport
rejection, not evidence that the channel is unhealthy. Treat it like a client
disconnect: still write the error row so it stays visible, but skip the scheduler
failure.

This mirrors the existing 499 carve-out, which already encodes exactly this idea:

```go
// Client disconnects must not penalize upstream channel health.
if t.scheduler != nil && status != 499 {
    t.scheduler.RecordFailureWithStatusDetail(...)
}
```

## Steps

### Part 1 — key rotation toggle

- [ ] Step A: Add `ResponsesWebSocketKeyRotation bool` to `UpstreamConfig` (~line 322,
      beside `ResponsesWebSocketEnabled`) and the `*bool` update DTO (~line 533);
      apply it in the update path (~line 2802).
- [ ] Step B: Normalise it off for non-Responses pools and when
      `ResponsesWebSocketEnabled` is false — extend
      `normalizeUpstreamResponsesWebSocket` (`config.go:139`) rather than adding a
      parallel function.
- [ ] Step C: Add `responsesWSRequestCount int` to `ConfigManager` (beside
      `responsesRequestCount`, ~line 793) and
      `GetNextResponsesWebSocketAPIKey(upstream, failedKeys)` that forces
      `round-robin` against it when the flag is set, else delegates to
      `GetNextResponsesAPIKey`.
- [ ] Step D: Call it from `buildResponsesWebSocketUpstream`
      (`responses_websocket.go:605`). No other call site changes.
- [ ] Step E: Persist — `db_storage.go` insert/select/update columns plus migration;
      expose in the channel list response (`handlers/config.go:1234`).
- [ ] Step F: Frontend — toggle in `AddChannelModal.vue` gated on the existing
      `showResponsesWebSocketToggle`, type in `api.ts:414`, copy in `locales/en.ts`.
- [ ] Step G: Tests — config round-trip; normalisation clears it when WS is off or the
      pool is wrong; N concurrent WS dials draw N distinct keys when enabled; single
      key still works; disabled → identical to today; HTTP Responses path unaffected
      by the flag.

### Part 2 — circuit breaker suppression

- [ ] Step 1: Add `upstreamMessageSeen bool` to `responsesWebSocketLogTracker`. Set it
      under the existing lock in `observeFirstTokenPayload` (which already runs for
      every upstream message via `observeUpstreamMessage`). Reset it in
      `observeClientMessage` alongside the other per-request fields.

      Do **not** reuse `firstPayloadTime` for this: terminal events are excluded from
      it (`isResponsesWebSocketFirstTokenTerminal`), so an upstream that sends only an
      error would read as "no message seen".

- [ ] Step 2: Add `isUpstreamAbnormalDrop(err error) bool` — true only when the error
      unwraps to a `responsesWebSocketRelayError` with `side == "upstream"`,
      `operation == "read"`, and the underlying error is an abnormal closure /
      unexpected EOF. `responsesWebSocketRelayError` preserves *every* read error, so
      clean close frames and ordinary read errors must not match.

- [ ] Step 3: In `finish(proxyErr)`, set a `suppressChannelFailure` flag before
      calling `completeErrorLocked` when `isUpstreamAbnormalDrop(proxyErr) &&
      !t.upstreamMessageSeen`. In `completeErrorLocked`, extend the existing guard to
      `if t.scheduler != nil && status != 499 && !t.suppressChannelFailure`.

- [ ] Step 4: Apply the same suppression to the two connection-level
      `RecordFailure` call sites — the direct path (`responses_websocket.go:184`) and
      the composite path (`responses_websocket.go:453`).

- [ ] Step 5: Log the suppression at info level so it is not silent, e.g.
      `upstream abnormal drop before any response data; not counting against channel health`.

- [ ] Step 6: Tests in `responses_websocket_test.go` (extend, do not create a new
      file):
  - abnormal drop, zero upstream messages → error row written, **no** scheduler failure
  - abnormal drop **after** `response.created` → scheduler failure **is** recorded
  - clean close frame → scheduler failure **is** recorded
  - upstream sends only an `error` event then drops → scheduler failure recorded
    (guards the `firstPayloadTime` trap in Step 1)
  - client disconnect → unchanged 499 behaviour

## Scope

| Part | Area | File | Size |
| --- | --- | --- | --- |
| 1 | Field, normalisation, rotation method + counter | `internal/config/config.go` | ~45 |
| 1 | Persistence + migration | `internal/config/db_storage.go` | ~30 |
| 1 | Dial call site + list response | `responses_websocket.go`, `handlers/config.go` | ~8 |
| 1 | Frontend toggle, type, copy | `AddChannelModal.vue`, `api.ts`, `locales/en.ts` | ~40 |
| 1 | Tests | `internal/config/*_test.go` | ~120 |
| 2 | Tracker field + classifier + guards | `internal/handlers/responses_websocket.go` | ~30 |
| 2 | Tests | `internal/handlers/responses_websocket_test.go` | ~120 |

Roughly **~390 lines**, about half of it tests. Part 2 needs no migration, DTO, or
frontend. Neither part touches the relay hot path
(`proxyResponsesWebSocketFrames`) — that remains the decisive difference from v2's
800–1,100 lines.

## Why not v2

v2 (transparent retry) was reviewed twice by the Codex agent. It survived the first
round with corrections, but the second review established that the persistent client
reader **must** move into Phase 1 — the existing relay starts its own client reader
(`responses_websocket.go:1305`) and a reader blocked in `ReadMessage()` cannot be
stopped reliably. That destroyed the split's core rationale ("Phase 1 does not touch
the hot path").

Revised v2 cost: **800–1,100 changed lines**, touching the relay path that serves all
Responses WebSocket traffic including the OAuth channels currently at 28/28 clean —
and with residual duplicate-execution/billing risk that cannot be eliminated, because
zero observed frames does not prove the upstream never executed the request.

That is a poor trade against a self-healing failure whose real harm is a breaker
false-positive that ~30 lines can fix.

Also verified during review and worth recording for whoever revisits this:

- `dialResponsesWebSocket` accepts a `ctx` and **never uses it**
  (`responses_websocket.go:701`) — cancellation during dial is currently impossible.
- `responsesWebSocketConnectionManager.Register` rejects a nil upstream
  (`responses_websocket_connections.go:46`), so registering a session before its
  upstream exists needs a signature change.

## Out of scope

- Transparent retry in any form.
- Mode B failures (upstream returned a real `resp_` id and `status: in_progress`, so
  the model ran and was probably billed) — these correctly count as failures.
- Routing, channel status, and key provisioning (Part 1 is a console action).

## Commits

_(added after each commit)_
