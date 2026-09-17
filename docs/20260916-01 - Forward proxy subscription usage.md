# Forward proxy subscription usage

## Background

Codex traffic that reaches ChatGPT through an `openai-oauth` **channel** gets its 5h/weekly
limit numbers recorded and rendered (quota store + OAuth status dialog). The same traffic
captured through the **forward proxy** has nowhere to show them: the intercepted request is
logged under the synthetic `subscription:forward-proxy` channel
(`forwardproxy/requestlog_capture.go:37`), which carries no account identity and no quota.

Goal — for forward-proxied ChatGPT traffic, surface:

1. which OAuth account the traffic belongs to,
2. 5h + weekly used-percent, as on the OAuth channel,
3. the 5h + weekly reset datetimes.

### What the wire actually carries (verified 2026-09-16, live account)

| Transport | Source of limits |
| --------- | ---------------- |
| WebSocket `wss://chatgpt.com/backend-api/codex/responses` | in-stream `codex.rate_limits` frame |
| HTTP POST `/backend-api/codex/responses` (SSE) | `X-Codex-*` response headers |
| WebSocket 101 handshake | **nothing** — no `X-Codex-*` headers |
| SSE response body | **nothing** — only `response.*` events; `response.completed` has `usage`, no limits |

Codex 0.154 runs with `responses_websockets_v2 = true`, so the **WebSocket frame is the path
that matters here**; the header path covers older/non-WS clients.

Captured `codex.rate_limits` frame (use verbatim as the test fixture):

```json
{
  "type": "codex.rate_limits",
  "plan_type": "team",
  "rate_limits": {
    "allowed": true,
    "limit_reached": false,
    "primary":   { "used_percent": 0,  "window_minutes": 300,   "reset_after_seconds": 17853,  "reset_at": 1789588378 },
    "secondary": { "used_percent": 44, "window_minutes": 10080, "reset_after_seconds": 240888, "reset_at": 1789811413 }
  },
  "code_review_rate_limits": null,
  "additional_rate_limits": null,
  "credits": { "has_credits": true, "unlimited": false, "balance": null },
  "promo": null
}
```

`window_minutes` 300 = 5h window, 10080 = weekly.

Headers on the HTTP path: `X-Codex-Plan-Type`, `X-Codex-Active-Limit`,
`X-Codex-Primary-Used-Percent`, `X-Codex-Primary-Window-Minutes`, `X-Codex-Primary-Reset-At`,
`X-Codex-Primary-Reset-After-Seconds`, the `Secondary-*` equivalents,
`X-Codex-Primary-Over-Secondary-Limit-Percent`, `X-Codex-Credits-*`.

Account identity: the intercepted `Authorization` bearer is a JWT whose
`https://api.openai.com/auth` claim holds `chatgpt_account_id`, `chatgpt_plan_type`,
`chatgpt_user_id`. **`email` is not in the access token** (it is in the id_token, which never
leaves the client), so the email can only come from `GET /backend-api/wham/usage`.

## Approach

Reuse what the OAuth channel already owns; add only the one thing that does not exist.

**Already reusable as-is**

- `quota.Manager.UpdateFromHeadersForChannel` (`internal/quota/quota.go:363`) — exported,
  already calls `parseCodexHeaders` (`:746`) which reads every `X-Codex-*` header above.
  Used today by `handlers/proxy.go:1545` and `handlers/responses.go:1632`.
- `quota.Manager.UpdateCodexQuotaForChannel` (`:415`) — persistence.
- `fetchCodexOAuthUsageQuota` (`handlers/oauth_quota_refresh.go:214`) + `ParseCodexUsagePayload`
  (`quota.go:971`) — for the optional email/manual-refresh lookup.
- The OAuth status dialog rendering (`frontend/src/components/OAuthStatusDialog.vue`).

