# Changelog

All notable changes to this project are documented here.

## Unreleased

## v1.5.100

- feat: forward-proxied Claude rows now carry the reasoning-effort badge that Codex rows have always had. The badge itself was never Codex-specific — it renders whenever the field is set — but the field was filled in exactly one place on the capture path, the Responses WebSocket, so Claude traffic always left it empty.
- Claude states the effort outright rather than implying it: a client on the `effort-2025-11-24` beta sends `output_config.effort` alongside adaptive thinking, which is what current Claude Code does. That is read directly, confirmed against a captured request rather than guessed at.
- Clients predating that parameter expressed the same intent as a thinking budget, so `thinking.budget_tokens` is bucketed back into an effort — high at 20000, medium at 10000, low above zero. The thresholds are the inverse of the effort → budget table `convertReasoningEffortToThinking` already applies in the other direction, rather than a second table that could disagree with it. `thinking.type: "disabled"` reports nothing at all: a request that asked for no reasoning should not be badged with a reasoning level.
- Codex captured over HTTP had the same blank badge for the same reason — only the WebSocket tracker read an effort — so the new extractor covers `reasoning.effort` and Chat Completions' `reasoning_effort` too, and both transports now share it. That also puts a length cap on the value the WebSocket path was writing unbounded.
- Effort values are lowercased and capped but deliberately not whitelisted. The set grows — Claude's own `effort` parameter is itself new — and dropping an unrecognised value would silently blank the badge for the newest one, while the table already styles anything it does not recognise as neutral.
- The effort is recorded on the pending row, the only one that sees the request body; the completion never rewrites the field. No display change was needed, and Gemini's thinking budget is untouched.

## v1.5.99

- feat: forward-proxied log rows now name the subscription behind them — `Forward Proxied - Demo User (team)` instead of the one hardcoded `Forward Proxied` every captured row shared. Two ChatGPT accounts run through this proxy and the action bar already told them apart, so the usage numbers could be attributed per account while the traffic that produced them could not.
- Nothing new is observed: the account, plan, profile name and masked email are already read off the intercepted bearer for the quota snapshots, and the WebSocket tracker already resolves them once per socket. The label just carries what was known. Traffic with no ChatGPT account behind it — Claude and Gemini pass through the same proxy — keeps the bare label rather than claiming an account that was never read, and an account with no plan drops the parens instead of printing `Demo User ()`.
- The name falls back profile name → masked email → masked account ID, mirroring the usage tooltip's own resolution so the two never disagree on what an account is called. The full email address is still never stored; it is masked at parse time.
- The operator alias is deliberately not used here. The label is written into the row and persisted, so a later rename would leave older rows on the old alias and split one account across two entries in the channel filter — while what the token said stays true of the request forever. Aliases keep doing their job in the usage tooltip, where they are resolved on read.
- `ChannelUID` is untouched, so rows are still classified as forward-proxied off the stable identifier rather than the display string, and no frontend change was needed: the channel column already rendered the stored name verbatim. The log filter picks up the per-account names for free, which is the part worth having — a pool of captured traffic can now be narrowed to one subscription.
- Labels are per row, so existing rows keep the plain `Forward Proxied`; only traffic captured from here on is named.

## v1.5.98

- feat: portal users no longer see the response model. It is the model the upstream answered with, which after a channel's model mapping or a composite target override is the model cc-bridge routed to — so it named an upstream's model lineup to a role that is not allowed to see the upstream at all. It now goes with the channel, provider and upstream error text that were already redacted for that scope. A user sees the model they asked for; an admin sees both, since the pair is how a mapping gets diagnosed.
- Redacted server-side rather than hidden in the browser: the value never reaches a scoped user's JSON, on the REST reads and on the live SSE stream alike. Hiding it in the component would have left it in the payload for anyone who opened devtools.
- The SSE redactor repeated the same field list across four branches — created and updated, each as a value and as a pointer. Each is now one call, because the response model is exactly the field that would have been extended into three of the four: a log is created while still pending, before the upstream has answered with any model, so in practice the response model arrives on the *updated* event. A redactor covering only creation would have leaked it while passing a test that only checked creation.
- The `pricedByTargetModel` flag goes with it. It names no model, but the `T` badge on the cost column still said the request had been priced by a model it was not addressed to — the same disclosure in coarser form.
- No display change was needed for either: with the field empty the table already falls back to the requested model and drops the `A → B` tooltip, the swap icon, and the "Requested model" detail row, and the badge is already conditional on the flag. Credit history never showed the badge — its query does not select the column — so nothing changes there.

