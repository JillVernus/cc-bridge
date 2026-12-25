# Fix verified review findings

## Background
`code-review-dead-code-inefficiency-2026-10-21.md` went through three rounds of adversarial
verification. This plan contains only the findings that survived, with root causes re-read
from the source at the line numbers below.

**Implement from this plan, not from the report.** The report's body still contains
conclusions that were later withdrawn (e.g. §5.3 still cites §3.1, §3.5 still claims a
slice-header panic), and its suggested fix for the Chat billing bug (§4.26) is incomplete.

## Ground rules for the implementer
- **One step = one commit**, in the order below. Each commit bumps the patch version
  (`VERSION` → `make sync-version`) and adds a `CHANGELOG.md` entry in the existing style.
  Tick the step's checkbox and add the hash under **Commits** in the same commit.
- **Touch only the files a step names.** If the fix genuinely needs another file, do it and
  say why under **Deviations**.
- **If the code does not match what this plan says** (line moved, behaviour differs, the
  prescribed fix does not fit), stop and write it under **Deviations** instead of improvising
  a different fix.
- No refactors, no dedup, no dead-code removal, no renames beyond what a step requires.
- SQL must work on PostgreSQL: go through `database.DB`/`database.Tx` (they convert `?`), never
  a raw `*sql.DB`/`*sql.Tx` with `?` placeholders.
- Tests: table-driven with `t.Run()`; handler tests use `gin.SetMode(gin.TestMode)` + `httptest`.
  Every new test must fail (or report a race) on the code before the fix — say in the commit
  message that you checked this.
- Before each commit, from `backend-go/`:
  ```bash
  export GOCACHE=/tmp/gocache-fix
  go build ./... && go vet ./...
  go test ./...
  go test -race ./internal/quota/... ./internal/converters/... ./internal/handlers/... ./internal/config/...
  ```
  No step touches the frontend, so `bun run type-check` is not needed. If you do touch it, run it.

## Operator action (not code, do first)
- [ ] Check whether production logs contain `📦 PostgreSQL database connected: postgres://…`.
  `maskConnString` prints `DATABASE_URL` in full when it is ≤ 50 characters, and otherwise its
  first 30 characters, which usually include the password (Step 4). If the password is in the
  logs, rotate it. Fixing the code does not un-leak existing log files.

## Steps

### Step 1: quota persistence must not share live maps with a goroutine
- [x] Done

**Root cause**
- `internal/quota/usage_manager.go:121-123`: `usageCopy := m.usage` copies a struct holding
  three maps (`usage_types.go:23-27`), so the goroutine gets the *same* maps.
- `go func() { m.dbStorage.SaveAll(usageCopy) }()` runs after the caller unlocks `m.mu`;
  `SaveAll` ranges over the maps with one DB round trip per entry (`db_storage.go:272-289`).
- Meanwhile `IncrementUsage` (`:181`, `:190`), `IncrementResponsesUsage` (`:221`),
  `IncrementGeminiUsage` (`:252`) and `Reset*Usage` (`:273-314`) write those maps under `m.mu`.
  The result is `fatal error: concurrent map iteration and map write`, which kills the process.
  It is not a recoverable panic.
- Secondary: one goroutine per `save()` means commits can land out of order, so an older
  snapshot can overwrite a newer one in the DB.
- Triggered in DB storage mode (`main.go:477-478`) on any channel with a `QuotaType`
  (`handlers/proxy.go:2537`).

**Required change** (`internal/quota/usage_manager.go` only)
- Add one persistence worker per `UsageManager`, started from `SetDBStorage` (start it once
  even if `SetDBStorage` is called again).
- In DB mode, `save()` only signals the worker: a non-blocking send on a `chan struct{}` with
  capacity 1, so a burst of saves coalesces into one write. It must not start a goroutine.
- The worker, on each signal: take `m.mu.RLock()`, **deep-copy** the three maps into new maps
  (`ChannelUsage` is plain values, so copying entries is enough), unlock, then call
  `m.dbStorage.SaveAll(copy)` **outside** the lock. The worker exits when `m.stopChan` closes
  (`Close()`, `:693-694`).
- Leave JSON-only mode (`:130-139`) and `SaveAll`'s signature unchanged.

**Forbidden**
- Holding `m.mu` during `SaveAll` (that serializes every quota increment behind DB I/O).
- Any copy that still shares a map (`x := m.usage`, copying the struct, `maps.Clone` of the
  outer struct only).
- Switching to `DBUsageStorage.IncrementUsage` in this step. That changes reset semantics and
  is a separate decision.

**Tests** (new `internal/quota/usage_manager_test.go`)
- Build a SQLite DB the way `db_storage_test.go:12-27` does, a `ConfigManager` the way
  `handlers/current_channel_test.go:18-38` does (one Messages channel with a `QuotaType`), then
  `NewUsageManager(t.TempDir(), cfgManager)` + `SetDBStorage(NewDBUsageStorage(db))`.
