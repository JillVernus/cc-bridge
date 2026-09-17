# Forward proxy account identity and banked resets

## Background

The Codex OAuth channel has a refresh button that pulls quota plus **banked rate-limit reset
credits** (available count, total earned, expiry) from ChatGPT. Forward-proxied accounts
(v1.5.87-89) show the 5h/weekly windows but nothing about banked resets, and identify accounts
by a masked UUID or an operator-assigned alias.

### What the OAuth channel calls (`handlers/oauth_quota_refresh.go:23`)

| Endpoint | Carries |
| -------- | ------- |
| `/backend-api/{codex,wham}/usage` | windows, plan, and `rate_limit_reset_credits` |
| `/backend-api/{wham,codex}/rate-limit-reset-credits` | banked resets on their own |
| `.../rate-limit-reset-credits/consume` | **spends one — never called by this work** |

`quota.ParseCodexUsagePayload` and `quota.ParseCodexRateLimitResetCreditsPayload` already parse
both shapes, so nothing new has to be written to read them.

### Where the data is, per source (verified 2026-09-17)

| Source | Windows | Banked resets | Email / name |
| ------ | ------- | ------------- | ------------ |
| `codex.rate_limits` WS frame | yes | **no** (`credits` is the paid balance, a different thing) | no |
| `X-Codex-*` response headers | yes | no | no |
| Intercepted access token claims | no | no | **yes** |
| `/backend-api/*/usage` response | yes | yes | yes |

**The access token carries the profile.** Decoding the bearer cc-bridge already reads for
`chatgpt_account_id` shows a namespaced `https://api.openai.com/profile` claim holding `email`,
`email_verified`, and `name`. This corrects the assumption recorded in
`20260916-01` ("email is only in the id_token, which never leaves the client") — that is true of
the *standard* `email` claim, but the namespaced profile claim rides the access token. So the
real account identity needs no upstream call at all.

**Banked resets genuinely need the endpoint.** No passive source carries them.

### Why the forward proxy sees nothing today

`isAIEndpoint` (`forwardproxy/interceptor.go:259`) classifies `/backend-api/wham/usage` as
non-AI, so `proxyRequest` takes the early return at `:289` and blind-forwards it. The TLS *is*
decrypted and the request *is* recorded in Discovery, but the body is never read. If Codex calls
those endpoints itself, the data is already flowing through cc-bridge and being discarded.

Whether Codex calls them is unverified, which is why Step 2 logs every observation: deploying it
answers the question and delivers the feature in the same change.

## Approach

Three layers, cheapest first, no credential ever retained:

1. **Identity from the token we already decode** — profile claim → email + name. No network.
2. **Observe the usage endpoints as they pass** — tee the small JSON body on
   `/backend-api/*/usage` and `/backend-api/*/rate-limit-reset-credits`, parse with the existing
   parsers, merge into the per-account snapshot. No extra request, no token held.
3. **Piggyback refresh** (only if Step 2 shows Codex never calls them) — the button arms a flag;
   the next intercepted request for that account carries a live `Authorization` header, and the
   proxy makes one side call with it, then clears the flag. The credential is never stored beyond
   the in-flight request it came from.

### Constraints

- **Never call `/consume`.** Explicit instruction from the user: banked resets are theirs to
  spend. The path matcher rejects anything containing `/consume`, and there is no UI for it.
- **Never persist or log a bearer**, and never return one through the API.
- **Mask the email at rest.** The snapshot stores the masked form only, so the full address
  never leaves the process.
- **The relay stays byte-transparent.** Observation runs off a read-only tee, exactly like the
  existing capture paths; a parse failure degrades the reading, never the request.

## Steps

- [x] Step 1: Account identity from the access token — read the `https://api.openai.com/profile`
      claim into the intercepted account (email, name), mask the email, and use it in the
      display-name precedence (alias → name → masked email → plan → masked ID)
- [x] Step 2: Observe `/backend-api/*/usage` and `/backend-api/*/rate-limit-reset-credits`
      responses on the MITM path; parse, merge into the snapshot, and log each observation so a
      single deploy also answers "does Codex call these?"
- [x] Step 3: UI — banked resets (available / total, expiry) in the settings card and the
      action-bar chip tooltip
- [x] Step 4: Piggyback refresh button — **not needed, dropped.** Step 2's log answered the
      question: Codex calls both endpoints itself (see below)
- [x] Step 5: `make test` + `bun run type-check` + `bun test`
- [x] Step 6: Version bookkeeping

### Steps 1-3 notes

`interceptedCodexAccount` gained `Email` (masked at the moment it is read, so the full address
never reaches the snapshot store, the API, or a log line) and `Name`. Display precedence is
alias → name → masked email → plan → masked account ID, shared by the card, the chip, and the
tooltip through `codexAccountDisplayName`.

The observation branch sits in `proxyRequest`'s non-capturable early return and re-checks
`IsEnabled()`, for the same reason the capture path below it does: a keep-alive tunnel opened
while interception was on outlives the switch being turned off.
`TestProxyRequestSkipsUsageEndpointsWhenInterceptionIsOff` pins both directions and also asserts
the client still receives the upstream body verbatim.

