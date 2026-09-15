# Forward proxy header fidelity

## Background

An audit of the forward proxy's request path against the rule *"strip only what is addressed
to the proxy hop, forward everything else byte-identical to the client"* found seven places
headers still diverge from what the client sent. Two looked unnecessary and cheap to remove;
only one turned out to be:

**`User-Agent: Go-http-client/1.1` injected.** When a client sends no `User-Agent`,
`http.Request.Write` (MITM path) and `http.Transport` (absolute-URL path) substitute Go's
default. cc-bridge adds a header the client never sent, and it announces the proxy as a Go
program. This was not previously documented anywhere — the v1.5.83 passthrough work
(`20260914-01`) removed header *rewriting* but did not look for header *injection*.

**`Sec-WebSocket-Extensions` deleted.** `declinePermessageDeflate` drops the client's
compression offer so relayed frames stay plaintext for the capture tee. This was investigated
as a fidelity violation and **kept** — see "Investigated and rejected" below.

## Approach

- Add `suppressDefaultUserAgent`: if the client sent no `User-Agent`, insert the key with an
  empty value. Go's `Request.write` checks `Header.has("User-Agent")` and writes nothing when
  the value is blank, so the header is omitted entirely rather than defaulted. A real client
  `User-Agent` is left untouched.

Only the `User-Agent` fix ships. The `Sec-WebSocket-Extensions` change was implemented, then
reverted once the upstream client's behaviour was checked.

### Deliberately not in scope

The other five findings, for the record:

| # | Divergence | Disposition |
|---|---|---|
| 1 | `Proxy-Authorization` / `Proxy-Connection` deleted | **Keep** — consumed by the proxy hop by definition; forwarding leaks the proxy credential upstream |
| 2 | `Accept-Encoding` forced to `identity` on the responses family | **Keep for now** — buys the v1.5.60 terminal-SSE early cut; removing it means running the detector on decoded bytes, which races the client write |
| 3 | `X-Initiator: user` → `agent` | **Untouched here** — deliberate feature, config-gated, disabled by default. `X-Initiator` is GitHub Copilot's premium-request signal, not a Claude Code or Codex header, and the override returns early unless the client actually sends `X-Initiator: user`. So it is inert for every client currently proxied, and irrelevant to Claude Code / Codex fidelity. Flagged separately as redundant — removal is its own change |
| 5 | `Upgrade` + `Connection` deleted on the absolute-URL path | **Keep** — net/http cannot relay a 101; stripping yields a clean upstream rejection instead of stranded frames |
| 6 | Header names canonicalized, order re-sorted | **Out of scope** — inherent to `ReadRequest`/`Write`; true fidelity needs raw head relay. Moot while `NextProtos` is unset and the tunnel forces HTTP/1.1 anyway |

## Steps

- [x] Step 1: Add `suppressDefaultUserAgent` and wire it into all three request paths
- [x] Step 2: Tests — `User-Agent` omitted when absent, preserved when the client sent one
- [x] Step 3: Investigate whether `declinePermessageDeflate` can be dropped for fidelity
- [x] Step 4: Move the upgrade check ahead of the `Accept-Encoding` override
- [x] Step 5: Make the existing extension-stripping assertion non-vacuous
- [x] Step 6: Keep the sentinel out of the audit trail (review finding)
- [x] Step 7: `go test ./...` + `golangci-lint`

## Review findings

A `/code-review high` pass raised two items.

**1. The blank-`User-Agent` sentinel leaked into the audit trail.** `suppressDefaultUserAgent`
mutates the live header map, and that map is what the observability layer clones afterwards —
`RequestHeaders: req.Header.Clone()` in `recordDiscovery`/`recordUpgradeDiscovery`, and
`req.Header` via `saveDebugLog` → `CreateDebugLogEntry` → `HttpHeadersToMap`.
`flattenDiscoveryHeaders` skips only `len(values) == 0`, so `[""]` survived as a
`"User-Agent": ""` row. A client that sent no `User-Agent` reached the upstream correctly but
showed one in Discovery and the debug log — the same injection this change removes from the
wire, relocated to the log. The two transports also disagreed: the absolute-URL path records
discovery *before* header prep, the MITM path *after*, so the same client rendered differently
depending on whether it used CONNECT.

