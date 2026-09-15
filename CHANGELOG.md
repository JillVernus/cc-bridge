# Changelog

All notable changes to this project are documented here.

## Unreleased

## v1.5.86

- fix: stop announcing the proxy as a Go program. When a client sent no `User-Agent`, both `http.Request.Write` (MITM path) and `http.Transport` (absolute-URL path) substituted `Go-http-client/1.1`, so cc-bridge added a header the client never sent. The v1.5.83 passthrough work removed header *rewriting* but never looked for header *injection*. `suppressDefaultUserAgent` inserts a blank `User-Agent`, which net/http treats as "omit entirely"; a `User-Agent` the client actually sent is untouched.
- fix: stop adding `Accept-Encoding: identity` to WebSocket upgrade handshakes. Codex opens its WebSocket on `/backend-api/codex/responses`, which `requiresPlaintextCapture` matches, so the handshake carried a header Codex never sends — and pointlessly, since a 101 has no response body for the decoding tee to read. The upgrade check now runs before the override. Non-upgrade responses traffic still forces plaintext, so the v1.5.60 terminal-SSE cut is unaffected.
- fix: keep the blank-`User-Agent` sentinel out of Discovery and the debug log. It is a net/http wire-level artifact that is never sent, but it was being cloned into the observability records, so a client with no `User-Agent` reached the upstream correctly yet showed an empty one in the audit trail — the same injection, relocated. Filtered at `recordDiscovery` and `saveDebugLog`. This also resolves an inconsistency where the MITM and absolute-URL transports rendered the same client differently, because one recorded discovery before header prep and the other after.
- `Sec-WebSocket-Extensions` stripping is deliberately retained. Dropping it was implemented and reverted: openai/codex sets `extensions.permessage_deflate = Some(DeflateConfig::default())` in `websocket_config()` (`codex-rs/codex-api/src/endpoint/responses_websocket.rs`), builds tungstenite with `features = ["deflate"]`, and pins it with a unit test — so Codex offers compression on every Responses WebSocket and the upstream accepts. Forwarding the offer would have made `webSocketCaptureBlocker` refuse essentially every real connection, silently disabling v1.5.85's WebSocket capture. The rationale and citation now live on the function so the next fidelity audit does not repeat it.
- test: the end-to-end WebSocket test asserted the extension was stripped, but its dialer never set `EnableCompression`, so there was nothing to strip and the assertion passed vacuously — it would not have caught the regression above. The dialer now offers `permessage-deflate`, matching Codex. Added coverage for `User-Agent` omission on both transports, the upgrade/override ordering, and a check that a representative Claude Code request passes through byte-identical.

## v1.5.85

- feat: capture intercepted Responses WebSocket traffic into the request log. Codex 0.154.0 talks to `chatgpt.com/backend-api/codex/responses` over a WebSocket (`Openai-Beta: responses_websockets=2026-02-06`), which v1.5.83 routed to a blind relay — so a domain could be intercepted, show up in Discovery, and still produce no log rows at all. Each `response.create` → `response.completed` pair is now its own row with model, tokens, cost, first-token timing, and `transport: ws`.
- The relay stays byte-transparent: frames are still copied verbatim in both directions and an `io.TeeReader` feeds a read-only parser alongside the copy. The parser cannot fail a write, and on malformed input, unexpected `RSV` bits, or an oversized message it disables itself and the relay carries on untouched. Failing to log is always preferable to breaking a live session.
- To make that possible the proxy strips `Sec-WebSocket-Extensions` from the upgrade request, so the upstream cannot negotiate `permessage-deflate` and frames arrive as plaintext JSON. Declining the extension is allowed (RFC 7692 §5.1). Note this trades bandwidth for readability — Codex traffic is JSON and no longer compresses on the wire.
- The upgrade response is now read and forwarded verbatim rather than blind-copied, so the negotiated parameters can be checked first. A non-101 status, or an extension negotiated despite none being offered, falls back to exactly the previous blind-relay behaviour.
- fix: `isAIEndpoint` matched only `/v1/responses` while `detectInterceptedRequestKind` matched `/responses`, so Codex's ChatGPT endpoint was classified as `responses` yet never captured — even over plain HTTP. The gate now delegates to the classifier, so the two cannot drift apart again.
- fix: Discovery reported `intercepted: true` for connections it had never captured. The flag is sticky and ORed across events, and a CONNECT-level record set it before any request was seen, so a blind-relayed upgrade looked identical to a captured request. A separate non-sticky `lastCaptured` now reports whether the most recent request was actually logged, surfaced as a "Logged" column; `intercepted` keeps its original meaning of "this domain's TLS was MITM'd".
- fix: `parseResponsesJSONUsage` only read top-level `usage.*`, missing the `response.usage.*` shape that streamed `response.completed` events use.
- Audit note: request and response bodies ride the existing debug-log path, so they require `debugLog.enabled` and persist only for `debugLog.fullRetentionHours` (default 24h). Raise both before relying on this as an audit trail.
- Known limitation: one in-flight response per connection is assumed, matching the native WebSocket handler. Concurrent Codex turns use separate connections, so this holds in practice.
- test: RFC 6455 framing against hand-encoded frames (fragmentation, masking, interleaved control frames, 16/64-bit lengths, byte-at-a-time delivery, oversize resync, `RSV1` and orphan-continuation bail-outs), plus end-to-end coverage driving a real WebSocket client through the real relay to a real upstream, asserting both that every byte survives unchanged and that the expected rows and audit bodies land.

## v1.5.84

