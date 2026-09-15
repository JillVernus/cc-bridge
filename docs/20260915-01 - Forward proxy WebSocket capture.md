# Forward proxy WebSocket capture

## Background

Codex traffic through the forward proxy produces **zero request-log rows**, even though
`chatgpt.com` is on the intercept list and the Discovery table reports it as intercepted.

Confirmed on the live VM (`ccb-vm.95959898.xyz`, 2026-09-15): 107 discovery hits on
`chatgpt.com:443`, 0 matching request-log rows, while `api.anthropic.com` rows from the same
proxy log normally.

Two independent causes:

1. **Codex uses the Responses WebSocket transport.** The captured discovery headers show
   `Upgrade: websocket`, `Connection: Upgrade`,
   `Openai-Beta: responses_websockets=2026-02-06`, `User-Agent: codex-tui/0.154.0` on
   `POST /backend-api/codex/responses`. `interceptor.go:100-103` routes any upgrade to
   `relayUpgradedConnection`, a blind byte pump with no capture by design — so no pending log,
   no completion record, no debug log.

2. **The path gate would reject it anyway.** `isAIEndpoint` (`interceptor.go:185-195`) matches
   only `/v1/responses`; Codex's ChatGPT path is `/backend-api/codex/responses`. Even a plain
   POST would be forwarded raw at `interceptor.go:214`. Note the inconsistency:
   `detectInterceptedRequestKind` (`requestlog_capture.go:40`) uses the looser
   `strings.Contains(path, "/responses")` and already classifies this path correctly — only the
   gate is too strict.

The Discovery table said "intercepted" because `relayUpgradedConnection` records
`Intercepted: false` (`interceptor.go:155`) but the earlier CONNECT event recorded
`Intercepted: true` (`server.go:221-227`), and `DiscoveryStore.Record` ORs the flag and never
clears it (`discovery.go:88`). So that column means "we MITM'd this domain's TLS", not "this
request was captured".

Requirement driving this work: **request and response bodies must be captured for audit.**

## Approach

Stay byte-transparent. Keep the existing blind relay copying raw bytes in both directions, and
hang a **tee** off each direction that parses RFC 6455 frames for logging only. Nothing is
rewritten, reordered, or re-framed; if the parser fails it switches itself off and the relay
keeps running. This matches the forward proxy's existing ethos (`decodingTee`,
`StreamParserWriter`, `limitedWriter` all tee a decoded copy off a raw forward).

```
Codex ──raw bytes──▶ [relay] ──raw bytes──▶ chatgpt.com
                        │
                        └─tee─▶ frame parser ─▶ tracker ─▶ request log + debug log
```

The one deliberate modification is to the **handshake request**: strip
`Sec-WebSocket-Extensions` before forwarding, so the server cannot negotiate
`permessage-deflate`. Frames then arrive as plaintext JSON and the parser needs no DEFLATE
state machine. Declining the extension is legal and expected (RFC 7692 — it is optional, and
gorilla-based servers decline by default). The proxy already edits this header set via
`stripProxyOnlyHeaders`, so this is not a new kind of intervention.

Rejected alternative: terminate and re-originate with `gorilla/websocket`. It would hand us
framing/masking/fragmentation for free and let us reuse `responsesWebSocketLogTracker` nearly
as-is, but it is not byte-transparent — we would regenerate both handshakes and every frame,
so any bug breaks live Codex sessions. gorilla also only supports `no_context_takeover`
deflate. Not worth the blast radius for an observability feature.

**Audit storage:** reuse the existing debug-log path
(`requestlog.CreateDebugLogEntry` / `AddDebugLog`), same as the native WS handler does at
`responses_websocket.go:1118-1141`. Operationally this requires `debugLog.enabled = true` and
`debugLog.fullRetentionHours` raised to the audit window — see Risks.

### Reuse map

| Need | Existing code | Action |
|------|---------------|--------|
| Per-response state machine | `responsesWebSocketLogTracker` (`handlers/responses_websocket.go:718-1177`) | Mirror the shape in `forwardproxy`; can't import (wrong layer, needs gin/scheduler/upstream) |
| First-token detection | `utils.NewFirstTokenDetector(utils.FirstTokenProtocolResponsesSSE)` | Reuse directly — already neutral package, already used by `newInterceptedStreamParser` |
| Pending/completion records | `createInterceptedPendingLog`, `createInterceptedCompletionRecord`, `finalizeInterceptedCompletionRecord` (`requestlog_capture.go`) | Reuse — they already set `ChannelUID`, provider alias, pricing, and the x-initiator cost window |
| Usage extraction | `parseResponsesJSONUsage` (`requestlog_capture.go:253`) | Extend with `response.usage.*` fallbacks |
| Debug body persistence | `Server.saveDebugLog` (`server.go:703`) | Reuse |

Deliberately **not** extracting `extractCodexUsageFromSSE` / `isResponsesFinalizationEventType`
out of the 3462-line `handlers/responses.go` — extending the forward proxy's own
`parseResponsesJSONUsage` with the `response.usage.*` paths is a far smaller blast radius and
keeps the layering clean.

## Steps

### Phase 0 — close the non-WS gap (independent, ships value on its own)

- [x] 1. Widen `isAIEndpoint` (`interceptor.go:185`) to cover `/backend-api/codex/responses`
      and bare `/responses`, aligning it with `detectInterceptedRequestKind`'s matching
- [x] 2. Make Discovery honest: distinguish "TLS intercepted" from "captured/logged" so the
      table stops implying capture for blind-relayed upgrades (`discovery.go:88`,
      `interceptor.go:155`)

### Phase 1 — handshake control

- [x] 3. Strip `Sec-WebSocket-Extensions` from the upgrade request in `handleMITMConnect`
      before handing off to the relay