**Does not exist: a parser for the `codex.rate_limits` frame.** The OAuth WebSocket channel
sidesteps it — its event switch (`handlers/responses_websocket.go:858-881`) handles only
`response.completed`/`response.done`, then fires `go refreshCodexOAuthQuotaAfterCompletion`
(`:985`, unthrottled, one extra HTTP round trip per completion) to ask the usage endpoint for
numbers the relayed frame already contained.

Rather than copy that poll into the forward proxy, teach the existing
`ParseCodexUsagePayload` the frame's key aliases. The frame is ~90% compatible already
(`used_percent`, `reset_at`, `reset_after_seconds`, `additional_rate_limits`, `credits`,
`plan_type` all match). Three keys differ:

| Frame key | Parser expects | Site | Failure mode today |
| --------- | -------------- | ---- | ------------------ |
| `rate_limits` | `rate_limit` | `quota.go:981` | hard error |
| `primary` / `secondary` | `primary_window` / `secondary_window` | `findCodexUsageWindows:1149` | windows nil |
| `window_minutes` | `limit_window_seconds` | `applyCodexUsageWindow:1187` | **silently dropped** — window size lost and the 5h/weekly classification at `:1158` misfires |

Only the first fails loudly, so a naive "try the frame and see" reads as partial success.

One parser then serves both the usage endpoint and the WS frame, and the existing OAuth
channel can later drop its poll entirely (out of scope here, see below).

### Design decisions

> Two of these were superseded during implementation — the quota-store keying (see Steps 3-4
> notes) and the email lookup (see Step 7 notes). They are left as written so the reasoning
> that led away from them is still readable.

- **Keying**: per OAuth account, `subscription:forward-proxy:<chatgpt_account_id>`, so the
  existing quota store and status UI render it with no new serialization. Two accounts through
  one proxy (the common case here) list as two entries.
- **Never persist the bearer.** Hold it in memory keyed by account, refreshed on each
  intercepted request; persist only the derived snapshot plus account id / plan / email.
  Consequence: after a cc-bridge restart there is no snapshot until the next intercepted
  request — the UI must say "awaiting traffic" rather than showing stale numbers silently.
- **No polling for the numbers.** The frame and the headers are free and per-turn.
  `wham/usage` is used only for a manual "refresh / fetch email" action, through the
  forward proxy's own `Server.httpClient` (`forwardproxy/server.go:110`, `Proxy: nil`) so
  cc-bridge does not route its own call back through itself.
- **Gate on host**: only `chatgpt.com` interception feeds this; skip other intercepted domains.
- **Privacy**: mask the email by default, same treatment as `sanitizeDiscoveryHeaders`.
- **Token death**: a revoked/expired bearer gives 401 on the manual lookup — show last-known
  with an explicit "stale since <time>" and stop retrying per account.

## Steps

- [x] Step 1: Accept the `codex.rate_limits` shape in `internal/quota` — add the three key
      aliases and a `window_minutes` branch to `findCodexUsageWindows`; table-driven tests
      using the captured frame above plus the existing `wham/usage` payload, asserting
      window minutes 300/10080, both reset times, and the 5h/weekly classification
- [x] Step 2: Account identity — decode the intercepted `Authorization` JWT (claims only, no
      signature verification) into `chatgpt_account_id` / `chatgpt_plan_type`; nil-safe on a
      missing or malformed header
- [x] Step 3: Forward-proxy WebSocket hook — add `case "codex.rate_limits":` to the existing
      event switch in `forwardproxy/ws_capture.go:133`, resolve the account from the handshake
      request, persist via `UpdateCodexQuotaForChannel`
- [x] Step 4: Forward-proxy HTTP hook — pass `resp.Header` to
      `UpdateFromHeadersForChannel` from `proxySSEResponse` / `proxyJSONResponse`
      (`forwardproxy/interceptor.go:362`, `:410`)
- [x] Step 5: API — expose per-account snapshots for the forward proxy (alongside the existing
      forward-proxy config/discovery endpoints)
- [x] Step 6: UI — per-account card in `frontend/src/components/ForwardProxySettings.vue`:
      masked account + plan badge, two progress bars, reset datetime + countdown, "updated
      Xs ago", "awaiting traffic" empty state; copy in `frontend/src/locales/en.ts`