- Run N goroutines × M `IncrementUsage(0, 1)` calls concurrently with occasional
  `ResetUsage(0)`, under `-race`. The old code must report a race or fatal.
- After the goroutines finish, wait (poll with a timeout, no fixed sleep) until
  `NewDBUsageStorage(db).LoadAll()` equals the in-memory usage. This proves the final state is
  persisted and not overwritten by an older snapshot.

### Step 2: response ids must be unique (`resp_0` cross-session history leak)
- [x] Done

**Root cause**
- `internal/converters/responses_converter.go:327-333`: `generateResponseID()` formats
  `getCurrentTimestamp()`, which is `return 0`. Every id is `resp_0`. Callers: `:131`, `:246`,
  `:390`, and `gemini_converter.go:200` (calls `getCurrentTimestamp()` directly).
- The id is returned to the client (`handlers/responses.go:3325`) and recorded as the session
  key (`:3315` → `session/manager.go:80`). A later `previous_response_id=resp_0` resolves to
  whichever session wrote `resp_0` last (`session/manager.go:52-55`), and that session's whole
  history is sent upstream (`providers/responses.go:65,74` → `responses_converter.go:17`).
  Sessions are global, not per API key. So client B can receive context from client A's
  conversation.
- Scope: non-streaming `/v1/responses` routed to `claude`/`openai`/`openaiold`/`gemini`
  upstreams. `responses` upstreams use the upstream's real id.

**Required change** (`responses_converter.go`, `gemini_converter.go`)
- `generateResponseID()` returns `"resp_"` + at least 128 bits from `crypto/rand`, hex-encoded
  (same idiom as `session.generateID`, `session/manager.go:208-214`).
- `gemini_converter.go:200` calls `generateResponseID()`.
- Delete `getCurrentTimestamp()`.

**Tests** (`internal/converters`)
- `generateResponseID()` called many times yields no duplicates and every id has the `resp_`
  prefix.
- Each of `ClaudeResponseToResponses`, `OpenAIChatResponseToResponses`,
  `OpenAICompletionsResponseToResponses` and the Gemini converter, called twice on the same
  input, returns two different `ID`s.

### Step 3: Chat pool streaming must bill without depending on `include_usage`
- [x] Done

**Root cause**
- Billing for Chat streams parses usage out of the bytes *sent to the client*
  (`handlers/chat_completions.go:534` → `extractChatUsageFromSSE` `:867`). If nothing is found,
  `:771` skips `applyChatPricing`, the log price stays 0, and `requestlog/manager.go:810`
  (`record.Price <= 0`) skips the credit debit. The request is effectively free.
- **Gemini upstream:** `converters/chat_to_gemini.go:391` `ConvertGeminiStreamToChat` never
  emits usage. `includeUsage` is unused and `usageMetadata` is never read in the stream loop
  (`:406-473`). Billing is 0 for every Gemini stream.
- **Claude upstream:** the usage chunk is only emitted when the client sent
  `stream_options.include_usage` (`converters/claude_to_chat.go:221`, gate from
  `types/chat_types.go:162-163`). Clients that do not send it are billed 0.
  Separately, input tokens are lost even when it *is* sent: `message_start` usage is ignored
  (`:244-250`) and `message_delta` assigns `s.InputTokens` unconditionally (`:305`), so a delta
  without `input_tokens` resets it to 0. Cache tokens are never read.
- The non-streaming Gemini path counts `candidatesTokenCount` only
  (`chat_to_gemini.go:379-384`), while the Gemini pool bills `candidates + thoughts`
  (`handlers/gemini.go:1450`, `:1582`).

**Required change**
- In `internal/converters`, add a small mutex-protected usage collector (e.g.
  `ChatStreamUsage` with input / output / cache-read / cache-creation tokens and a `seen`
  flag). `ConvertClaudeToChatStream`, `ConvertClaudeStreamToChat` and
  `ConvertGeminiStreamToChat` take a `*ChatStreamUsage` (nil allowed) and fill it from the
  upstream events, **regardless of `includeUsage`**. Update the existing test callers
  (`chat_to_gemini_test.go:489`, `claude_to_chat_test.go:306,379,429`).
- Claude token rules mirror `utils/stream_synthesizer.go:437-456`: read `message_start`
  `message.usage` and `message_delta` `usage`; input and cache fields are only overwritten by
  values > 0, and output takes the latest value. Apply the same rule to the existing
  `claudeToChatStreamState` fields, so the client-visible usage chunk stops reporting 0 input.
  `input_tokens` is Anthropic's non-cached input. Map it to `chatUsageMetrics.InputTokens`
  as-is, with cache fields into `CacheReadInputTokens`/`CacheCreationInputTokens`. Do **not**
  run it through `NormalizeOpenAIInputTokens`, which assumes OpenAI semantics where cached
  tokens are inside the prompt count.
