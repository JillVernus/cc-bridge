# Capture Devin CLI (Codeium Connect-RPC) traffic in the forward proxy

## Background

cc-bridge's forward proxy is an audit proxy: every agent's model traffic must be recorded in
the request log with the same fidelity as Claude Code, Codex and Antigravity. The Devin CLI
routes through the proxy (`HTTPS_PROXY=http://cc-bridge:3001`), but its model traffic goes to
`server.codeium.com` using **Connect RPC with protobuf** — not Anthropic/OpenAI/Gemini JSON —
so nothing is captured:

1. `server.codeium.com` was not in the intercept domains → blind tunnel. (User has now added
   it to production's `interceptDomains`.)
2. `detectInterceptedRequestKind` doesn't recognise `/exa.*` paths → forwarded raw, no log.

Verified 2026-11-19 against production (http://cc-bridge, portal :3000, proxy :3001):

- `server.codeium.com` is in `interceptDomains` with domain alias `Devin`.
- CONNECT → MITM works end-to-end: proxy presents `CN=server.codeium.com` issued by
  `CC-Bridge CA`, verified by `/usr/local/share/ca-certificates/ccbridge.crt` in the
  devcontainer trust store. `devin -p` completes a turn through the MITM.
- MITM listener negotiates no ALPN → client side is **HTTP/1.1**. Devin's chat turn works
  over HTTP/1.1; no h2 needed (verified live).

## Approach

- Add a `codeium` intercepted-request kind for the Devin chat RPC
  (`/exa.api_server_pb.ApiServerService/GetChatMessage`, Connect server-streaming,
  `application/connect+proto`; other `exa.*` RPCs decided after samples).
- New `codeium*.go` file(s) in `internal/forwardproxy/`: Connect envelope parser
  (`1B flags | 4B BE len | msg`; `0x01` compressed per `connect-content-encoding`,
  `0x02` end-of-stream JSON), schema-less protobuf wire decoder, minimal field mapping
  (model, tokens, session/account, content), and a stream parser exposing
  `Write/GetUsage/GetFirstTokenTime` like `StreamParserWriter`.
- Route `application/connect+proto` responses through a tee into that parser — never
  buffering/blocking the client stream.
- On any decode failure: forward unchanged (always true — we only tee), log the failure,
  still record raw size/path/timing.
- Debug log stores the **decoded** readable form, not raw protobuf bytes.
- Frontend: Devin entries identifiable in list + detail view; minimal, consistent changes.
- Non-chat RPCs: decide logged-or-not after seeing sample frequency/shape; justify in the
  commit/report. Current leaning: not logged (no usage protocol, config chatter → noise).

## Steps

- [x] Verify production interception + MITM/HTTP-1.1 (`devin -p` turn succeeds)
- [x] Capture raw samples via local dev backend on spare ports (own CA installed in
      devcontainer trust store), temp raw-dump in `proxyRequest` → `sample_request/`
      (dump tooling removed after capture)
- [x] Decode samples; map fields with evidence (known prompt text, `--model`, token counts);
      cross-checked against github.com/oakimov/devin-opencode-provider (reference only)
- [x] Implement codeium protocol files (envelopes, wire decoder, stream parser, readable decode):
      `protobuf_wire.go` (schema-less wire decoder), `codeium.go` (Connect envelopes, gzip,
      request/response decoders, credential redaction, debug renderers)
- [x] Wire into `detectInterceptedRequestKind`, `proxyRequest` (`proxyCodeiumResponse`),
      `saveDebugLog`, meta extraction; account identity from protobuf body → `devin:` key;
      channel label `Devin`; transport `connect`; EOS error → record error even on HTTP 200
- [x] Frontend identification + readable rendering: `codeium` type icon, `connect`
      transport icon/label, `devin:` subscription-account label; debug bodies render as JSON
      via existing `ParsedBody.vue`
- [x] Table-driven tests from sanitised samples (`codeium_test.go`); `go test ./...` —
      forwardproxy package green, one pre-existing failure in `internal/requestlog`
      (`TestGetActiveSessions_UsesAPIKeyScope`), which also fails on a pristine `v1.5.134`
      checkout, so it is unrelated to this work;
      `make lint` — codeium files clean (golangci-lint v2 needed for Go 1.27; other findings
      are pre-existing); `bun run type-check` + `bun test subscriptionAccounts` clean
- [x] End-to-end live verification: real `devin` turn through local proxy on :13001 logged
      `codeium`/`swe-2-high`, 8509 in / 36 out / 11648 cache-read, stream, `connect`,
      `Devin` channel, `devin:github|…` account, first-token 1987ms, decoded debug bodies,
      no credential leakage
- [x] VERSION v1.5.135 + CHANGELOG; committed on `feature/devin-codeium-capture`,
      built from `v1.5.134` with only the Codeium hunks (the main working tree also carries
      unrelated uncommitted change sets) and re-verified in isolation: build, `go test -race`
      forwardproxy, full `go test ./...`, lint on new lines, `bun run type-check`, `bun test`

## Constraints carried over from the brief

- Do not restart/redeploy production; read-only inspection only (done via portal API GETs).
- No raw samples or secrets committed; tests use sanitised samples.
- No behaviour change for other providers; PostgreSQL-safe SQL if any hand-written SQL.
- Commit on a branch; do not push.

## Commits

- `c9bb952` - Devin CLI Codeium capture, review rounds 1–3, v1.5.135

## Review round 1 — fixes and evidence (2026-11-19)

Field map re-verified against fresh sanitized captures in
`internal/forwardproxy/testdata/` (real turns through the local proxy, credentials
and identifiers scrubbed at the wire level — see `codeium_fixture_test.go` for the
asserted values):

### GetChatMessage request (Connect envelope → protobuf)

| Field | Type | Meaning | Evidence |
|-------|------|---------|----------|
| #1 | msg | Metadata { #1 ide_name `devin-cli`, #2 version `3000.14.30821`, #3 apiKey `devin-session-token$…` (redacted), #21 userJwt (redacted) } | all req fixtures |
| #2 | str | system prompt | req fixtures (long → size placeholder) |
| #3 | msg ×N | conversation history { #1 msg id (uuid), #2 role (1 user / 2 assistant / 4 tool), #3 text/part msg, #6 tool call, #7 call id, #11 thinking replay, #22 model } | swe2_toolresult.req carries user+assistant+tool-result |
| #10 | msg ×N | tool definitions { #1 name, #2 description, #3 JSON schema } | req fixtures |
| #16 | str | cascade/session id (uuid) | req fixtures → sessionID |
| #21 | str | requested model uid (`swe-2-high`, `claude-fable-5-2-max`, `gpt-6-2-astra-low`, `session-titler`) | req fixtures + live rows |
| #22 | str | execution id | req fixtures (uuid → placeholder) |
| #26 | str | model-assignment JWT | redacted unconditionally in debug doc |
| #27 | str | prompt cache key | req fixtures |
| #28 | str | account identity `github|<uid>:<workspace>` | req fixtures → `devin:` account key |

### GetChatMessage response frame (Connect envelope → protobuf)

| Field | Type | Meaning | Evidence |
|-------|------|---------|----------|
| #1 | str | stream message id `bot-<uuid>` | resp fixtures |
| #3 | str | text delta | `capture probe alpha`, `probe gamma`, tool-result answer |
| #5 | varint | finish reason (2/4→stop, 10→tool_calls) | toolcall resp = 10 → `tool_calls` |
| #6 | msg | tool-call delta { #1 call id `exec:0#…`, #2 name, #3 args JSON } | swe2_toolcall resp: `exec` `{"command": "echo capture-tool-probe-99"}` |
| #7 | msg | ModelUsageStats, **cumulative per frame**, latest wins { #2 in, #3 out, #4 backend-dependent, #5 cache-read, #8 upstream header echo {name,value}, #9 model }. `#4` = cache-creation unless an `openai-*` upstream header is present (#8), in which case it is additional input: claude 3646+2265 → #28 display input 5911; astra 3+11385 → 11388 with `openai-processing-ms`/`openai-version`/`x-request-id` echoed | all resp fixtures, cross-checked against each fixture's own #28 block (asserted in `codeium_fixture_test.go`) |
| #9 | str | reasoning delta | claude_reasoning resp (16 frames), toolcall resp |
| #10 | str | sealed reasoning blob | resp fixtures |
| #15 | str | upstream provider message id `msg_…` | astra resp |
| #17 | str | turn id (uuid) | resp fixtures |
| #23 | str | actual model uid (router-assigned) | observed live (titler → `gpt-6-luna-low`) |
| #28 | msg | Response Statistics display block; machine-readable rows `{#5 key, #4 {#2 float32 value}}` (`input_tokens`/`output_tokens`/`cached_input_tokens`); zero values omit the float; folds cache-creation into input | present on completed turns, absent on truncated/cancelled streams |

Envelopes: `0x01` gzip payload (per-envelope gzip even for the `0x02` EOS
trailer — EOS payload is gzipped `{}`).

### Cancellation (R3)

Real SIGKILL of the `devin -p` client mid-stream: rows finalize `completed`
with partial usage instead of staying `pending`. Previously a dead client left
`proxyRequest` parked in `http.ReadResponse` with a pending row forever
(upstream holds the stream open after devin's cancel). Fix: a per-request
client-liveness watcher (`clientLivenessWatch`) peeks the idle client reader;
on conn death it closes the upstream conn, unblocking the read, and
`finalizeAbortedPendingLog` records the row as `error` /
"client disconnected before upstream response". Unit test:
`TestProxyRequestClientDisconnectFinalizesPendingRow`.

### GetDevstralStream / other chat RPCs (R3)

- Binary contains `exa.api_server_pb.ApiServerService/GetDevstralStream`, but
  **zero calls observed** across 21 captured chat RPCs and 3 model families
  (swe-2-high, claude-fable-5-2-max, gpt-6-2-astra-low).
- `devin models` lists 56 families; **no devstral/mistral model is selectable** —
  the method is linked but unreachable in this build.
- All chat traffic goes to `GetChatMessage`; housekeeping is
  `GetUserStatus` (every ~10s), `GetCliTeamSettings`, `GetCliModelConfigs`,
  `GetAccountManagedPlugins[Bundle]`, `BatchRecordAnalyticsEvents` — correctly
  unlogged.
- Interactive mode (`devin` TUI): not driven — headless `-p` covers the same
  `GetChatMessage` transport.

### Round-1 code changes

- R1: decode failures log path + wire bytes + frame count to the server log and
  mark `upstream_error` on the row (`codeium decode: …`); EOS trailer errors
  still mark `StatusError`. Dead `FinishReason()` removed; `codeiumFinishReason`
  is used by the debug renderers.
- R4: request-side debug fallback (`codeiumRequestFallbackDebugJSON`) never
  receives the body — cannot emit a raw preview of the credential-bearing
  request. Response fallback keeps a bounded UTF-8 preview (model output).
- R5: decoded docs carry `wire_bytes`, and `RequestBodySize`/`ResponseBodySize`
  on Codeium debug entries are set to real wire sizes.
- R6: request history emits Responses-style `input` items (message /
  reasoning / function_call / function_call_output) — `ParsedBody.vue`
  renders them with no frontend change.
- R7: `decodeCodeiumRequest` runs once per request in
  `createInterceptedPendingLog`; the `*codeiumRequestInfo` is passed through
  `proxyCodeiumResponse` / `proxyJSONResponse` / `saveDebugLog`.
- R8: shared `renderedUnmappedFields`/`renderFieldValues`/`codeiumUsageFromStats`
  helpers; `strconv.Itoa`; stale comment fix; Codex/Anthropic quota observers
  removed from the Codeium path (those headers never occur there);
  `devin:` account-label test in `subscriptionAccounts.test.ts`.

## Review rounds 2–3 (2026-11-19)

Round 2 (reviewer: Claude):
- The client-liveness watcher was first armed before `req.Body` was consumed, which raced the
  shared `bufio.Reader` and timed out slow uploads for every provider. It is now armed only for
  the Codeium chat kind, after `req.Write` has forwarded the whole request
  (`TestProxyRequestSlowBodyWhileWatchArms`).
- Token split: `#7.#4` is cache-creation unless the `#7.#8` header echo names an `openai-*`
  header, in which case it folds into input. Every fixture asserts against its own `#28`
  display block.
- Dead Codeium branches in `extractInterceptedClientSession`/`extractInterceptedRequestMeta`
  removed.

Round 3 (blind review by Codex gpt-6.2-sol, findings verified by Claude, fixed by Codex):
- Tool-call deltas are kept behind stable pointers, so interleaved deltas (A, B, A) assemble
  correctly.
- The non-Connect fallback no longer dereferences the request info. The proxy runs without a
  request-log manager when its DB init fails, and the old code panicked and dropped the tunnel.
- The stream parser has an explicit `finish()`: it consumes valid envelopes before a framing
  error, and notes a missing end-of-stream, a trailing partial envelope or malformed EOS JSON
  as a `codeium decode:` marker. Status is unchanged, matching SSE providers on a client cancel.
- The per-frame debug view uses the shared usage mapping.
- `finalizeAbortedPendingLog` is limited to Codeium. Other providers' I/O-aborted rows stay
  `pending` and age out as `timeout`, which statistics exclude, so an idle keep-alive close
  followed by a successful client retry does not inflate their error rates.

Rejected review findings (with evidence): a watcher `finish()` stall (the client's next request
wakes `Peek` in microseconds); decompression bounds and prefix copying (trusted upstream, tiny
frames); raw size measured after HTTP decoding (Connect streams carry no content-encoding); the
router model `#23` (absent from every fixture).

Still unverified: interactive TUI mode; `GetDevstralStream` (linked but unreachable).

## Follow-up: reasoning-effort badge (v1.5.136)

Devin encodes the effort as a model-uid suffix (`swe-2-high`, `claude-fable-5-2-max`,
`gpt-6-2-astra-low`). The request carries no separate field: completion config `#8` is
byte-identical across the low, high and max fixtures. `codeiumModelEffort` copies a known suffix
(low/medium/high/xhigh/max/ultra) into `ReasoningEffort`. The stored model keeps the full uid, so
pricing, filters and stats don't change. The log list drops that suffix from the displayed name
(`stripModelEffortSuffix`), so the row reads `swe-2` plus a `high` badge, like other providers.
Rows captured before v1.5.136 have no stored effort and keep showing the full uid.