- [ ] Step 7: Optional — manual "refresh / fetch email" action calling `wham/usage` with the
      in-memory bearer — **not implemented**, see Step 7 notes
- [x] Step 8: `make test` + `bun run type-check` (+ `bun test` if touched), `make lint`
- [x] Step 9: Version bookkeeping — `VERSION`, `frontend/package.json`, `CHANGELOG.md`

### Step 1 notes

Landed as a new `codexUsageWindowSeconds` helper holding the window-size alias set, so
`findCodexUsageWindows` (classification) and `applyCodexUsageWindow` (window minutes) can
never disagree about which spellings exist. Plural `rate_limits`/`rateLimits` accepted at both
`ParseCodexUsagePayload` and the per-entry lookup in `parseCodexUsageAdditionalLimits`.

Each new test was confirmed non-vacuous by reverting the change and re-running: without the
plural alias they fail with `codex usage payload missing rate_limit`, and with only the
`window_minutes` branch removed they fail with `minutes=0` plus a swapped 5h/weekly
classification — the silent mode described in the table above.

### Step 2 notes

No new JWT code: `internal/auth/codex/jwt.go` already exposes `ParseJWTClaims`, which reads
these claims without signature validation and returns `CodexAuthInfo{ChatGPTAccountID,
ChatGPTPlanType, ChatGPTUserID}`. New `forwardproxy/codex_account.go` only pulls the bearer out
of the header and delegates, with `Chatgpt-Account-Id` as a fallback for non-JWT credentials
(that header carries no plan type, so the token is preferred when both are present).

`interceptedCodexAccount.quotaChannelUID()` owns the key format
(`subscription:forward-proxy:<account_id>`, falling back to the bare
`forwardProxyChannelUID`), so Steps 3 and 4 cannot spell it two different ways.

Hardening: credentials longer than 8KB are dropped undecoded, non-`Bearer` schemes are
rejected, and a nil header map is safe. Signature verification is deliberately absent — this
labels traffic that is relayed regardless and authenticates nothing; a forged token can at
worst mislabel a row for a request the upstream will reject anyway. The bearer itself is never
returned, stored, or logged.

Verified end to end against the real on-disk credential with a throwaway test (since removed):
the live access token resolved to `plan="team"` and the same `account_id` that `auth.json`
records, i.e. the ~1.5KB real payload and its base64 padding decode correctly, not just the
synthetic fixture.

Test-environment findings, unrelated to this change (verified against a clean tree):

- `internal/requestlog` `TestGetActiveSessions_UsesAPIKeyScope` fails on `main` too
  (`manager_stats_test.go:494`, "expected scoped sessions s-one and s-master, got map[]").
- `internal/handlers` `TestSetResponsesChannelStatus_TakenDownChannelClearsTraceAffinity`
  flaked once under `go test ./...` and passed on rerun and in isolation, both with and
  without this change — order/timing dependent.
- `make lint` cannot run at all: golangci-lint v1.64.8 vs Go 1.27.1 toolchain
  ("export data version 4 is greater than maximum supported version 2"). `gofmt -l` and
  `go vet` are clean.

### Steps 3-4 notes

Both transports land in one `recordInterceptedCodexQuota`, so the WebSocket frame and the
X-Codex-* headers can never diverge in how they key, mask, or persist a snapshot. Only the
entry points differ:

- WebSocket (`ws_capture.go`): `observeUpstreamMessage` now computes the event type *before*
  the row guard, because a `codex.rate_limits` frame is worth recording even when no request-log
  row is open — it arrives on handshake-adjacent traffic and after a turn completes.
  `TestWSCaptureTrackerRecordsRateLimitsFrameOutsideATurn` pins both cases, and
  `…DoesNotAffectFirstToken` pins that the frame is not mistaken for the first output token.
