# Changelog

## v1.5.190

New UI:

- feat: Quotas can be shown as left or as used, with a switch on the Logs page, the Channels pages and the account panel. All of them follow one choice, and the browser remembers it. The warning colors still depend on what is left.

## v1.5.189

- fix: The log of the new UI marks the search, check and keep-alive requests of model degrade detection with a badge and a tinted row, also on phones and in narrow windows. Before, the mark was small grey text in the client column, which is often hidden.

## v1.5.188

- fix: In the new UI, "Load model names from the upstream" lists the names. Before, it only said how many there were.

## v1.5.187

- fix: With model degrade detection, a second conversation uses the spare healthy account. Before, it could join the account of a conversation that had paused for 2 minutes. One that started before a spare was found now moves to it as soon as it would have to wait, instead of after 30 seconds of waiting.
- fix: In narrow and vertical windows of the new UI, the arrow at the top of the menu closes it. Before, it seemed to do nothing.

## v1.5.186

New UI:

- feat: The sidebar can be collapsed to its icons. The browser remembers it.
- feat: The details of a request open and close smoothly.
- fix: The reasoning effort in the log is a colored badge again instead of small grey text.
- fix: The log table is no longer slightly wider than the page at some window widths.

## v1.5.185

New UI (admins, "New Light" and "New Dark" in the theme menu): every page is new now.

- feat: Logs can be searched over the whole period and limited to problems or slow requests. New requests wait while a row is being read.
- feat: Channels are one list in the order they are tried, and a reserve that can be searched. A side panel with tabs replaces the long form. The page shows which channels a failover rule paused and lets you resume them.
- feat: Settings is one page with ten parts instead of ten dialogs, with one bar to save or discard changes.
- feat: Users and keys, credits and invoices, report, models, proxy discovery and the details of a request have new pages.
- feat: `GET /api/logs` takes `search` (admins only) and `view` (`all`, `problems`, `slow`). The API also tells which channels a failover rule paused and until when a channel is tried first.

Both UIs:

- fix: Saving a channel sends only what was changed in its form. Before, it could undo a change from another tab, a renewed login or a moved quota renewal.
- fix: The old API keys of a channel stay when a new one is refused. Before, the last working key could be lost.
- fix: New Gemini and Chat channels keep their price multipliers, and Gemini channels keep "rejects stream options".
- fix: Editing a model without cache prices no longer makes its cache free.
- fix: The first renewal of a channel quota is entered in Singapore time and can be removed.
- fix: The days of the report begin at midnight in Singapore instead of 8 am. The log shows Singapore time in every browser.
- fix: A request that started while the log was loading no longer disappears until the next refresh.
- fix: Clearing "import from" in the channel form brings the own address back.
- fix: Resetting the usage of a channel finds the channel when its number changed.

## v1.5.184

- feat: Admins can switch to a new UI: "New Light" and "New Dark" in the theme menu. It has a sidebar, an address for each page and one page for all settings. The pages themselves are still the ones of the classic UI and will be replaced one by one. The choice applies to this browser only, and the theme menu at the bottom of the sidebar leads back. Portal users keep the classic UI.
- refactor: Login, messages and channel dialogs are shared by both UIs.

## v1.5.183

- fix: On phones, the theme and log out buttons are on the screen again. The tabs scroll sideways when they do not fit, and the version is not shown.
- fix: A browser window of up to 960 px shows the request log. Before, the table was missing.
- fix: The list of API keys shows the owner by name instead of ID and can be sorted by it, and its row buttons stay in view in narrow windows.
- fix: The button of a channel in the reserve pool says "Enable" instead of "Enabled".
- fix: The empty third statistics card on the channel pages is gone.

## v1.5.182

- fix: A channel form no longer shows a key, model mapping or price that was typed for the channel before but not added.
- fix: A channel can be saved after a price multiplier was typed and cleared again. Before, the server refused the whole save.
- fix: Settings that are turned off or emptied in the channel form are saved now: "Skip TLS Certificate Verification", the content filter of Claude channels, website, response header timeout, API key strategy, request and concurrency limits, and the numbers and models of a quota. Before, the old value stayed on the server and nothing said so. Channels where one of them was turned off earlier should be checked.
- fix: A slow answer for one channel no longer changes the form of the channel opened after it.
- fix: Removing a key in the channel form no longer removes another one when the keys were moved after the form was opened.
- fix: A pasted OAuth login that is cleared again in the channel form is no longer saved.
- refactor: The data and rules of the channel form are shared code now, in preparation for the new UI.

## v1.5.181

- fix: The times in the list of healthy accounts and the countdown above the request log move by one each second. They stopped for almost two seconds and then jumped.

## v1.5.180

- feat: The list of healthy accounts of model degrade detection shows which CC-Bridge API key uses an account instead of only a number.

## v1.5.179

- fix: The request log keeps its channel filter when it refreshes by itself or reconnects. Before, it showed all channels while the filter was still on.
- fix: New requests appear only on the first page of the current day, week or month. Before, they were also added to later pages and to past days. Later pages and past periods now stay as they were loaded, and their statistics follow within 15 seconds.
- fix: A slow answer no longer replaces the page or filter that was opened after it.
- fix: The live statistics match those of the backend. Before, API key groups stood still, and attempts that moved to another channel or timed out were counted until the next refresh.
- fix: The statistics no longer stand still when the log was opened in a background tab.
- fix: Turning on auto-refresh while live takes one click instead of two.
- fix: Phones no longer offer an alias for requests without a client.
- fix: Going back by month no longer skips a month on the last days of a month.
- fix: The marks of changed rows and groups last equally long, also when others change soon after.
- refactor: The request log page is split into small components and shared logic, in preparation for the new UI.

## v1.5.178

- feat: With model degrade detection, an upstream session now serves one request at a time, and requests of other conversations wait for their turn. So conversations can share a healthy account without being moved to another one.
- feat: A new conversation no longer makes cc-bridge look for one more healthy account. It keeps two, and gets another one only for a conversation that has waited 30 seconds in all for others. Before, several short conversations at once left many accounts behind that nobody used. An account counts as in use for 2 minutes after a request instead of 10.
- fix: A healthy session is no longer dropped when the upstream sends its check to another account for a moment. It is set aside and checked again after about 5 minutes, and dropped only after three such checks in a row.

## v1.5.177