- Gemini: read `usageMetadata` (and the `cpaUsageMetadata` fallback, as
  `handlers/gemini.go:1656-1699` does). Input = `promptTokenCount`,
  output = `candidatesTokenCount + thoughtsTokenCount`. When `includeUsage` is true, emit one
  final chunk before `[DONE]` with `choices: []` and `usage` set. When false, emit no usage
  chunk. Use the same output rule in the non-streaming `ConvertGeminiToChatResponse`.
- In `handlers/chat_completions.go`: `streamClaudeToChat`/`streamGeminiToChat` pass a collector.
  For `claude` and `gemini` service types, the returned usage comes from the collector
  (`ResponseModel` empty, so pricing falls back to the request model as today). The OpenAI
  path keeps using `extractChatUsageFromSSE`.

**Forbidden**
- Always forwarding a usage chunk to clients that did not ask for one.
- Forcing `stream_options.include_usage` onto upstream requests (see Open decisions).

**Tests**
- Converter tests: a Claude stream whose input tokens appear only in `message_start` and output
  only in `message_delta` fills the collector with both, for `includeUsage` true and false. A
  Gemini stream with `usageMetadata` fills the collector in both cases, emits exactly one usage
  chunk when true and none when false.
- Handler tests next to `chat_completions_usage_test.go:22` (same setup): streaming Chat
  requests **without** `stream_options` to a `claude` upstream and to a `gemini` upstream
  record non-zero input/output tokens and a non-zero price in the request log.

### Step 4: `maskConnString` must actually mask the password
- [x] Done

**Root cause**
- `internal/database/postgres.go:66-72` returns the string unchanged when ≤ 50 chars, and
  otherwise `connStr[:30] + "..."`. It is called at `:49` on every successful connect. The
  startup path only ever passes `DATABASE_URL` (`db_storage_init.go:47-50`).
- `postgres://appuser:S3cr3t@db.host:5432/db` (41 chars) is logged in full;
  `postgres://appuser:S3cr3t@db.host:5432/mydb?sslmode=require` logs
  `postgres://appuser:S3cr3t@db.h...`.

**Required change** (`postgres.go` only)
- URL form (`postgres://`, `postgresql://`): parse with `net/url`, log `u.Redacted()`, and also
  replace a `password` query parameter's value. On a parse failure, return a fixed placeholder
  such as `"<unparseable connection string>"`, never the input.
- key=value form: replace the value of `password=` (unquoted or single-quoted) with `***`.
- Drop the length-based truncation.

**Tests** (`internal/database/postgres_test.go` or similar, table-driven): the two URLs above,
a long URL, a URL with `?password=`, a URL with a special character in the password, key=value
with and without quotes, and an unparseable string. No output may contain the password.

### Step 5: Gemini/Chat drag-reorder must work and persist
- [x] Done

**Root cause**
- `ReorderGeminiUpstreams` (`internal/config/config.go:4105-4135`) and `ReorderChatUpstreams`
  (`:4484-4514`) require `len(order) == len(all channels)` (`:4109`, `:4488`). The UI sends only
  non-disabled channels (`frontend/src/components/ChannelOrchestration.vue:1359,1520`,
  `App.vue:1060-1067`), so any disabled channel makes the request fail with 500
  (`handlers/gemini_config.go:400`, `chat_config.go:405`).
- They physically reorder the array and never set `Priority`. Scheduling uses
  `GetChannelPriority` (`config.go:3317-3322`, used at `scheduler/channel_scheduler.go:1194`),
  so already-prioritised channels ignore the new order. And the DB layer persists only
  `priority` (`config/db_storage.go:949`; the `index` argument of `updateChannelTx` is unused)
  and loads `ORDER BY priority, id` (`:527`), so after a restart even priority-0 channels
  revert.
- Physically moving channels also shifts their index, and quota/metrics/rate-limit state is
  still keyed by index in places.

**Required change** (`config.go` only, no frontend change)
- Make both functions behave exactly like `ReorderUpstreams` (`config.go:3198-3228`): reject an
  empty list, validate range and duplicates, do **not** move the array, set
  `Priority = i + 1` for each listed index, then `saveConfigLocked`. Partial lists are allowed,
  as for Messages/Responses. Keep the existing log line style.

**Tests** (`internal/config`)
- Three Gemini channels with one disabled: reordering the two active indices succeeds; array
  order and `Index` values are unchanged; `GetChannelPriority` reflects the new order.
- Same for Chat.
- With `newConfigTestDBStorage` (`config_db_save_test.go:14`; model the test on
  `TestDBConfigStorage_SaveAndLoadChatPersistence`, `:123`): after reorder, save and reload,
  the order by `GetChannelPriority` is preserved.