- HTTP (`interceptor.go`, `server.go`): `observeCodexQuotaHeaders` runs as the first statement
  of `proxySSEResponse` / `proxyJSONResponse` and right after the `!intercept` return in
  `handleHTTPForward`. Deliberately at response-head time, not at stream end: an SSE stream can
  stay open for minutes, and the numbers are already in the head.

**Deviation from the plan: no `quota.Manager`.** `UpdateCodexQuotaForChannel` /
`UpdateFromHeadersForChannel` are keyed by channel index, and forward-proxied accounts are not
channels. Passing `channelID 0` would let `getOrCreateStatusForChannel` (`quota/quota.go:493`)
adopt an existing status whose stable ID is empty — hijacking a real channel's quota row. The
snapshots instead live in the forward proxy's own `settings` row (`forward_proxy_codex_quota`,
category `forward_proxy`), mirroring `saveState`/`loadState`, while still reusing
`quota.CodexQuotaInfo` and its parsers. The abandoned design left
`interceptedCodexAccount.quotaChannelUID()` behind; it was removed rather than kept unused.

~~Known caveat, inherited not introduced: that persistence SQL uses SQLite-only `ON CONFLICT`
plus `?` placeholders against the raw `*sql.DB` from `requestLogManager.GetDB()`, exactly like
the existing `forward_proxy_state` row. Both would need the same treatment to support
PostgreSQL.~~ **Fixed in v1.5.91** — and it was not a caveat but a live defect: the deployment
runs PostgreSQL, where `?` is a syntax error, so neither row was ever written. See
`20260917-01` § PostgreSQL persistence.

An unresolved account is dropped rather than recorded under a shared key: two accounts do run
through this proxy at once (personal + company), and merging their windows would report numbers
belonging to neither. The frame's `plan_type` wins over the token's, since a token can predate
a plan change.

### Step 5 notes

`GET /api/forward-proxy/codex-usage` → `{ accounts: [...], running }`, newest first, empty
array (never `null`) when nothing has been observed. No refresh/poll semantics: the endpoint
reports what traffic already carried, so "empty" means "no traffic yet", not an error — that is
why it returns 200 with an empty list even when the proxy is not running.

The handler test populates the unexported `codexQuota` map through the reflection helper this
test file already uses (`setUnexportedField`), rather than adding a production-only setter.

### Step 6 notes

The reset-time and percentage formatting moved into `frontend/src/utils/codexQuotaDisplay.ts`
(with `codexQuotaDisplay.test.ts`) instead of being copied out of `OAuthStatusDialog.vue`, so
the two views cannot drift on the 70%/90% colour thresholds or on "a window whose reset time
has passed reads as empty". `now` is a parameter in every helper, which is what makes that rule
testable; the dialog keeps its own copies (rewriting a working, tested component was outside
this change) — folding it onto the shared util is a clean follow-up.

The card shows availability rather than usage, matching the OAuth dialog, and pairs each reset
datetime with a live countdown driven by a 1s clock that only runs while the dialog is open.
"Observed Xs ago" is part of the reading, not decoration: forward-proxied usage is exactly as
fresh as the last relayed request.

Follow-up in v1.5.88: the same snapshots are now also shown as a chip on the request log
action bar, next to the X-Initiator indicator, since that is the page actually being watched
while Codex runs. The chip reports the newest account and its tooltip enumerates all of them.
It refreshes off `scheduleForwardProxyConfigRefresh()` — the log stream already fires that when
a forward-proxied row lands, which is precisely when new numbers exist — so no second poll was
added, and it reuses the existing 1s `overrideClockNow` tick.

Visibility is admin-only at three layers, because these are a whole subscription's limits
rather than the caller's own traffic: the endpoint sits on the admin portal group, the settings
menu that opens this dialog is already `v-if="isAdmin"` in `App.vue`, and the chip and its
tooltip rows go through an explicit `canViewCodexUsage` gate. A demoted session also drops the
snapshot it had already fetched. The window mapping was extracted to `summarizeCodexUsage` so
the card, chip, and tooltip share one definition.