- change: label captured traffic "Forward Proxied" instead of "Subscription (Forward Proxy)" in the request-log channel column. The old label was not subscription-specific — every intercepted domain gets it, Claude or otherwise. The string was duplicated across four files and is now a single `forwardProxyChannelName` constant.
- The channel identifier is unchanged (`ChannelUID` stays `subscription:forward-proxy`), which is what the admin table keys off, so row classification and the X-Initiator indicator are unaffected. The label is persisted per row, so existing logs keep the old text; the admin table still recognises it so those rows render as before.
- Note: the per-domain label in the provider column remains separately configurable through the forward proxy's `domainAliases`.

## v1.5.83

- feat: forward the client's request headers verbatim through the forward proxy. The capture path previously rewrote them three ways: it applied the shared `outboundHeaderPolicy` (default `Cf-*`, `X-Forwarded-*`), forced `Accept-Encoding: identity`, and stripped every hop-by-hop header. Only `Proxy-Authorization` and `Proxy-Connection` are removed now — those address the proxy hop, and forwarding them would leak the proxy credential upstream.
- feat: decode gzip, deflate, brotli, and zstd on the tee'd copy instead of suppressing compression, so request logs and token-usage metrics still work while the client receives the raw upstream bytes. The decoder runs off the request path, swallows all errors, caps inflation, and contains panics, so a malformed response degrades metrics rather than breaking the request.
- fix: relay WebSocket upgrades through the MITM tunnel instead of capturing them. `/v1/responses` matches the capture path, where `http.ReadResponse` reports no body for a 101 — the handshake was forwarded and every subsequent frame was stranded. Upgrades are now detected before capture and piped through untouched.
- fix: keep suppressing compression on `/v1/responses` only, where the v1.5.60 terminal-frame cut has to read plaintext SSE to find `response.completed`. Every other path forwards `Accept-Encoding` as the client sent it.
- fix: drop upgrade negotiation on the absolute-URL forward path, where a stray `Upgrade` header made Go's HTTP/2 transport fail the request outright.
- fix: stop `http.Transport` injecting its own `Accept-Encoding: gzip` when the client sent none. Note this also disables transport-level compression on non-captured traffic, trading bandwidth for fidelity.
- fix: omit `Content-Encoding` and `Content-Length` from debug-log entries whose body was stored decoded, so the recorded headers no longer contradict the body.
- Known limitation: byte-exact request fidelity is still out of reach. `http.ReadRequest`/`req.Write` canonicalize header names and emit them sorted, and the MITM tunnel offers no ALPN, so header casing, header order, and HTTP version are normalized. First-token timing on compressed non-Responses streams also picks up decoder scheduling lag.
- test: cover all four codecs, raw-DEFLATE vs zlib sniffing, stacked and repeated `Content-Encoding`, the inflation ceiling, panic containment, corrupt streams never surfacing to the caller, WebSocket relay in both directions, and the coupling between the plaintext requirement and the terminal-SSE detector.

## v1.5.82

- fix: stop counting a normal WebSocket close handshake as an upstream failure. Since v1.5.80 every read error on the Responses relay was classified by side, including the close handshake that ends a healthy session, so each clean upstream teardown was logged as a 502 and recorded against channel health — enough to trip the circuit breaker on a channel that was working. Abrupt disconnects are still attributed to the client (499) or the upstream (502) as before.
- test: cover graceful closes from both sides ending the relay without an error and without blaming a channel.

## v1.5.81

- feat: add a per-channel toggle that rotates API keys across Responses WebSocket connections, for upstreams that cap in-flight responses per key and drop the excess connections without a close frame.
- Scoped to the WebSocket dial site only: the HTTP Responses path keeps honouring `keyLoadBalance`, so prompt-cache locality is preserved on upstreams that key their cache per credential. No effect on `openai-oauth` channels, which never reach API-key selection.
- Rotation counters are per channel, so dials to other channels cannot advance a channel's sequence and hand it the same key twice.
- Note: this reduces key collisions rather than eliminating them — round-robin does not track which key is currently busy. Requires 2 or more keys to have any effect.
- test: cover normalisation, per-channel counter independence, concurrent dials drawing distinct keys, the HTTP path staying unaffected, and database round-trip.

## v1.5.80

- fix: show the actual channel used in the admin request-log table, preserving forward-proxy labels.
- fix: identify the client or upstream side and read/write operation for WebSocket disconnects; log client disconnects as 499 without penalizing upstream health, and upstream failures as 502.
- test: cover graceful and abrupt WebSocket disconnects from both sides and their request-log classification.

## v1.5.79

- feat: route Codex/Responses models to one assigned channel using exact, prefix, or default rules, without cross-channel failover.
- feat: add an admin-only routing editor and saved-rule preview with optional model overrides.
- fix: enforce resolved-channel permissions, OAuth authentication, and rate limits for Responses composites; serialize WebSocket client writes.
- Known limitation: HTTP model switches or routing edits during a conversation can move provider-owned continuation state to a different channel. Browser validation remains pending.

## Earlier changes

- fix: bake the permanent invoice template, logo, and stamp into the Docker image.
- fix: preserve a pending model redirection when saving a channel from the main save action.
- fix: use the configured latest User-Agent when fetching upstream models.
- fix: complete OpenAI-to-Claude streaming lifecycle and parallel tool-call conversion.
- feat: let portal users issue, retain, reopen, and print credit top-up invoices.
- fix: drop provider-specific encrypted content blocks when switching to Codex OAuth.
- feat: support GPT-5.6 max/ultra reasoning and cache-write accounting.
- feat: allow the web UI browser title to be customized with WEB_UI_TITLE.
- feat: add user credit balances with admin grants and request-cost debit history
- feat: add web portal user authentication and scoped API-key pools.
- Removed non-English UI language support and kept the frontend English-only.
- Removed non-English repository text from maintained first-party files.

## History

Earlier release history was consolidated during the English-only repository cleanup. Use git history for detailed older release notes.