## v1.5.97

- feat: the reset instant now stands out in the Codex usage tooltip instead of arriving in the same grey as everything around it. A window row carries three facts of unequal weight — what is left, when it resets, and how long that is — and they were one joined string in one span, so none of them could be emphasised. They are now separate fields: the instant is near-white and medium weight, the countdown is dimmed to a footnote, and the percentage stays as it was since the chip already shows it.
- The emphasis is brightness and weight, not a hue, deliberately: hue already means something here — the chip takes success/warning/error from how close a window is to its limit — so tinting text would put a second, unrelated meaning on the same channel.
- The reading column can now wrap and stays right-aligned. It was `nowrap` and non-shrinking, so a locale that renders the weekly reset date at full length would have pushed the row past the tooltip's width.

## v1.5.96

- fix: the Codex window rows named a countdown but never the instant it counted down to, so `4h 12m` sitting directly above `Observed 6m ago` read as "4h 12m as of that observation" and invited arithmetic that was never owed. The countdown was already live — the reset timestamp is absolute and the views recompute against a clock that ticks every second — but nothing on screen said so. Both rows now lead with the reset instant: `88% available · Resets 9:40 PM (in 4h 12m)`.
- The date appears only when the reset is not today, so a 5h window reads as a time and a weekly window as a date and time — including a 5h window that happens to cross midnight, which a per-window format would have got wrong.
- The absolute time leads and the countdown follows in parentheses. The other order, which the settings card used, still reads as observation-relative and so did not fix anything. The card and the tooltip now share one helper and one phrasing rather than each formatting the same reading its own way; the card also stops printing seconds on a reset time.

## v1.5.95

- feat: the forward proxy now has a real off switch. The existing toggle is interception only — its label has always read "Intercept Enabled" — so turning it off left the proxy blind-tunnelling everything, and the only way to stop forwarding was `FORWARD_PROXY_ENABLED=false` plus a restart. The new Forwarding switch closes the listener, so the port is no longer bound and nothing can connect.
- Closing the listener is the whole enforcement, deliberately: the proxy asks clients for no credentials, so a bound port that answers with a refusal is still a service to probe, and a per-request check is one more thing to forget on a new code path. There is no request-path check at all. It uses `Close`, not `Shutdown` — `Shutdown` waits for in-flight requests, and here those are CONNECT tunnels a Codex session holds open for hours, so the switch would have looked broken.
- The switch is persisted, survives a restart, and reopens the port when switched back on. A config written before it existed has no such key and reads as enabled, so an upgrade does not cut off a deployment that was forwarding. Two enables cannot race into two binds, which would have surfaced as a spurious "address already in use".
- The settings dialog now separates the three reasons the proxy may not be listening, only one of which is fixable there: `FORWARD_PROXY_ENABLED=false` (nothing to configure — a new `available` flag in the API, since this and a flipped switch both reported `running: false`), forwarding switched off here, or a bind error in the server log.
- `Proxy-Authorization` support was considered and dropped: this proxy is reached only by the deployment's own clients, and the credential would have to sit in plaintext in every client's environment and travel before the tunnel's TLS starts. The portal login would also have been the wrong credential — it is bcrypt-verified, so checking it per CONNECT would cost ~50-100ms and make the port a CPU-exhaustion target.

## v1.5.94

Four high-priority findings from a security review of this repo. All four were verified against the source before anything was changed; none was a false positive, and two were worse than reported. See `docs/20260917-02 - Security review fixes.md`.