Follow-up in v1.5.89, answering "does it only support one account, and can it show a name?":
multi-account was already supported at every layer (per-account keying, the API list, one card
per account), so the only real gap was the chip collapsing to the newest account with nothing
identifying it. The bar now carries one chip per account.

On names: there is none on the wire. The access token's claims are account ID, plan, and user
ID; the email is in the `id_token`, which never leaves the client. So accounts gained an
operator-assigned alias, stored in `forward-proxy.json` beside `domainAliases` (configuration,
not runtime state, so the config file is the right home). `codexAccountDisplayName` falls back
alias → plan → masked ID, which means the two-account case reads correctly before anyone
configures anything. Aliases resolve on read, not at write, so a rename applies immediately;
they are capped at 64 *runes* because a byte cut would split multi-byte labels.

### Step 7 notes

Not implemented, and not merely deferred. Fetching the account email means calling
`wham/usage` with a bearer captured from relayed traffic, which requires holding a live
credential in the proxy's memory and spending it on a request the user did not make — against
this plan's "never persist the bearer" decision for a cosmetic gain. The masked account ID plus
the plan badge already answer "which account is this?", which was the original ask.

### Step 8 notes

`go build ./...` clean; `go vet` clean on the touched packages; `gofmt -l` flags only the
pre-existing `internal/providers/openai_stream_test.go`. `go test ./...` is green except
`internal/requestlog` `TestGetActiveSessions_UsesAPIKeyScope`, which fails identically on a
clean tree (see Step 2 notes). `bun run type-check` clean; `bun test` 99 pass / 0 fail;
`prettier --check` clean on every touched frontend file except `locales/en.ts`, which was
already unformatted at HEAD at an unrelated line (290) and was left alone. `make lint` still
cannot run at all in this environment (golangci-lint v1.64.8 vs the Go 1.27.1 toolchain).

Re-running the suite after midnight local time (UTC+08, so still the previous UTC day) also
fails `internal/handlers` `TestRequestLogHandlerAdminProviderHistoryUsesScopedModes` and
`…AdminChannelHistoryUsesScopedModes`. Both insert rows at `time.Now().UTC()` minus a few
minutes and then query `duration=today`, so they break in the window where the local day has
rolled over but the UTC one has not. Pre-existing and unrelated to this change — no Go file
differs from the v1.5.87 commit — but worth fixing separately, since it makes the suite
unreliable for eight hours a day in this timezone.

## Out of scope (follow-ups)

- **Retire the OAuth channel's per-completion poll.** Once Step 1 lands, the OAuth WebSocket
  handler can read the `codex.rate_limits` frame it already relays and drop
  `refreshCodexOAuthQuotaAfterCompletion` (`responses_websocket.go:985`), removing one
  upstream HTTP request per completion. Separate change, own testing.
- **Dead endpoint ordering.** `codexOAuthUsageEndpoints` (`handlers/oauth_quota_refresh.go:23`)
  tries `/backend-api/codex/usage` first; that now returns an HTML error page, so every OAuth
  quota refresh wastes a round trip before falling back to `/backend-api/wham/usage`. Two-line
  reorder, unrelated to this feature.
- **Anthropic equivalent** for forward-proxied Claude subscription traffic — not investigated;
  would need its own wire capture first.
- **Fold `OAuthStatusDialog.vue` onto `utils/codexQuotaDisplay.ts`** (see Step 6 notes): the
  dialog still carries its own `formatWindowDuration` / `getRemainingColor` /
  `getEffectiveUsedPercent`. Mechanical, but it touches a tested component, so it deserves its
  own change.
- ~~**PostgreSQL support for the forward proxy's `settings` writes**~~ — done in v1.5.91; both
  rows share one dialect-aware statement in `internal/forwardproxy/settings_store.go`.

## Commits

- `3ae876b` - Steps 1-9 complete (v1.5.87); Step 7 deliberately not implemented
- `ce8e91a` - Action bar chip + admin-only gating (v1.5.88)
- `aae21ea` - Per-account chips + account aliases (v1.5.89)
