# Changelog

All notable changes to this project are documented here.

## Unreleased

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