- fix: the Compose files handed out a publicly known master key. `PROXY_ACCESS_KEY` fell back to `your-super-strong-secret-key` when the variable was unset, and the startup check only rejected the *other* sample value (`your-proxy-access-key`) — at 27 characters the Compose fallback passed both the equality check and the length floor. A deployment that never set the variable therefore ran with a key published in this repo, which admits any client to `/v1*` and authorises `/admin/config/reload`. Both Compose files now fail fast with `${PROXY_ACCESS_KEY:?...}` instead of substituting anything, and `config.IsPlaceholderProxyAccessKey` refuses the whole sample list case-insensitively.
- fix: `GET /v1/responses` enforced the API key's model permissions, credit balance, and rate limit exactly once — at the WebSocket upgrade — and then carried an unbounded number of billable `response.create` frames over a connection Codex holds open for its entire session. A key restricted to one model could ask for any other; a balance could run past zero; the rate limit applied to connections rather than requests. Enforcement now runs per frame, mirroring the HTTP path, and re-resolves the user each time so a disabled account or revoked role takes effect on an open connection rather than at the next reconnect.
- The transport reads client frames in **four** places, not one: the raw relay, the composite replay of buffered frames, the composite steady-state relay, and the continue-thinking fold. A single-site fix would have left three paths open, so all four consult one per-connection authorizer. It returns nil when nothing is enforceable, and a nil authorizer allows everything — master-key deployments keep the relay's existing fast path.
- fix: the forward proxy would relay to any destination a client named, which made it a pivot into everything the server can reach: the database on loopback, any RFC1918 address on the host's networks, and `169.254.169.254` — the cloud metadata service, which hands IAM credentials to whatever asks. With interception on, a third party routing traffic through it would also deposit their prompts and their upstream API keys in this deployment's request log. Destinations in those ranges (plus IPv6 unique-local, link-local, CGNAT, and multicast) are now refused with `403` before either entry point dials.
- Hostnames are resolved before the screen decides, because the alternative is a screen bypassed by any name pointing at loopback — public resolvers already host such names. One blocked answer refuses the destination, since the dialer may pick any of them. A name that cannot be resolved is left to the dial, so a transient DNS failure does not surface as a policy error.
- `FORWARD_PROXY_ALLOW_PRIVATE_DESTINATIONS=true` lifts the screen for deployments that genuinely proxy to an internal host, and logs a startup warning when set. `ENVIRONMENT.md` now documents the `FORWARD_PROXY_*` variables, which it had never listed, and states plainly that the proxy port has no client authentication and must be treated as trusted-network-only.

## v1.5.93

- fix: the Codex usage tooltip squeezed its own labels. The row label carried `white-space: nowrap` plus an ellipsis while the value never shrank, so at 360px the label was always what lost the space — visible as soon as the plan and expiry rows landed in v1.5.92. The tooltip is now 520px wide, a long label wraps instead of being clipped, and a 280px floor keeps short rows aligned.
- Banked reset expiries lost their seconds: `Sep 24, 2026, 8:00 PM` rather than `9/24/2026, 8:00:00 PM`. A credit expires on a day, not at an instant, and the full timestamp was most of the overflow. The settings card and the tooltip now share one `formatCodexExpiry` instead of each calling `toLocaleString()` their own way.

## v1.5.92

- fix: banked reset expiry dates were being erased by the next usage read. Codex reports banked resets from two endpoints with different detail — `/backend-api/*/usage` carries the counts with no dates, `/backend-api/*/rate-limit-reset-credits` carries the individual credits *and* their expiries — and `MergeCodexQuotaSnapshots` replaced the whole block whenever the newer source had one. So the dates arrived, then vanished the next time Codex called `/usage`, leaving the counts on their own. The counts now always come from the newer reading while the dated credits carry forward, and the OAuth channel's refresh gets the same fix since it shares the helper.
- feat: the plan rides alongside the account name instead of only standing in for it. `codexAccountDisplayName` falls back *to* the plan, so naming an account hid its tier; the action-bar chip now reads `Demo User (team) 5h 88% · wk 56%`, and the settings card's plan chip is suppressed only when it would repeat the display name.
- feat: every banked reset expiry is shown, not just one. ChatGPT dates each credit separately, so the soonest expiry sits on the count line and the rest get a row each, in the settings card and the chip tooltip alike.
- The observation log now distinguishes `expiring <date>` from `with no expiry reported` and names how many dated credits arrived. When counts arrive with no date anywhere, it logs the payload's key shape (keys only, never values) — so an unrecognised field name is visible in one run instead of being indistinguishable from an upstream omission.
- fix: snapshots read from a quota endpoint were labelled "Response headers" in the settings card, and the account-label help text still said Codex tokens carry no name or email — untrue since v1.5.90, which reads both from the access token's profile claim.

## v1.5.91