Fixed with `headersWithoutBlankUserAgent`, applied at the two chokepoints every call site funnels
through — `recordDiscovery` and `saveDebugLog`. `saveDebugLog` copies the request rather than
mutating it, because the caller's request is still being written upstream.

**2. Release bookkeeping.** Addressed in this commit.

Also fixed from the same pass: `suppressDefaultUserAgent` called `h.Set` on a possibly-nil map,
which would panic where the adjacent `stripProxyOnlyHeaders` is nil-safe. Unreachable today —
every call site gets its map from `http.ReadRequest` or `http.Server` — but guarded anyway.

## Investigated and rejected: forwarding `Sec-WebSocket-Extensions`

Removing `declinePermessageDeflate` was implemented and then reverted. The argument for it was
that `webSocketCaptureBlocker` already refuses to parse any connection whose 101 carries an
extension, so forwarding the client's offer would degrade gracefully to a blind relay.

That is true, but "gracefully" means **capture turns off**, and the frequency of that outcome
depends entirely on whether the real upstream accepts the offer — which was never checked.
Checking openai/codex settled it:

```rust
// codex-rs/codex-api/src/endpoint/responses_websocket.rs
fn websocket_config() -> WebSocketConfig {
    let mut extensions = ExtensionsConfig::default();
    extensions.permessage_deflate = Some(DeflateConfig::default());
    ...
}
```

`connect_websocket` in the same file passes that config when dialing upstream, `Cargo.toml`
builds tungstenite with `features = ["deflate", "proxy"]`, and a unit test
(`websocket_config_enables_permessage_deflate`) pins the behaviour. Codex therefore offers
permessage-deflate on **every** Responses WebSocket, and the upstream accepts — corroborated by
`sample_source/CLIProxyAPI/.../codex_websockets_executor.go:711`, which dials chatgpt.com with
`EnableCompression = true` and notes "Negotiating permessage-deflate is fine".

So dropping the call would have refused capture on essentially every real Codex connection,
silently disabling the v1.5.85 WebSocket capture feature. The v1.5.85 design was correct. The
rationale is now recorded on `declinePermessageDeflate` itself, with the upstream citation, so
the next fidelity audit does not repeat the investigation.

This leaves `Sec-WebSocket-Extensions` as the one header the capture path rewrites that is not
addressed to the proxy hop — a deliberate, documented exception.

## Result

`suppressDefaultUserAgent` (`server.go`) is called from `handleMITMConnect`
(`interceptor.go`) and both `handleHTTPForward` branches (`server.go`), covering every path
that builds an upstream request. A client that sends no `User-Agent` now reaches the upstream
with none.

The upgrade check now runs before the `Accept-Encoding` override
(`prepareCapturedRequestHeaders`). Codex opens its WebSocket on `/backend-api/codex/responses`,
which `requiresPlaintextCapture` matches, so the handshake was going upstream carrying an
`Accept-Encoding: identity` Codex never sent — for nothing, since a 101 has no body for the
decoding tee. Non-upgrade responses traffic still gets `identity`, so the v1.5.60 terminal-SSE
cut is unaffected.

`TestRelayUpgradedConnectionCapturesCodexWebSocketTurn` asserted the upstream saw *no*
extensions, but the test dialer never set `EnableCompression`, so there was nothing to strip
and the assertion passed vacuously. The dialer now offers `permessage-deflate`, matching the
Codex behaviour confirmed above. Mutation-tested: removing the `declinePermessageDeflate` call
now fails the test with `upstream saw Sec-WebSocket-Extensions "permessage-deflate;
server_no_context_takeover; client_no_context_takeover", want it stripped`. Previously that
mutation passed undetected — so this test would not have caught the regression the reverted
change introduced.

Verification:

- `go test ./internal/forwardproxy/` passes.
- `go test ./...` — one failure, `TestGetActiveSessions_UsesAPIKeyScope` in
  `internal/requestlog`. Confirmed pre-existing by re-running it on a stashed clean tree;
  unrelated to this change set.
- `golangci-lint run ./internal/forwardproxy/...` — 43 issues before and after, normalized
  finding sets diff identical. No new findings.
- Not verified live: no run against a real upstream through an actual proxy session.

## Commits

- `e140be8` - User-Agent injection, upgrade-handshake ordering, audit-trail sentinel filtering, and the Sec-WebSocket-Extensions investigation (v1.5.86)
