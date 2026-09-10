# Normal WebSocket close counted as upstream failure

## Background

After the v1.5.79–v1.5.81 sequence shipped, both Responses channels reported near-total
WebSocket failure: `3:whisk-pro` fell from 79% to 0% OK, `2:520958-Pro` to 31%, with 502s
"produced continuously" for as long as the WebSocket transport was enabled — on either
channel, with key rotation on or off.

Key rotation (v1.5.81) was the first suspect because it shipped last, but it is a literal
pass-through when the toggle is off (`GetNextResponsesWebSocketAPIKey` delegates to
`GetNextResponsesAPIKey`), and `whisk-pro` had it off. The behaviour that actually
correlates is "WebSocket enabled", not "rotation enabled".

Two facts narrowed it to our side:

1. All three `520958` API keys are healthy over WebSocket. Probed sequentially at
   concurrency 1 with the captured `gpt-6-astra` prewarm frame (`generate:false`, so no
   output tokens), CC-Bridge out of the path: 3/3 reached `response.completed` in
   1170–1561 ms with the full event sequence. The keys and that relay's WebSocket are
   fine.
2. `close 1011 (internal server error): upstream websocket proxy failed` does not exist
   anywhere in this repository, so CC-Bridge is not the origin of that particular frame.
   `ccb-vm` is fronted by Cloudflare (`cf-ray` present on the handshake response), which
   is a plausible origin for a proxy-worded 1011 and is worth checking separately.

## Root cause

v1.5.80 (`2110fa8`) replaced this in `proxyResponsesWebSocketFrames`:

```go
if websocket.IsCloseError(err, CloseNormalClosure, CloseGoingAway, CloseNoStatusReceived) {
    errCh <- nil
} else {
    errCh <- err
}
```

with an unconditional wrap that classifies every read error by side. The goal — attribute
client disconnects to the client (499) instead of penalising the upstream — was right, but
it also swept up the close handshake that ends a **healthy** session. After v1.5.80 a
normal close initiated by the upstream is a `responsesWebSocketRelayError{side: "upstream"}`,
which means:

- `responsesWebSocketCloseStatus` returns 502, so `logTracker.finish` logs a pending
  request as an upstream error instead of 499 "closed before response.completed";
- every connection-level guard (`responses_websocket.go:172`, `:184`, `:453`) sees a
  non-nil, non-499 error and calls `channelScheduler.RecordFailure`, including for
  connections that never carried a request.

Codex holds several WebSocket connections and lets idle ones go, so each clean teardown
became a recorded channel failure. At ≥50% failures in a 10-request window the circuit
breaker suspends the channel, which then presents as the cascade the operator saw:
suspensions, failover pressure, `overloaded`, and `1013 too many connections`.

The v1.5.80 test asserted this behaviour directly (`upstream/graceful` → 502), so it was
locked in rather than caught.

## Fix

Restore the close-handshake check ahead of the side classification, in a named helper:
a graceful close from either side ends the relay with no error. Abrupt losses keep the
v1.5.80 side attribution, so the original fix still holds.

`responses_websocket_disconnect_test.go` now asserts the intended split: graceful → relay
returns nil and the log is 499 with an empty `UpstreamError`; abrupt → 499 for the client
side, 502 for the upstream side.

## Steps

- [x] Step 1: `isResponsesWebSocketNormalClose` helper; check it first in `copyFrames`.
- [x] Step 2: Split the disconnect test on graceful vs abrupt.
- [x] Step 3: `go build`, `go vet`, `go test ./...`, `gofmt` — all clean.

## Not covered here

- The `whisk-pro` 1011s. The frame is not ours; it comes from that relay or from the
  Cloudflare edge in front of `ccb-vm`. This fix stops those from being amplified into
  breaker suspensions, but it does not stop them.
- The per-key in-flight cap on `520958` that key rotation addresses (`20260909-05`).
  Independent problem, unchanged by this.

## Commits

- `21a7ead` - all three steps; released as v1.5.82