- fix: forward-proxy state was never actually persisted on PostgreSQL. Both settings rows — the new Codex quota snapshots and the pre-existing x-initiator override state — were written with SQLite-only SQL against the raw `*sql.DB` from `requestLogManager.GetDB()`, which does no placeholder conversion. PostgreSQL rejects `?` outright, so every save failed with `pq: syntax error at or near ","` and the rows simply never appeared. Quota snapshots worked in memory but vanished on restart; the x-initiator state had been failing the same way, silently, since it was added.
- Both rows now share one dialect-aware statement (`internal/forwardproxy/settings_store.go`), with the key bound as a parameter rather than concatenated into the SQL. A unit test pins the generated query for both dialects, because the tests run on SQLite and therefore cannot catch a PostgreSQL syntax error by executing it.
- `saveState` now logs its failures. All five of its callers fire and forget, which is why this went unnoticed for so long.
- docs: `AGENTS.md`, `backend-go/AGENTS.md`, and `CLAUDE.md` now say plainly that this project runs on PostgreSQL and that SQLite is a legacy fallback used by the tests. The old wording ("SQLite by default") is what kept producing SQLite-only SQL.

## v1.5.90

- feat: forward-proxied Codex accounts now show who they belong to, read straight from the token cc-bridge already decodes. The access token carries a namespaced `https://api.openai.com/profile` claim with `email`, `email_verified`, and `name` — so the real account identity needs no upstream call at all. This corrects an assumption from v1.5.87: the *standard* `email` claim is id_token-only, but the namespaced profile claim rides the access token. The email is masked at the moment it is read (`j***@example.com`), so the full address never reaches the snapshot store, the API, or a log line. Display order is alias → name → masked email → plan → masked account ID.
- feat: read banked rate-limit reset credits off ChatGPT's quota endpoints as they pass through. `/backend-api/{codex,wham}/usage` and `/backend-api/{wham,codex}/rate-limit-reset-credits` were classified as non-AI paths and blind-forwarded, so their bodies — the only source of banked resets, since the `codex.rate_limits` frame's `credits` block is the separate paid balance — were being discarded. They are now read off a read-only tee and parsed with the parsers the OAuth channel already uses, adding zero upstream requests and retaining no credential. Available/earned counts and the expiry appear in the settings card and the action-bar chip tooltip.
- **`/rate-limit-reset-credits/consume` is never called.** Spending a banked reset is the user's decision; the path matcher rejects anything containing `/consume` and there is no UI for it.
- fix: quota snapshots now merge instead of replacing. Every Codex source is partial in a different way — response headers alone carry `ActiveLimit` and `DetailedLimits`, only the usage endpoints carry banked resets — so a `codex.rate_limits` frame arriving after a usage read would silently wipe the banked resets. `quota.MergeCodexQuotaSnapshots` is now exported and shared by the OAuth channel's refresh and the forward proxy, making it the one definition of what a partial refresh must not erase.
- The observation re-checks the intercept switch rather than trusting the tunnel it arrived on, since a keep-alive connection opened while interception was on outlives the switch being turned off. Whether Codex calls those endpoints on its own is still unverified, so every observation is logged (`[fwd-proxy] observed Codex usage endpoint ...`) — a quiet log means the passive path yields nothing and the refresh has to be driven from this side instead.

## v1.5.89

- feat: name your Codex accounts, and show one action-bar chip per account. Multi-account was already supported end to end — snapshots are keyed per ChatGPT account, the API returns all of them, and the settings dialog renders a card each — but the single chip collapsed to the newest account with nothing identifying it. Two accounts now read `Personal 5h 88% · wk 56%` and `Company 5h 41% · wk 72%` side by side, each with its own tooltip and its own colour, so it is obvious which subscription is running low.
- The label comes from a new per-account alias, editable in the forward proxy dialog and persisted in `forward-proxy.json` next to the existing domain aliases. Codex access tokens carry no name or email — those live in the `id_token`, which never leaves the client — so an operator-assigned label is the only human identifier available. Without one, the label falls back to the plan (`team` / `plus`) and then to the masked account ID, so the chip identifies the account before anyone names it. The masked ID stays visible beside the field, since the alias is a label and not an identity.
- Aliases are resolved when a snapshot is read rather than stored with it, so renaming an account takes effect immediately instead of at the next observation. Blank clears an alias; account IDs keep their case (unlike host aliases, they are opaque); labels are capped at 64 runes, cut on rune boundaries so truncation cannot leave invalid UTF-8 in the config.
- Alias edits are staged and written by the dialog's save button rather than per keystroke, and the Refresh button no longer discards a label being typed — only missing drafts are seeded, with a real reset when the dialog opens.

## v1.5.88

