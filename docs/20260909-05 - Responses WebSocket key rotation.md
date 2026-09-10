# Responses WebSocket Key Rotation

Implementation plan. Supersedes Part 1 of
`20260909-04 - Suppress circuit breaker on upstream abnormal drops.md`; Part 2 of that
doc (circuit-breaker suppression) is **deferred**, and the retry design
(`20260909-03`) is **shelved**.

## Background

The upstream relay behind `2:520958-Pro` admits only **one in-flight response per API
key** and kills excess connections at TCP level with no close frame and no error
event. Reproduced directly against the relay with CC-Bridge out of the path:

| Concurrency | Keys | Result |
| --- | --- | --- |
| 2 | 1 key | 1 dropped @ 1080ms, zero frames |
| 3 | 1 key | 2 dropped @ 939ms / 1337ms |
| 2 | 2 distinct keys | both survive (repeated twice) |

Codex fires the interactive turn plus two `gpt-5.6-luna` memory-consolidation tasks
within ~400ms, on separate connections, so all but one get culled. The provider allows
3–5 concurrent connections per **user**, so provisioning 3–5 keys stays inside the
allowance.

`GetNextResponsesAPIKey` is called once per WebSocket dial, so giving concurrent dials
distinct keys gives each its own in-flight slot.

## Approach

Reusing the existing per-channel `keyLoadBalance` is **rejected**:
`GetNextResponsesAPIKey` is shared with the HTTP Responses path
(`responses.go:932`, `responses.go:2144`), so switching the channel to round-robin
would rotate keys for HTTP traffic too and scatter prompt-cache locality there. Whether
keys share a cache is upstream-specific and is the operator's call, per channel.

New field `ResponsesWebSocketKeyRotation bool`, consulted **only** at the WebSocket
dial site.

### What rotation does and does not do

Round-robin hands out the next key in sequence per dial. It is **not** free-slot
selection: nothing tracks which key is currently busy. Long-lived connections keep
their key, same-channel HTTP traffic draws from the same key pool, the sequence wraps,
and `availableKeys` shrinks when a key is marked failed. So this **reduces collisions**
for the observed burst shape (3 dials in quick succession); it does not eliminate them.

A `least-in-flight` strategy would be strictly better but needs a release path — a
lifecycle state that is easy to get wrong. Deferred until rotation is measured in
production.

### Corrections applied from review

1. **Per-channel counter.** A single global WS counter still shares progress across
   channels: with two keys, dials A→B→A give channel A the same key twice
   (`(3-1)%2 == 0`). Counter is keyed by channel stable ID.
2. **OAuth is a no-op.** `buildResponsesWebSocketUpstream` returns for
   `openai-oauth` before any API-key selection (`responses_websocket.go:583`), so the
   toggle cannot affect OAuth channels. Documented, and the UI hides it accordingly.
3. **Composite.** The resolved target's toggle is authoritative, which falls out
   naturally: the composite path calls `buildResponsesWebSocketUpstream` with the
   resolved target upstream.

## Steps

- [x] Step 1: Migration `030_channels_responses_websocket_key_rotation.sql`
      (`BOOLEAN DEFAULT 0`; `convertMigrationSQL` maps it to `DEFAULT FALSE` on
      PostgreSQL).
- [x] Step 2: `config.go` — `ResponsesWebSocketKeyRotation` on `UpstreamConfig` and the
      `*bool` update DTO; apply in the update path; clear it in
      `normalizeUpstreamResponsesWebSocket` for non-Responses pools **and** whenever
      `ResponsesWebSocketEnabled` is false.
- [x] Step 3: `config.go` — per-channel WS counter map + `GetNextResponsesWebSocketAPIKey`
      forcing `round-robin` when the flag is set, else delegating to
      `GetNextResponsesAPIKey`.
- [x] Step 4: `responses_websocket.go:606` — call the new method. No other call site.
- [x] Step 5: `db_storage.go` — insert, select, scan, update, both dialect branches.
- [x] Step 6: `handlers/config.go:1234` — expose in the channel list response.
- [x] Step 7: Frontend — `AddChannelModal.vue` toggle gated on
      `showResponsesWebSocketToggle` **and** WS being on, plus form init, reset,
      edit-load, submit; `api.ts` type; `locales/en.ts` copy.
- [x] Step 8: Tests — normalisation, per-channel rotation independence, N concurrent
      dials draw N distinct keys, single key still works, disabled is identical to
      today, HTTP Responses path unaffected.

## Out of scope

- Circuit-breaker suppression (deferred; see `20260909-04`). Revisit only if breaker
  pressure persists after rotation, and then as a separate default-off per-channel
  exception, because an upstream that accepts upgrades but crashes before every
  response produces exactly the same signature as this overload.
- Transparent retry (shelved; see `20260909-03`).
- **Model-based transport downgrade** — routing `gpt-5.6-luna` over HTTP/SSE while the
  client keeps its WebSocket. Attractive because it works with a single key and would
  also remove the hidden Mode B billing, and tractable because WS frames and SSE `data:`
  payloads are the same objects (`responses_websocket.go:915` prefixes `"data: "` onto
  raw WS frames and feeds them to the SSE parsers). Supporting evidence: the only two
  SSE records on this channel ran 53ms apart on one key and **both** received first
  tokens (7298ms / 10505ms), where WS would have dropped one. Blocked on three
  unknowns: whether Codex tolerates the absence of the WS-only `codex.rate_limits` /
  `codex.response.metadata` / `responsesapi.websocket_timing` events, whether
  `generate: false` prewarm works over HTTP, and per-request transport switching on a
  mixed-model connection.

## Status

All eight steps implemented on 2026-09-09, released as v1.5.81 in `44f42bc`.

Verification:

- `go build ./...` clean; `go vet ./...` clean; `gofmt` clean on all touched files.
- `go test ./...` — all packages pass.
- `go test -race ./internal/config/ -count=5` on the rotation tests — no races.
- `bun run type-check` clean; `bun test` 92 pass / 0 fail.

One pre-existing issue left alone: `internal/providers/openai_stream_test.go` fails
`gofmt -l` on `main` and was not touched here.

Two migration tests needed a fixture fix rather than a code change:
`TestRunMigrations_AddsWebPortalAuthSchemaToExistingDatabase` and
`TestRunMigrations_RetriesPartiallyAppliedWebPortalAuthSchema` seed a database at
schema version 22 without a `channels` table. Migration 022 itself alters `channels`,
so any real v22 database has one; migration 030 is simply the first post-22 migration
to touch that table and so was the first to expose the gap. The fixtures now create a
minimal `channels` table. Broadening `isIgnorableAddColumnMigrationError` to swallow
"no such table" was rejected — that would mask a genuinely missing table in production.

## Follow-up before this helps in production

1. Enable the toggle on `2:520958-Pro` and provision 3–5 keys. The toggle alone does
   nothing with one key.
2. Watch whether breaker pressure persists; only then reconsider `20260909-04` Part 2.

## Commits

- `44f42bc` — all eight steps; released as v1.5.81