- fix: Deleting a channel no longer deletes another one when the list changed before the confirmation, for example because another admin removed a channel. Keys added or removed while editing a channel also stay with that channel.
- fix: The buttons that change the order of keys are gone for Gemini and Chat channels. They moved the keys of the Claude channel with the same number.
- fix: The quota settings of Chat channels are gone. The usage was counted for the Claude channel with the same number, and the Chat page showed the usage of the Gemini channel. Saved settings are cleared when the channel is next saved. The usage already counted for a Claude channel stays until it is reset.
- fix: A channel can be saved right after the load balance strategy was changed. Before, this was refused for up to five seconds.
- fix: When the session ends, open channel forms and delete confirmations are closed. After the next login they acted on the Claude pool.
- fix: Logs without a model and the login rate limits show their texts instead of `requestLog.unknown` and `common.operation`.
- refactor: The web UI was tidied in preparation for a new one: one set of API methods for the four channel pools, shared formats, channel state outside of `App.vue`, and unused code removed.

## v1.5.176

- fix: Codex over WebSocket now uses the backups of a composite rule when its channel cannot be reached or is rate limited. Before, the client got an error on every new connection.
- fix: "Accept these models back" of a composite rule now also applies over WebSocket. An answer from another model is stopped before it reaches the client, and Codex reconnects by itself. With a cooldown set for substituted models, it is on a backup after the first reconnect; without one, it switches to HTTP and the backup after about 6 seconds.

## v1.5.175

- fix: A composite channel that is the only active channel of the Codex or Claude pool now uses the backups of its rules when a channel fails, and for Codex checks the accepted answer models. Before, both worked only while another channel was active too. When every channel of a rule cannot be reached, the client now gets 503 instead of 500, as with several active channels.

## v1.5.174

Fixes for model degrade detection, from a review of v1.5.173:

- fix: A search that ran out of time no longer blocks getting a new session for 10 minutes, and a "New sessions to try" setting of 1 no longer prevents it.
- fix: One failed request no longer switches the rest of a search to the expensive model, and a broad model mapping of the channel no longer turns the cheap models into it.
- fix: An account that failed before and is reached once by chance is no longer taken for the one that new sessions share.
- fix: Behind a composite channel, sessions are checked with the model that is really sent.
- fix: After a restart, two API keys of one channel no longer use the same upstream session, and accounts that failed the first test of a search are left out.
- fix: Repeated searches stop when the detection is turned off or the API key is removed.

## v1.5.173

- feat: When model degrade detection knows no usable session, it now gets a new one on demand. Upstreams that keep new sessions on one shared account move them on once that account reaches its limit per minute, so a search sends up to 40 small requests to `gpt-6-luna` to reach it. Before, this happened only by chance, and requests could be stopped for a long time. A search may now take 90 seconds instead of 60.
- feat: The 2 healthy sessions used last are checked every 30 minutes while idle, for up to 3 hours, so that they are still there after a break. This replaces the requests that kept only their IDs usable (`session keep-alive` in the request log).
- feat: The first of the two tests of a new session goes to `gpt-6.2-sol`, which costs a quarter of `gpt-6.3-astra` and gave the same verdict. The second still uses the model of the conversation.
- feat: The countdown of model degrade detection also shows how many upstream sessions are in use, and a session that waits for its next request no longer hides the countdown of the others.

## v1.5.172

- fix: The request log no longer shows a shield on every request of a channel with model degrade detection, only on the checks themselves and on stopped requests. The tooltip of the client still says `sent in a checked session`.

## v1.5.171

- feat: Show administrators the state of model degrade detection above the request log: a countdown to the next check for each channel, and on click the healthy accounts with their last and next check and how long each stays usable.
- feat: Mark the requests of model degrade detection in the request log with a blue bar and `Check`, `Search` or `Keep-alive` in the client column.

## v1.5.170

- fix: Model degrade detection leaves the request with which Codex names a new conversation alone. It took an upstream session and started a search of its own, and often failed because Codex waits only 30 seconds for it.
- feat: Charge the checks and searches of model degrade detection to the user whose request started them. Only administrators see these requests; normal users see their cost as `System check` in the credit history.
- feat: Capture debug logs for these requests, and shorten the message of a stopped request to `model degrade detected, request abort`. Normal users see this message in their request log; other errors stay reduced to a code.

## v1.5.169

- feat: Model degrade detection no longer adds a question to conversations or edits responses. Each conversation is sent in an upstream session of its own that passed a check instead. When a request arrives and that check is older than "Check again after (minutes)" (default 1), or the upstream account changed, the request first waits for a small separate check of the session, about 7 seconds; after two failures in a row it goes to another session. When no session is free, the request waits for a search of up to 60 seconds, and stops with `model degrade detected` if none has passed.
- fix: Model degrade detection no longer makes Codex look up the added question on the web, and no longer stops healthy conversations that skipped it during tool calls.
- The reasoning efforts and "Switch session after a failed check" settings are gone; existing channels keep working and always use checked sessions. See `docs/20261227-02 - Model degrade detection.md`.

## v1.5.168

- fix: Session searches no longer fail for lack of a session to start from. An upstream forgets such a session about an hour after its last use, so cc-bridge now sends a small request with the best 2 known ones when they were not used for 40 minutes (`session keep-alive` in the request log, at most about 70 a day per channel). A search also no longer starts from a session on the account that new sessions share.
- fix: Price the requests of model degrade detection. Session searches, keep-alive requests and discarded degraded responses now have a price and count towards the channel's quota; discarded responses are charged to the client's API key.

## v1.5.167

- feat: Model degrade detection can move a conversation to a healthy upstream session after a failed check, off by default ("Switch session after a failed check"). The retry goes to a session that passed its last 5 checks, or else to one found by a search with small test requests; "New sessions to try" limits the search (default 8, 0 turns it off). The conversation then stays in that session, and a failed check is retried twice instead of once. It only helps on upstreams that pick the account by session. Test requests appear in the request log as client `cc-bridge`, without a price; the log also records the upstream session for administrators (migration 045).

## v1.5.166

- feat: Add model degrade detection for API-key Responses channels, off by default. The channel form selects the upstream models, and optionally the reasoning efforts, to check. Each checked request carries a short question with a known answer; the answer is removed before the client sees the response. A wrong or missing answer is retried once on the same key, then the turn stops with `model degrade detected`. The request log shows the result, and the upstream account to administrators (migration 044). While it is on, Responses WebSocket and Continue Thinking are turned off for that channel. See `docs/20261227-02 - Model degrade detection.md`.

## v1.5.165