**Merge, not replace.** `recordInterceptedCodexQuota` now merges each observation into the
previous snapshot via a newly exported `quota.MergeCodexQuotaSnapshots`, and
`mergeCodexQuotaRefresh` was refactored onto the same helper so the OAuth channel and the
forward proxy share one definition of "what a partial refresh must not erase". Without this, a
`codex.rate_limits` frame arriving after a usage read would silently wipe the banked resets —
every source here is partial in a different way (headers alone carry `ActiveLimit` and
`DetailedLimits`; only the usage endpoints carry banked resets). The helper also carries windows
forward, so the reset-credits endpoint cannot report a fully available subscription.

Not covered: the absolute-URL forward path (`handleHTTPForward`). Codex reaches ChatGPT through
CONNECT, so the MITM path is the one that matters; adding it there is a two-line follow-up if a
client ever needs it.

### Step 4 notes — resolved, dropped

**Codex calls both endpoints on its own**, verified on the deployment 2026-09-17:

```
[fwd-proxy] MITM intercept for chatgpt.com
[fwd-proxy] observed Codex usage endpoint /backend-api/wham/usage for 00000000...0001: 1468 bytes, banked resets: 3
[fwd-proxy] observed Codex reset-credits endpoint /backend-api/wham/rate-limit-reset-credits for 00000000...0001: 2038 bytes, banked resets: 3/3
```

Both fire unprompted at startup, so the passive path in Step 2 delivers the banked resets with no
request of our own and no credential held. The piggyback refresh in Step 3 of the Approach has no
remaining job and is dropped rather than deferred — it would add a way to hold a live bearer in
order to fetch data that already arrives for free.

### Banked reset expiries and the plan label (v1.5.92)

Two gaps reported from the deployment: the plan disappeared once an account had a name, and no
expiry date ever appeared beside the banked reset count.

The plan was a display-precedence artefact — `codexAccountDisplayName` falls back *to* the plan, so
a named account lost it. `codexAccountPlanLabel` now returns the plan for display beside the name,
and returns `''` in exactly the case where the name already is the plan.

The missing expiry was a merge defect of the same family as the one Step 2 introduced the merge to
fix, one level deeper. The two sources disagree about *detail*, not just presence: `/usage` reports
`rate_limit_reset_credits` as counts with no dates, while `/rate-limit-reset-credits` reports the
individual credits and their expiries. `MergeCodexQuotaSnapshots` substituted only when the
refreshed block was nil, so a later `/usage` read replaced the dated credits with counts — the
dates arrived and then vanished. `mergeCodexResetCredits` now takes the counts from the newer
reading and carries the credit list, expiry, and earned total forward. A carried-over list can name
a credit since spent, which beats showing no date at all.

The UI also assumed one expiry per account. ChatGPT dates each credit, so the soonest is named on
the count line and the rest get a row each, in both the card and the chip tooltip.

Should a date still not appear, the log now says which side is at fault: `expiring <date>` versus
`with no expiry reported`, the count of dated credits, and — when counts arrive with no date at all
— the payload's key shape (keys only, never values), e.g.
`available_count,credits[0]{id,valid_until}`. That distinguishes an upstream omission from a
parser looking under the wrong field name, in one run rather than several.

### PostgreSQL persistence (v1.5.91)

The same logs showed every observation followed by:

```
[fwd-proxy] failed to persist Codex quota for 00000000...0001: pq: syntax error at or near "," at position 3:41 (42601)
```

The caveat recorded below — "SQLite-only `ON CONFLICT` plus `?` placeholders, inherited from
`forward_proxy_state`" — was not theoretical: this deployment runs PostgreSQL, where `?` is a
syntax error rather than a parameter. Neither row was ever written. Snapshots survived only in
memory, and `forward_proxy_state` had been failing the same way since it was added, unnoticed
because all five of its callers discard the error.

Both now go through `forwardProxySettingUpsertQuery` / `loadSettingsRowQuery` in
`internal/forwardproxy/settings_store.go`, which run `database.ConvertPlaceholders` over the
statement using the dialect from a new `requestlog.Manager.Dialect()` accessor. The key is bound
as a parameter instead of concatenated in. Nothing else in the tree had this bug: every other
caller goes through `database.DB`, whose `Exec`/`Query` convert placeholders already — the raw
`*sql.DB` from `GetDB()` is the one path that does not.

The tests run on SQLite and so cannot fail on PostgreSQL syntax; `settings_store_test.go` asserts
the generated query per dialect instead, and `AGENTS.md` now states outright that PostgreSQL is
what this project runs on.

## Commits

- `f176dd2` - Steps 1-3, 5-6: account identity from the token, usage endpoint observation,
  snapshot merge (v1.5.90). Step 4 held pending the observation log.
- `ff73e51` - Step 4 resolved (Codex calls the endpoints itself, so the piggyback refresh is
  dropped) and the PostgreSQL persistence fix the observation log exposed (v1.5.91).
- `3ab067c` - Banked reset expiry merge fix and the plan label beside the account name (v1.5.92).