## Out of scope / open decisions (do not implement)
- **OpenAI-compatible upstreams in the Chat pool** are billed only if the *client* asked for
  `include_usage`. `buildOpenAIRequestForChat` forwards the client's `stream_options` as-is
  (`chat_completions.go:635-653`), and the codebase deliberately does not force it because
  some upstreams reject it (`providers/openai_chat.go:125-126`). Needs a product decision:
  per-channel opt-in to force it, or token estimation like the Messages pool.
  *Decided 2026-12-25* (`20261225-01 - Fix security audit findings.md`, Step 4): always force it,
  with a per-channel opt-out (`streamUsageUnsupported`) that bills from an estimate.
- Responses non-stream creates two sessions per first turn (`providers/responses.go:65` and
  `handlers/responses.go:3298`); the first is orphaned until cleanup.
- Sessions are not scoped per API key; `sess.Messages` is read outside the session lock in
  the converters.
- `ImportAliases` uses a raw `*sql.Tx` with `?` (`requestlog/manager.go:2676`). It fails on
  PostgreSQL, and the UI swallows the 500 (`RequestLogTable.vue:2698`). Priority P1.
- UA resolution takes `cm.mu.Lock()` on the hot path and can do a synchronous full-config DB
  write under it (`config/user_agent.go:208-287`). Priority P1.
- Everything in the report's §4–§8.

## Review checklist (for the reviewer)
- Each commit maps to exactly one step; no unrelated edits; version + changelog bumped.
- Step 1: no map is reachable from two goroutines without `m.mu`; `SaveAll` runs outside the
  lock; the race test fails on the old code.
- Step 2: no remaining `getCurrentTimestamp`; ids come from `crypto/rand`.
- Step 3: billing is independent of `include_usage` for Claude and Gemini; clients without
  `include_usage` see no new chunk; Claude input/cache tokens survive `message_delta`.
- Step 4: no code path returns the raw string; tests cover both forms.
- Step 5: no array move; `Priority` written; DB reload test present.

## Deviations
<!-- Implementer: record any place where the code did not match this plan, and what you did. -->

- **Step 5 commit hash recorded separately.** A commit cannot contain its own hash, so `Step 5:
  \`690e00c\`` and this note landed in a docs-only commit after the Step 5 code commit. Steps 1-4
  were recorded in the following step's commit, which the same constraint allowed.
- **Step 3 handler tests assert pricing without the cache defaults.** The Claude test wanted
  `Price` equal to input+output cost, but pricing derives a cache-read price of 10% and a
  cache-creation price of 125% of the input price when a model does not set them, so the cache
  tokens in the fixture contribute too. The test asserts `InputCost`/`OutputCost` exactly and
  `Price > 0` instead of hard-coding that ratio, so it does not break if the default changes.
- **Step 4 also masks double-quoted values.** lib/pq does not accept them, but the plan asked for
  both quoting forms and covering the third is two characters of regex. Harmless.
- **Step 5's database round-trip test covers Chat only.** Gemini shares the same code path, so a
  second round-trip test would duplicate about forty lines without adding coverage.
- **The Step 4 commit message misstates the subtest breakdown.** It says nine of twelve subtests
  fail on the old code "including the `?password=` form". The count is right; the list is not.
  `password_query_parameter` passes on the old code, because the 68-character string was
  truncated to 30 characters before the query was ever reached, and the ninth failure is
  `url_without_password_is_unchanged`, which fails on exact output rather than on a leak. The
  `?password=` subtest still earns its place: a mutant that skips query masking fails it. The
  branch had already been pushed when this was found, so the message stands and this note is the
  correction.
- **Two follow-up fixes outside the five steps, both to the Step 4 mask.** Review of the pushed
  branch found that the unanchored pattern also matched `password=` inside another field's value,
  so `application_name='password=' password='S3cr3t'` masked to
  `application_name='password=***S3cr3t'` and leaked the real password. That one was introduced by
  Step 4's regex; the code before Step 4 also logged this string, but by a different route (it
  printed short strings whole), so "inherited" would be the wrong word. Anchoring the pattern
  closed it but broke two other inputs, because lib/pq splits fields on `unicode.IsSpace` — wider
  than the regexp `\s` class — and lets a key follow a closing quote with no separator at all. The
  pattern is therefore gone: `maskKeyValueConnString` now tokenises the string with the parser's
  rules, and a differential test compares the mask against `pq.NewConfig`. Neither fix is part of
  this plan's scope; recorded because both change the Step 4 code after Step 4 was closed.

## Commits
- Step 1: `4c3bc46`
- Step 2: `059a804`
- Step 3: `6f15333`
- Step 4: `f1f0de1`
- Step 5: `690e00c`
