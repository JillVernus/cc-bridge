# Changelog

All notable changes to this project are documented here.

## Unreleased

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