- [x] 4. In `relayUpgradedConnection`, read the upstream handshake response with
      `http.ReadResponse` instead of blind-copying from byte 0; forward it verbatim, then
      begin framing. If status != 101, or the server still negotiated an extension, fall back
      to the current pure blind copy

### Phase 2 — frame parser

- [x] 5. New `internal/forwardproxy/wsframe.go`: an `io.Writer` tee that consumes raw bytes and
      emits complete text messages via callback. Handles FIN/opcode, 7/16/64-bit lengths,
      client masking (unmask a copy only), continuation reassembly, interleaved control frames
      (ping/pong/close skipped), and per-message + total size caps
- [x] 6. Fail-safe: any parse error, RSV1 set (unexpected compression), or cap breach sets a
      `disabled` flag — subsequent writes are discarded and the relay continues untouched

### Phase 3 — capture tracker

- [x] 7. New `internal/forwardproxy/ws_capture.go`: tracker mirroring
      `responsesWebSocketLogTracker`'s state machine —
      client `response.create` → pending log; upstream events → first-token + debug
      accumulation; `response.completed`/`response.done` → completion; `error`/`response.failed`
      → error record; close with a request in flight → 499
- [x] 8. Extend `parseResponsesJSONUsage` with `response.usage.input_tokens`,
      `response.usage.input_tokens_details.{cached_tokens,cache_write_tokens}`,
      `response.usage.output_tokens`, `response.usage.total_tokens` fallbacks
- [x] 9. Persist audit bodies via `saveDebugLog`: request body = the `response.create` frame,
      response body = upstream events as JSONL (same shape as `saveDebugLogLocked`)

### Phase 4 — wiring

- [x] 10. Install the tees in `relayUpgradedConnection` only when the connection is a
      capturable Codex Responses WS (intercepted domain + proxy enabled + path match);
      otherwise leave the relay exactly as it is today
- [x] 11. Record `Intercepted: true` for captured upgrades so Discovery reflects reality

### Phase 5 — tests

- [x] 12. `wsframe` table tests: fragmentation, masked client frames, control-frame interleave,
      16/64-bit lengths, RSV1 bail, oversize bail, and byte-at-a-time split writes
- [x] 13. Relay integration test: fake WS pair asserting bytes pass through **unchanged** and
      the expected log rows are produced
- [x] 14. Tracker tests: multiple sequential responses on one connection, error events, and
      close-before-`response.completed`
- [x] 15. Handshake tests: extension stripped from the request; a refused upgrade and an
      extension-accepted response both degrade to blind copy

### Phase 6 — verification on the VM

- [ ] 16. Deploy, enable discovery, set `debugLog.enabled` + audit retention, run a Codex turn,
      and confirm a `responses` row labelled `Forward Proxied` with request/response bodies
      visible in the debug viewer

## Risks

- **Bandwidth.** Disabling `permessage-deflate` inflates Codex traffic several-fold (it is
  JSON). Acceptable on a VM; note it before rolling out on a metered link.
- **Codex tolerance.** If a future Codex build refuses a server that declines the extension,
  step 3 is the revert point — step 6's RSV1 check makes the parser degrade safely rather than
  corrupt the stream.
- **Concurrency assumption.** One in-flight response per connection, matching the existing
  tracker (`responses_websocket.go:779-781`) and [[relay-ws-concurrency-limit]] (CCB opens one
  upstream WS per client WS; Codex's concurrent turns use separate connections). If violated,
  correlate on `response.id` from `response.created` — noted as follow-up, not built now.
- **Audit durability.** Per the chosen storage approach, capture rides on `debugLog.enabled`
  and the two-tier purge job ([`20260609-05 - Two-tier debug log retention.md`]). Anyone
  flipping debug logging off silently stops the audit trail, and bodies are nulled after
  `fullRetentionHours` (default 24h). If the audit trail must be tamper-resistant, revisit with
  a dedicated always-on capture flag.
- **Large frames.** `response.create` carries tool schemas and system prompts and can exceed
  1MB; truncation follows `debugLog.maxBodySize`, same as the native handler.

## Non-goals

- Capturing non-Codex WebSocket traffic (generic WS audit)
- Rewriting, injecting, or reordering frames — capture is read-only
- Implementing `permessage-deflate` with context takeover
- Changing the CCB-native `/v1/responses` WebSocket handler

## Implementation notes

Refinements made while building, beyond what the plan specified:

- **`isAIEndpoint` now delegates to `detectInterceptedRequestKind`** rather than keeping its
  own copy of the path patterns. The two cannot drift again, which is what caused this bug.
  `TestIsAIEndpointMatchesClassifier` pins the invariant.
- **Discovery gained `lastCaptured`** (not sticky) beside the existing sticky `intercepted`.
  Only request-level events update it — a bare CONNECT carries no path and must not mask the
  capture state of the request that came through the tunnel. Surfaced as a "Logged" column.
- **The handshake response is read raw**, line by line, rather than via `http.ReadResponse`
  straight off the wire. `Response.Write` would re-serialise a 101 and can add framing headers
  that do not belong; buffering the exact bytes and parsing a copy keeps the forward verbatim.
- **The tee emits binary messages as well as text.** The Responses protocol is JSON over text
  frames, but accepting binary costs nothing and means a client that switches frame type does
  not silently drop out of the audit trail.
- **Not fixed, worked around:** `requestlog.Manager.GetByID` does not select the `status`
  column, so it always reports an empty `Status`. Tests read rows back through `GetRecent`
  instead. Out of scope here, but it is a trap for anything asserting on status.

## Commits

- `1a613b2` - Phases 0-5 complete (v1.5.85). Step 16 (live verification on the VM) still open.