- feat: surface the Codex subscription windows on the request log action bar, so the numbers are visible without opening the forward proxy dialog. The chip reads `5h 88% · wk 56%` (availability, matching the dialog and the OAuth status view) and takes its colour from whichever window is closest to its limit; its tooltip lists every observed account with masked ID, plan, both windows with their reset countdowns, and how long ago each reading was observed. It renders nothing at all until traffic has been seen, rather than showing an empty placeholder.
- Admin-only, at three layers: the endpoint behind it is on the admin portal group, the settings menu that opens the forward proxy dialog is already `v-if="isAdmin"`, and the chip plus its tooltip rows now go through an explicit `canViewCodexUsage` gate. These are a whole subscription's limits, not the caller's own traffic, so a `user`-role session has no business seeing them even though their requests contribute to the numbers. A session that loses access also drops any snapshot it had already fetched.
- No new polling: the chip refreshes on the existing `scheduleForwardProxyConfigRefresh()` trigger, which the log stream fires when a forward-proxied row lands — exactly when new numbers exist — plus one fetch on mount, and it reuses the 1s clock the X-Initiator countdown already runs.
- The per-window mapping moved into `summarizeCodexUsage` and the settings dialog was switched onto it, so the chip, the tooltip, and the card cannot disagree about which field belongs to which window or about when a window counts as reset. Covered by tests including the common case where the 5h window has rolled over but the weekly one has not.

## v1.5.87

- feat: surface Codex subscription usage for forward-proxied traffic. An OAuth channel shows its 5h and weekly limits, but the same account driven through the forward proxy had nowhere to report them — the numbers were on the wire and thrown away. The forward proxy settings dialog now shows one card per ChatGPT account: masked account ID, plan badge, availability bars for both windows, each window's reset datetime with a live countdown, and how long ago the reading was observed.
- Both Codex transports are read, because they report the same numbers differently: the WebSocket sends a `codex.rate_limits` frame (the only source on the transport Codex actually uses once `responses_websockets_v2` is on), while HTTP sends `X-Codex-*` response headers. The 101 handshake and the SSE body carry nothing. Headers are read at response-head time rather than at stream end, since an SSE stream can stay open for minutes while the numbers have already arrived.
- `internal/quota` learned the WebSocket frame's shape rather than gaining a second parser: `rate_limits`/`primary`/`secondary` key aliases plus a `window_minutes` branch alongside the usage endpoint's `limit_window_seconds`. The window-size alias set now lives in one `codexUsageWindowSeconds` helper, because classification and window-minutes previously read it at two call sites — a spelling known to only one of them silently swapped the 5h and weekly windows instead of failing.
- Accounts are identified by decoding the intercepted bearer's claims (`chatgpt_account_id`, `chatgpt_plan_type`), reusing `internal/auth/codex.ParseJWTClaims`, with `Chatgpt-Account-Id` as a fallback for non-JWT credentials. Signature verification is deliberately absent: this labels traffic that is relayed regardless and authenticates nothing, so a forged token can at worst mislabel a snapshot for a request the upstream will reject anyway. The token is never returned, stored, or logged. An unresolved account is dropped rather than recorded under a shared key — a personal and a company account do run through this proxy at once, and merging their windows would report numbers belonging to neither.
- Snapshots live in the forward proxy's own `settings` row (`forward_proxy_codex_quota`, category `forward_proxy`) rather than in `quota.Manager`. That manager is keyed by channel index and forward-proxied accounts are not channels; passing `channelID 0` would let `getOrCreateStatusForChannel` adopt an existing status whose stable ID is empty, hijacking a real channel's quota row. The set is capped at 16 accounts, evicting the least recently observed, since the account ID can originate from a client-supplied header.
- `GET /api/forward-proxy/codex-usage` (admin portal auth, like the other forward-proxy endpoints) returns the snapshots newest first. There is no polling: an empty list means no traffic has been observed yet, not an error, so it answers 200 even when the proxy is not running.
- Percentage, window, reset, and staleness formatting moved into `frontend/src/utils/codexQuotaDisplay.ts` so this card and the OAuth status dialog cannot drift on the 70%/90% colour thresholds or on the rule that a window whose reset time has passed reads as empty. `now` is a parameter in every helper, which is what makes that rule testable.
- Known limitation: the persistence SQL is SQLite-only (`ON CONFLICT`, `?` placeholders), exactly like the existing `forward_proxy_state` row — both need the same treatment for PostgreSQL. The account email is deliberately not fetched: it would mean holding a live bearer in memory and spending it on a request the user never made, for a cosmetic gain over the masked ID and plan badge.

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