- feat: Show the request log's Time column in 24-hour format and narrow its default width from 140px to 90px. A saved width of 140px moves to the new default; other saved widths are kept.

## v1.5.164

- fix(config): Wait for a reload in progress when the config manager closes, so it no longer writes files afterwards.
- test: Fix three tests that depended on the time zone, on a slow upstream, and on that reload.

## v1.5.163

- fix(security): Fix the confirmed findings of the 2026-12-25 audit (`docs/20261225-01 - Fix security audit findings.md`):
  - Portal: escape names in report chart tooltips; cap login bodies and require `application/json`; stop a login that overlaps a password reset from creating a session; count failed logins and API keys per credential; end the log stream when its session ends. The sample access key and admin password are refused at startup; `.env.example` now leaves them empty.
  - Upstreams: refuse redirects (set the channel's base URL to its final address), cap buffered responses at 64 MiB, serve proxied content under a sandbox CSP, drop cookies in both directions and the client's `?key=`, and sanitize errors inside Messages, Responses and Chat streams for normal users.
  - API keys: rate-limit by key ID, reject requests with duplicate or differently cased `model`, `type`, `service_tier` or `speed` fields, and re-check the key before every WebSocket turn.
  - Billing: always request stream usage from OpenAI Chat upstreams, without showing the usage chunk to clients that did not ask for it. Charge converted streams, Gemini JSON-array streams, `response.incomplete`, and streams the client abandons. Estimate tokens when an upstream reports none. Channels whose upstream rejects `stream_options` need the new "Upstream Rejects Stream Usage" switch (migration 043).
  - Forward proxy: screen the address actually connected to, and limit how far Codeium messages may inflate.
  - Circuit breaker: ignore 400, 413, 422 and client disconnects, and skip a channel only while its recovery timer runs.
  - Invoices: limit self-issue to 5 invoices per user per day. Administrators are not limited.

- fix: Remove temporary Chat Completions file logging and replace captured formatting test data with synthetic examples.
- fix: Require an explicit PostgreSQL password for the Compose sample and live migrations. Existing volumes must use the current database role password.
- docs: Document local image builds separately from published images and add security reporting and issue templates.

- fix(security): Upgrade github.com/andybalholm/brotli to v1.2.7 (GO-2026-6888) and github.com/klauspost/compress to v1.20.2 (GO-2026-6865), fixing reachable decompression vulnerabilities. Keep Go 1.27.3; rebuild existing binaries/images to apply the dependency fixes.

- fix: Preserve issued config snapshots during file hot-reload and synchronize global key-selection strategy reads, fixing races exercised by model-assignment routing during channel updates.

- feat: Add admin-managed API key model assignments by API pool and exact client model. Try the assigned concrete upstream even when disabled, ahead of promotion and affinity; retain channel/model permissions and existing failover rules. Keep assigned requests on their upstream during configured capacity waits and return capacity errors without switching. Save assignments in migration 033 and preserve them across key rotation. Responses WebSocket selects from the first request, releases capacity at turn completion, and requires reconnection when a model needs a different route.

- fix(public-release): replace private invoice branding and payment details with fictional demo assets, sanitize account fixtures, and exclude internal review artifacts.

## v1.5.162

- feat: Add support for Codex `persistent` reasoning effort (resolving wire `"disabled"` paired with `x-codex-turn-metadata` `"persistent"` without mutating upstream payloads, plus mid-conversation `input[].configuration_update` effort switches) across Responses HTTP/WebSocket, continue-thinking, forward proxy, converters, thinking suffixes, and RequestLogTable badges (with `persistent` styling and widened badge max-width).
- fix: Truncate reasoning effort values on valid UTF-8 rune boundaries so multi-byte inputs never fail PostgreSQL UTF-8 validation.

## v1.5.161

- feat: Allow admins to issue invoices for portal users from Credit History and add an Invoice Settings toggle (`allowUserSelfIssue`, disabled by default) controlling whether regular users may self-issue invoices while retaining view/print access to their own invoices.
- fix: Automatically close the Invoice Settings modal dialog after saving succeeds while keeping the confirmation snackbar visible.

## v1.5.160

- feat: Add an admin-configurable Currency per credit conversion rate (`1 Credit = N <Currency>`, default `1`) to Invoice Settings with exact fixed-point calculation, live invoice total preview in the user portal issue dialog, separate Credits and Amount columns in invoice records, per-invoice rate and total snapshots in migrations 041–042, and a conversion rate note rendered above the invoice line-item table whenever the rate is not 1:1.

## v1.5.159

- fix: Measure logged `durationMs` from actual upstream dispatch (`upstreamRequestSentAt` / `requestSentAt`) across Messages, Responses, Gemini, Chat Completions, and Responses WebSocket so concurrency and rate-limit queue wait time no longer skews request duration, streaming duration, or TPS metrics while pre-dispatch queue timeouts and disconnects still record wait time.
- fix: Propagate request context into upstream Chat Completions HTTP calls and finalize multi-channel 499 disconnect request logs so client disconnects cancel in-flight upstream calls instead of leaving logs pending.

## v1.5.158

- fix: Reserve the reset-countdown line height on expanded subscription usage cards (and align compact quota windows below 980px) so idle 5h/7d windows stay aligned across cards.
- fix: Detect non-text Gemini streaming outputs (`functionCall`, `executableCode`, `codeExecutionResult`, `inlineData`, `fileData`) and multi-line/oversized chunks in `FirstTokenDetector`, fixing missing first-token timing on tool-call-only Gemini/Antigravity forward-proxy turns.

## v1.5.157

- feat: Add an optional multiline Payment message field under Invoice Settings Online Payment instructions (e.g. accepted payment methods or remarks) rendered on issued invoices.

## v1.5.156

- feat: Add admin-configurable invoice currency (preset ISO codes plus custom codes, snapshotted per issued invoice in migration 040) and single-select Payment Instructions mode supporting Online Payment (uploaded QR code image + validated http/https payment URL) alongside Bank Transfer. Remove the hardcoded credit-to-HKD equivalence bullet from invoice templates.

## v1.5.155

- fix: Align progress bars and percentages across wide compact quota rows in both countdown and local reset time views.

## v1.5.154

- feat: Show reset countdowns in compact subscription rows. Click a countdown to switch all rows to local reset times and back.

## v1.5.153

- fix(security): Upgrade Go and the Docker builder to 1.27.5 and golang.org/x/net to v0.64.0 (requiring x/crypto v0.60.0) to address GO-2026-7037, GO-2026-7038, GO-2026-7039, GO-2026-7049, GO-2026-7051 and GO-2026-7052. Rebuild binaries and images to pick up the fixes.

## v1.5.152

- feat: Show remaining Codex and Claude subscription quotas in Request Logs as cards or compact rows, with reset countdowns and a remembered layout.

## v1.5.151

- fix(deps): Update Vue, Vue I18n, Vite, PostCSS and affected transitive dependencies. Include the frontend Bun lockfile and use it for frozen installs in Docker builds.
- fix(deps): Update golang.org/x/net to v0.62.0 and golang.org/x/crypto to v0.59.0 to address GO-2026-6866, GO-2026-6860 and GO-2026-5932.

## v1.5.150

- fix: Enforce the configured Codex service tier on every request, including explicit client tiers. Force Default sends `default`. Off preserves the client request.

## v1.5.149

- feat: Add a Codex channel override for Ultrafast on requests with missing/default service tiers. Use `force_fast` for channel configuration and accept the legacy `force_priority` value. Sync independent Ultrafast base and context rates from LiteLLM and use them for billing.

## v1.5.148

- fix: Record Chat Completions reasoning effort (`reasoning_effort`, with fallback to nested `reasoning.effort`, normalized and capped to 32 chars) on request logs so the main log table renders the reasoning-effort badge for `/v1/chat/completions` and forward-proxied Chat Completions requests, and preserve existing `reasoningEffort` across partial SSE log updates.

## v1.5.147

- fix: Normalize Gemini/Antigravity forward-proxied `thinkingLevel` values so numeric enum `100` (and string variants like `EXTRA_HIGH` / `THINKING_LEVEL_XHIGH`, including snake_case `thinking_level`) records as `xhigh` for the request-log effort badge instead of `100`, and ignore unspecified sentinel values (`0` / `THINKING_LEVEL_UNSPECIFIED`).

## v1.5.146

- feat: Move invoice service provider branding (company name, bank account details, uploaded PNG/JPEG/WebP logo and stamp) and portal-user customer billing profiles (company name, multiline address, attn) into the database and WebUI. Adds admin-only Invoice Settings modal and Portal Users billing profile editor (migration 039), embeds uploaded images as immutable `data:` URIs on issued invoices while preserving legacy filesystem assets for historical template invoices, and automatically takes precedence over bundled demo templates once provider settings are configured.

## v1.5.145

- feat: Redesign the debug log body parser (`debugBodyParser.ts`) and viewer (`ParsedBody.vue`) with a unified piece-based model covering Claude Messages, OpenAI Chat Completions, OpenAI Responses (HTTP/SSE/WebSocket JSONL), Gemini/Antigravity (`request` and `response` envelopes), and Codeium/Devin payloads. Adds protocol badges, token estimates, clickable tool schema previews, `call_id`/`tool_use_id` tool-name correlation, sealed/encrypted reasoning & `thoughtSignature` rendering, safe raster-only inline image zoom, O(N) SSE/stream reconstruction with truncation guards, and zero-data-loss `Other Fields` fallback for unrecognized keys.

## v1.5.144

- fix(security): Upgrade `github.com/gorilla/websocket` to `v1.5.4-0.20250319132907-e064f32e3674` to fix `GO-2026-6278` (weak PRNG for WebSocket mask keys).

## v1.5.143

- fix: Improve debug log body parsing to support data-only SSE streams (OpenAI Chat Completions, Gemini `?alt=sse`), Gemini JSON/array streams, Responses WebSocket JSONL streams, truncated JSON/stream recovery with a partial-view indicator, null-safe payload extraction, and error responses. Decompress single-codec compressed forward-proxy request bodies (`zstd`, `gzip`, `deflate`, `br`) for debug capture and metadata extraction without altering forwarded upstream bytes.

## v1.5.142

- fix: Group Devin forward proxy logs and statistics by account across workspaces, including historical logs. Session filters and stored usage remain unchanged.

## v1.5.141

- fix: Redact mapped models in every WebSocket debug frame, including truncated final frames. Apply Responses channel service-tier overrides to Messages bridges and bill/log the effective tier for OAuth and API-key targets, including standard-price priority and forced downgrades.

- fix: Preserve the original client model for composite Responses billing and portal logs across HTTP, WebSocket and continuation requests. Restrict debug mapping redaction to protocol metadata, preserving tool inputs and user content.

- feat: Add a separate channel toggle to bill standard model rates while Force priority is enabled, including explicitly requested priority. Default off preserves priority billing. Preserve actual priority log metadata, A/B pricing selection and channel multipliers; apply service-tier overrides to Responses WebSocket frames too.

- feat: Import, persist and edit LiteLLM priority token/context prices. Replace fixed fast-mode 2x billing with priority rates across Responses, Messages bridges, WebSocket and continuation rounds; missing priority rates use standard prices, with channel multipliers preserved.

- feat: Add an admin billing-model switch in Pricing Settings (requested A or returned B), alongside the existing portal mapping visibility control. Apply the policy across HTTP, WebSocket, hooks and continuation rounds; preserve saved charges and use request pricing when the returned model has no price.

All notable changes to this project are documented here.

## v1.5.137

- fix: Record successful OpenAI Chat Completions streams and their token usage once `[DONE]` is forwarded, even if the client closes before upstream EOF.

## v1.5.136

- feat: Show Devin's reasoning effort as the log effort badge. The effort is the model-uid suffix (`swe-2-high`, `claude-fable-5-2-max`, `gpt-6-2-astra-low`), so it is copied into the reasoning-effort field and the log list shows `swe-2` plus a `high` badge, like other providers. The stored model keeps the full uid; pricing, filters and stats are unchanged.

## v1.5.135

- feat: Capture Devin CLI model traffic in the forward proxy. `GetChatMessage` on `server.codeium.com` (Connect RPC + protobuf) is decoded tee-only and logged as type `codeium` on the `Devin` channel with model, input/output/cache token counts (OpenAI-backed models fold field #4 into input), first-token time, `connect` transport and the `devin:` account. Debug bodies store a readable decoded document with credentials redacted. Decode failures, truncated streams and a missing end-of-stream are recorded as `codeium decode:` notes without changing the forwarded bytes. A Codeium chat whose client disconnects before upstream responds is finalised as `error` instead of staying pending; other providers are unchanged. Housekeeping RPCs (`GetUserStatus`, `GetCliModelConfigs`, analytics) are not logged. Requires `server.codeium.com` in the forward-proxy intercept domains.

## v1.5.134

- fix: Resolve forward-proxy log channel display names by prioritizing subscription account labels, then Intercept Domain aliases, then raw domain/host instead of the redundant "Forward Proxied" placeholder.

## v1.5.133

- fix(security): Require Go 1.27.4 and build Docker images with the patched toolchain to resolve GO-2026-6859 in net/http.
- fix(build): Pin vue3-apexcharts to 1.10.0, compatible with the existing ApexCharts 4.x dependency; fresh installs no longer select a wrapper requiring apexcharts/ssr.

## v1.5.132

- feat: Refresh first-party standard API token prices from LiteLLM in one click, replacing matching custom rates while keeping unlisted models and export settings. Import long-context tiers with a per-model switch to always use base rates. Persist prices, tiers and switches together, report save failures, and synchronize rapid switch changes between instances. New imports are hidden from /v1/models until published.

- fix: Capture Antigravity's wrapped Gemini stream usage and response model, including thinking tokens, record explicit Gemini thinking levels as reasoning effort, and recognize streamGenerateContent endpoints without a request stream flag so streaming duration is shown. Applies to new captures; historical logs are unchanged.

## v1.5.130

- fix: Use captured Codex names or masked emails when no subscription label is saved, consistently across usage, settings, logs, filters, reports and charts. Append an account ID only when the saved label and account type both match another account of the same provider. Show account types in grouped views and retain stable identity grouping.
- feat: Rename subscriptions directly from their usage chips. Identify an unfamiliar account by observing a new forward-proxied request over Live updates, then explicitly selecting and naming the account. Show concurrent candidates instead of guessing; Claude identity appears when response headers arrive.

## v1.5.129

- fix: Prevent delayed config/quota responses from reverting saved proxy visibility or account labels. Initialize reopened label editors from current saved aliases, preserving edits during refresh. Escape embedded quotes in report CSV fields.

- feat: Separate forward-proxied subscription usage from the action bar and distinguish Codex accounts and Claude organizations by editable labels. Hide the section when forwarding or interception is off, the proxy is unavailable/not running, or no visible usage remains; saved labels and history are retained.
- feat: Attribute new forward-proxy request logs to stable subscription identities across HTTP, SSE and Responses WebSocket traffic. Show consistent account labels in the channel column, filters, summaries, reports and provider charts, without splitting history when an account is renamed. Historical rows without identity retain their existing names.
- feat: Save subscription labels independently in the database and import existing Codex labels once. Claude accounts remain grouped by organization. Migration 032 adds an optional request-log identity column; previous binaries can ignore it on rollback.

## v1.5.128

- fix: Record fast-mode metadata on forward-proxied HTTP and Responses WebSocket requests so the main request-log table shows its existing Fast Mode indicator. Claude's `speed: "fast"` maps to the same indicator as OpenAI/Codex's `service_tier: "priority"`. This applies to new requests; forwarding and pricing are unchanged.

## v1.5.127

- fix(security): Require Go 1.27.3 and upgrade golang.org/x/net to v0.60.0, x/text to v0.43.0, x/crypto to v0.58.0, and x/sys to v0.49.0 to clear the 14 known reachable Go advisories. Move Docker builds to Go 1.27 and scan each release build before publication, with fresh base images and uncached scans. Add vulnerability checks for main pushes, pull requests, and weekly schedules. Existing deployments must replace their binaries or images and restart to receive the fixes.

## v1.5.126

- feat: Add an admin-only Hide account action to Claude and Codex quota chips above the request table. Hiding persists across refreshes and restarts, synchronizes over the existing quota stream, and ends automatically when fresh quota data arrives.

## v1.5.125

- fix: Push observed Codex and Claude subscription quota snapshots directly over the existing admin-only log SSE connection. Updates no longer wait for a quiet period or depend on a request-log row being visible, including quota frames received after a request has completed. PostgreSQL notifications carry the persisted snapshot key for cross-instance delivery. Initial load, reconnect and polling fallback still synchronize through the existing API, and older snapshots cannot overwrite newer live readings.

## v1.5.124

- fix: The password mask now walks a key=value connection string with lib/pq's own rules instead of matching with a regular expression. The anchored pattern added in v1.5.123 closed the `application_name='password='` leak but opened two others, both of which log a real password: lib/pq splits fields on `unicode.IsSpace`, which is wider than the regexp `\s` class, so a vertical tab, non-breaking space, next-line or em space separator skipped the field; and lib/pq reads the next key straight after a closing quote, so `user='u'password='S3cr3t'` has no separator for an anchor to find. The mask now tokenises like the parser, copies everything outside the password value through rune for rune, and masks the remainder if the string stops parsing. A new test asks lib/pq what the password is and fails whenever the masked output still contains it.

## v1.5.123

- fix: The password mask only treated `password=` as a field when it started the string or followed a separator. The pattern was unanchored, so a non-password value that itself contained `password=` — `application_name='password=' password='S3cr3t'` — was matched first, its quoted branch ran on into the real field, and the log ended up with `application_name='password=***S3cr3t'`, leaking the password it was supposed to hide. The anchor was too narrow, because lib/pq accepts more than the separators a regexp `\s` class covers; v1.5.124 replaces the pattern with a tokeniser rather than widening it.

## v1.5.122

- fix: Masking a key=value connection string now consumes backslash escapes, so `password=S3\ cr3t` is masked in full. lib/pq reads an escaped space as part of the password, but the mask stopped at the first space and logged the remainder, which the previous fix left in place.
- fix: Pin the precedence between the stream usage collector and the SSE parse for Claude upstreams. The collector has to win, because the usage chunk the client sees carries no cache fields, so a regression there would zero the cache billing without any test noticing.

## v1.5.121

- fix: Reordering Gemini or Chat channels now works and survives a restart. Both handlers demanded an order list covering every channel, while the UI only sends the ones it shows, so a single disabled channel made every drag fail with a 500. They also physically moved the slice and never wrote `Priority`, which is what the scheduler sorts on and the only field the database persists — so channels that already had a priority ignored the new order, and a reload reverted the rest. Both now set `Priority` from the submitted order, exactly as Messages and Responses already did, and leave the array in place.

## v1.5.120

- fix: The startup log no longer prints the database password. `maskConnString` returned the connection string unchanged whenever it was 50 characters or shorter, and otherwise kept its first 30 — both of which span the credential section, since a URL carries it right after the scheme: `postgres://appuser:S3cr3t@db.host:5432/db` was logged whole, and a longer one still logged `postgres://appuser:S3cr3t@db.h...`. It now parses URL forms and redacts the userinfo plus any `password` query parameter, masks a `password=` field in key=value strings whether it is quoted or not, and returns a fixed placeholder instead of the input when the string cannot be parsed.

## v1.5.119

- fix: Chat Completions streams are billed from upstream usage instead of from the bytes echoed to the client. Billing parsed the response it was streaming out, so it only saw usage when the client sent `stream_options.include_usage` — every other client was served for free. Gemini upstreams were worse still: their stream conversion never read `usageMetadata` at all, so a Chat request routed to Gemini was always free. The converters now fill a usage collector from the upstream events regardless of what the client asked for, and the handler prices from that; `include_usage` still decides whether a usage chunk is written out, so clients that never asked for one see no change.
- fix: Claude input tokens survive `message_delta`. Input and cache counts arrive in `message_start` and were being ignored, while `message_delta` assigned the input count unconditionally — so a delta carrying only `output_tokens` reset it to zero. Input and cache fields now only move on a positive value, and output takes the latest value, matching the synthesizer.
- fix: Gemini thinking tokens are billed. The streaming and non-streaming Chat paths counted only `candidatesTokenCount`; `thoughtsTokenCount` is now added, matching what the Gemini pool already did. Streams also fall back to `cpaUsageMetadata` like the Gemini pool does.

## v1.5.118

- fix: Responses ids are random now. Every non-streaming `/v1/responses` reply routed to a `claude`, `openai`, `openaiold` or `gemini` upstream carried the id `resp_0`, because the generator formatted a timestamp helper that returned a constant zero. That id is also the session key behind `previous_response_id`, and sessions are global rather than per API key, so a client sending `previous_response_id=resp_0` was handed the history of whichever conversation wrote it last — possibly another tenant's. Ids now come from 128 bits of `crypto/rand`, and the dead helper is gone.

## v1.5.117

- fix: Quota usage is persisted by one background writer now, instead of a goroutine per increment. `save()` copied the usage struct, which only copies the three map headers, and handed it to a goroutine that kept ranging over those same maps after the caller released the lock — so an increment landing mid-write could kill the process with `fatal error: concurrent map iteration and map write`, taking every in-flight stream down with it. The writer deep-copies the maps under a read lock and writes outside it; because there is only one writer, saves also can no longer land out of order and let an older snapshot overwrite a newer one.

## v1.5.116

- feat: Channels can cap how many requests they serve at once (`maxConcurrent`), for upstreams that drop requests beyond their concurrency allowance — an RPM limit cannot express that, since a burst well under the RPM budget still fires all at once and the upstream discards most of it. A full channel is skipped for the next one, or, with the concurrency queue enabled, its requests wait in arrival order for a free slot (default timeout 300 s, since a slot only frees when a whole response finishes). A busy channel is not recorded as a failure, so it cannot trip the circuit breaker. Applies to the HTTP Messages, Responses, Chat and Gemini paths; the Responses WebSocket is unchanged. Limit changes and channel deletion apply to requests already holding or waiting for a slot, and a client that gives up while queued is logged as a 499 disconnect. Admins see each limited channel's in-flight/limit and queue length as chips on the request-log toolbar.
- fix: Deleting a Chat channel now clears its RPM limiter state; previously a new channel at the same index inherited the old window and queue.

## v1.5.115

- The admin pricing table's Export column is now a switch: publishing a model to `/v1/models` or hiding it takes one click in the list instead of opening the edit dialog, unticking the box and saving. The row's prices are sent back unchanged, and the switch reverts if the save fails.

## v1.5.114

- The Models page states its unit correctly: prices are credits per 1M tokens, with 1 credit = $1, because that is what accounts are actually charged in. The catalog endpoint no longer reports the pricing config's `currency` field either — publishing it denominated the catalog in a currency nothing is billed in.

## v1.5.113

- The Models page writes prices as `$3.75`, not `US$3.75` or `3.75 USD`. Intl's currency style renders the USD code as `US$` outside en-US, and the header read "in USD per 1M tokens"; both are now a bare `$`, matching the admin pricing table.

## v1.5.112

- A Models page lists every priced model with its input, output and cache prices, open to normal portal users and not just admins — until now the prices were only visible in the admin-only pricing dialog, so the person whose key is being billed could not see the rate. Cache prices that the config leaves blank are shown at the value billing actually derives from the input price (the admin table prints those as `-`), and the page states plainly that these are list prices, before any channel multiplier or Codex fast mode.
- fix: The admin pricing handlers no longer mutate the pricing map in place. `GetConfig` returns the manager's live map with the lock already released, so saving a price while anything read it — the pricing page, the new catalog, or `/v1/models` on any proxy request — could trip `fatal error: concurrent map read and map write`, which is a runtime throw that takes the process down along with every in-flight stream. Mutations now run on a copy.

## v1.5.111

- feat: Add an admin log setting to show returned models and model mapping tooltips to portal users. Disabled by default; channel and provider details remain hidden.

## v1.5.110

- The channel pickers in the Codex routing rules — primary, backup and unmatched fallback alike — are sorted by name instead of pool order. Pool order is priority order, so it shuffles under the admin whenever channels are reprioritised; a name is the only stable thing to hunt a channel by. Sorting is numeric-aware, so `codex-2` comes before `codex-10`.

## v1.5.109

- Fixed: a Codex routing rule's backup channels and its "Accept these models back" list were discarded when the channel was saved. The rule editor held both correctly, so the settings looked right until the channel was reloaded and came back empty — which reads as a load failure but was a save one.
- The save path rebuilds each mapping field by field, and an explicit Responses rule took an early return that emitted only the target, from back when such a rule was defined as routing to exactly one channel. The accepted-model list was missing from both branches, so it never reached the server at all. The same rebuild hydrates the editor from a saved channel, which is why a list typed in one session vanished in the next.
- Locked with a source test asserting both fields survive the rebuild, since neither omission fails anything loudly — the request succeeds, the config saves, and the feature is simply off.

## v1.5.108

- Codex composite rules can declare backup channels again, and a rule can now require the model it gets back. Under capacity pressure OpenAI sometimes answers with a cheaper model than the one it was asked for; the substitution is per-channel, so a sibling channel asked for the same model at the same moment still answers correctly, and routing around it is worth doing.
- Backups were never a design decision, only an unfinished one: the validator rejected them outright rather than accepting configuration the router would silently ignore. The router side was the part that was missing. Two chain builders had the same single-target truncation — the scheduler's, and `CompositeMappingChain`, which the Responses WebSocket walks. Fixing only the first would have given `POST /v1/responses` failover while the WebSocket kept routing to one channel.
- A rule's "Accept these models back" list is empty by default, which leaves the check off and every existing channel behaving exactly as before. Entries match as prefixes, so asking for `gpt-5.1-codex` and being served a dated snapshot of it is not a substitution. Prefix matching cannot separate a cheaper same-family variant from a snapshot — an admin who needs that precision lists full model names, since a full name is its own prefix.
- The comparison is against the model the rule *sent*, not the one the client asked for. A composite rule may rewrite the outgoing model, so anchoring on the client's model would mismatch on every request through such a rule and fail over forever. Nothing new is persisted for this: the sent model is already in hand at the call site.
- Checked before the response handler writes anything, so a substituted model fails over with the client having seen no bytes — not even headers. The check leaves the API-key loop immediately rather than rotating keys, because the substitution is a property of the channel; rotating would spend one billed request per key to learn the same thing.
- Substitutions do not go through the failover rules engine. Those rules key on HTTP status and a substitution arrives as a 200 with no code to match, and their `retry` with a wait assumes a condition that clears in seconds, while this one lasts minutes to hours — retrying the same channel buys another billed call and the same weak model. It shares only the output shape, recording `200:model_mismatch > failover > <model>` so the admin table renders it beside every other failover reason.
- Without state, every request pays a wasted round trip to the degraded channel before failing over. The token cost is small — the stream is abandoned at the first frame, so only input is billed — but time-to-first-token doubles for as long as the substitution lasts. So a mismatch puts the (channel, model) pair into cooldown for a configurable window, and routing skips it. Keyed on the model too, because a channel serving one model badly may serve another correctly.
- The cooldown defaults to 0, which means no cooldown: the check still works and every request re-probes the channel, recovering the instant the upstream does. That is a deliberate starting position — each mismatch is logged as a failover row naming the channel, so a few days at 0 produce the measured duration to set the window from rather than a guess.
- The chain filter never empties: if every target is cooling, the primary is used anyway. A wide substitution event would otherwise hard-fail all Codex traffic for the whole window when a weaker answer was available, and a weaker answer beats no answer.
- Cooling pairs and their countdowns appear in the scheduler stats — the endpoint the debugging guide already points at for "why was this channel not picked" — with a resume control per pair and for all. Until now the only way to release a cooldown early was to restart the service. Editing a composite's rules also releases the channels those rules name, since editing is usually the act of responding to the problem.
- Cooldown state is in memory, like the existing failover counters: a sub-hour timer is not the durable runtime state the database is for. A restart clears it, which only means the next request probes again.

## v1.5.107

- fix: `/v1/models` now carries an empty `models` array beside the OpenAI `data` list, so Codex CLI stops logging `failed to refresh available models: missing field 'models'` twice per session — each failure dumping the whole catalogue into the log as the error body. One URL, two consumers: OpenAI-compatible clients read `data`, while Codex's model manager polls the same path expecting ChatGPT's capability endpoint, whose single `models` field holds entries keyed by `slug` with ~38 capability fields, nothing like `{id, object, created, owned_by}`.
- The list is empty rather than a translation of the catalogue. Those entries are what Codex *obeys* — `context_window`, `supported_reasoning_levels`, `tool_mode`, `use_responses_lite` — and this bridge has no source for them per model, so asserting them would trade a log line for wrong client behaviour. Empty decodes cleanly and leaves Codex on the model it was already configured with; nothing about model selection changes.
- It must serialise as `[]` and never `null`, because the consumer is Rust serde and its `Vec<T>` rejects null. That is why the field has no `omitempty` and the handler always passes an initialised slice — the regression test asserts on the raw body, since unmarshalling into a Go slice accepts both and would hide exactly this difference.

## v1.5.106

- Forward-proxied Claude Code rows are labelled `Official Claude` rather than `Anthropic Subscription`. Shorter, and it says the same thing: what distinguishes these rows is that they are the real subscription client rather than an API key.
- The plan is still not part of the label, because this traffic never states it. The OAuth bearer is opaque — there is no `chatgpt_plan_type` equivalent to read — and the unified rate-limit headers report utilization without absolute limits, so pro/max/team cannot be inferred from the quota either. It is only readable from a profile call the proxy may go days without seeing, so the label claims nothing rather than guessing.
- Labels are written at capture time, so stored rows keep the old name and the channel filter and summary totals list both until those rows age out of the window in view — as with the v1.5.104 rename.

## v1.5.105

- The X-Initiator override indicator is gone from the action bar. The feature it reported is forbidden here, and a chip counting down its runtime state advertises it whether or not anyone acts on it.
- Removing the chip took the eleven computeds and sixteen strings that existed only to render it. Leaving them would have left the whole reading assembled and one `v-if` away from returning. The forward-proxy config fetch stays, since the log table still reads domain aliases from it; the settings card and the backend are untouched, so nothing about how the proxy behaves changed.
- feat: auto-refresh is now the same small clickable chip as the Live indicator beside it. Two controls doing the same kind of job — toggle a refresh mechanism, show which one is running — were drawn at two scales, and the wider one was the button spelling out `Auto-refreshing...` in a bar that later has to fit a subscription chip per account.
- The state is carried by the icon that already distinguished it (`mdi-sync` spinning, `mdi-sync-off` at rest) plus the chip's fill, with the wording moved into the tooltip where the Live indicator already keeps its explanation. The label also stays as an `aria-label`, so what left the bar did not leave the accessibility tree.
- feat: the header nav renders icon-only and unfurls a tab's label on hover. Nine tabs at icon+text set the width of the whole header, and the icons are already the thing being aimed at — each one is per-vendor and distinct, so the text was confirming a choice the reader had made before reading it.
- Labels are clipped to zero width rather than removed from the DOM, so screen readers and keyboard focus still get them; `:focus-visible` unfurls the label too, since a keyboard user never hovers. The retro theme's 80px tab minimum and the 70px mobile one were written around a label and would have held the old width around an icon.
- The collapse targets a named `.nav-label`, not a bare span. The four custom vendor icons are rendered as spans by the icon set, and Vuetify makes that span the `v-icon` root, so it carries the same scope attribute the labels do — collapsing on the element name hid Codex, Claude, Gemini and Chat until hover.
- Which tab is active is left to the toggle's active styling, as it was before — the label was never what marked it.

## v1.5.104

- fix: the summary card can finally separate one forward-proxied subscription from another. Every by-provider aggregate grouped on the provider name, which for these rows is the intercepted domain's display label — one bucket for every subscription that shares a host, so both ChatGPT accounts were summed as one row that could not be split, while the log table below named them individually.
- Forward-proxied rows now group by their channel name, through one shared SQL expression used by the summary stats *and* both provider history queries behind the charts. Fixing only the card would have left the chart merging what the card separates, which is the same complaint moved one panel over.
- feat: the channel label names the subscription rather than repeating what the icon says. `Forward Proxied - Demo User (team)` becomes `ChatGPT (team)`; Claude Code reads `Anthropic Subscription`. Every one of these rows already carries the shield icon that says "forward proxied", and the account name was the same person on both subscriptions, so the width went to the part that actually differs.
- The Claude case tests the credential, not just the path. A `/v1/messages` call authenticated with an API key is not a subscription, and labelling it one would be a claim the summary card then totals up; Claude Code is recognised by its `sk-ant-oat…` OAuth bearer or by the oauth beta it negotiates, either signal alone being enough. Traffic that names no subscription — API-key Claude, Gemini, anything unrecognised — keeps the bare `Forward Proxied`.
- A Codex account whose token carries no plan claim is still labelled `ChatGPT`: it is a subscription, it just cannot say which.
- feat: the action-bar chip leads with the plan — `team 5h 45% · wk 36%`. The account name and masked ID stay in the tooltip, where identity belongs; the chip is a gauge, and the name was the part that did not vary between the two accounts.
- Labels are written at capture time, so rows already stored keep their old label and the summary lists old and new keys side by side until those rows age out of the window in view. Folding them together would mean rewriting history, which this does not do.

## v1.5.103

- feat: the usage tooltips now weight what they say. The label column — `5-hour limit`, `Banked resets`, repeated on every row and naming what the reading beside it already says — was the brightest text in the tooltip, putting the emphasis on the part carrying the least. It now sits behind the readings it labels.
- Each window's percentage takes the hue the chip already assigns, at the same thresholds, but per window: the chip can only colour the worse of the two windows, and which one that was is the reason to open the tooltip at all. Amber here means what amber means out there, rather than being a new signal.
- The shades are the ones the reasoning-effort tooltip already uses on this surface, so every dark tooltip in the log table draws from one palette instead of each picking its own green.
- The first row keeps full brightness: it is not a label but the tooltip's header, naming which subscription the rest of the rows are about — and two subscriptions commonly share one proxy.
- The snapshot's age was the other candidate for a hue and was deliberately left plain. On an idle proxy every reading is stale, so the colour would be on most of the time and would stop meaning anything — which is what makes a colour worthless everywhere else it is used.
- Applies to both vendors' chips, since both render through the same rows.

## v1.5.102

- feat: banked Codex resets now say how long they have left, not only the date they lapse — `3 of 3 · expires Sep 21, 6:20 AM (in 2d 13h)`, and a countdown on each of the remaining credits' rows too. A banked reset is the one reading in this tooltip that is use-it-or-lose-it, and it was the only one stating an instant without the time to it, which is exactly the arithmetic v1.5.96 removed from the window rows.
- The time left comes from the helper the window rows already use rather than a second countdown written for credits, so both tick against the same clock and cannot round differently.
- The banked-resets line is now three fields instead of one joined string — count, lapse date, time left — for the reason the window rows were split in v1.5.97: joined, all three arrive in the same grey and none can be weighted.
- An expiry within three days is drawn in amber, the one place this tooltip spends a hue. Everything else here is weighted by brightness because hue already carries severity in this feature, and an expiring credit *is* that meaning: the same "act on this" the chip says when a window nears its limit. It reuses the shade of the high reasoning-effort badge so one colour does not arrive in two tones, and the countdown beside it states the same thing in words, so the colour is emphasis rather than the only carrier. Three days is long enough not to nag and short enough to leave time to spend the credit.
- The forward-proxy settings card renders the same expiries and gets the same countdown and the same urgency, so the two views cannot state one reading two ways. It takes the `warning` theme token rather than the tooltip's fixed amber, since that card also renders on a light surface where a shade tuned for a dark tooltip would be unreadable.

## v1.5.101

- feat: the action bar now carries a Claude subscription chip beside the Codex ones — 5h and weekly percentage remaining, each with the instant it resets. Claude traffic goes through the same forward proxy and Anthropic reports the same two windows on every response, so the only thing missing was reading them.
- Nothing is polled for this. The unified rate-limit headers (`Anthropic-Ratelimit-Unified-5h-Utilization`, `-5h-Reset`, and the `7d` pair) ride on every Messages response the proxy already relays, exactly as the Codex numbers do; the chip is only ever as fresh as the last relayed request, and the tooltip says how long ago that was.
- Two conversions the headers force: Anthropic reports utilization as a 0..1 fraction where the shared shape stores a percentage, and it reports when a window resets but never how long the window is — so the 5h and weekly lengths are named after the windows the headers themselves name. Both were checked against live traffic, where consecutive 5h resets sat exactly five hours apart.
- A response carrying no rate-limit headers records nothing rather than a snapshot reading zero. That is a real case, not a defensive one: a `count_tokens` reply names the organization and workspace but carries no limits at all. A reading with no organization is dropped too, since attributing it to a shared key would average two subscriptions into numbers belonging to neither.
- The two-window type is now shared under a name that describes it (`quota.SubscriptionWindows`, an alias of the Codex struct) rather than copied. Everything downstream — the persisted snapshot, the usage endpoint, the chip and its tooltip — already speaks that JSON, so a parallel struct would have had to match it field for field and would then have been free to drift out of step. The frontend needed no new display logic as a result: the same summary, colour thresholds and reset formatting render both vendors, so one reading cannot be shown two ways.
- Only what was asked for and what is actually reported. Anthropic's fallback, overage and representative-claim headers are captured by nothing, and there is no Opus-specific weekly window in these headers at all — the account observed reports org-level limits only.
- Claude Code authenticates with an opaque bearer rather than a JWT, so unlike a ChatGPT account there is no plan, name or email to label with: the chip reads `Claude` and the tooltip shows the masked organization ID. Snapshots are keyed per organization and survive a restart.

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
