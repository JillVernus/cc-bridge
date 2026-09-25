# Channel concurrency queue

## Background
Channels can already cap requests per minute (`rateLimitRpm`) and queue the excess. Some
upstreams cap how many requests may be *in flight at once* instead, and drop the excess
(e.g. relays that allow one in-flight response per key). RPM cannot express that: a burst
well under the RPM budget still fires everything at once, the upstream drops most of it,
and each drop burns a failover attempt for nothing.

## Approach
- Per-channel limit (not per key): `maxConcurrent` (0 = off), `concurrencyQueueEnabled`,
  `concurrencyQueueTimeout` (seconds, default 300 — long streams hold slots for minutes, so
  the RPM default of 60 s is too short).
- A counting semaphore with a FIFO wait queue, keyed by pool + stable channel ID. Unlike the
  RPM window it must be released: `Acquire` returns an idempotent release func, which the
  caller both `defer`s and calls as soon as the attempt returns, so no exit path (errors,
  client disconnect, failover, panic) can leak a slot. Release hands the slot straight to
  the next waiter.
- Lives on the existing `ChannelRateLimiter` so every handler that already receives it gets
  it without signature changes.
- Checked before the RPM limit, so RPM counts requests when they are actually sent.
- Full / queue timeout: fail over to the next channel like RPM does, but **not** recorded as
  a channel failure — a busy channel is not a broken one, and must not trip the breaker.
- HTTP paths only (Messages, Responses, Chat, Gemini). The Responses WebSocket is left as is:
  its sessions are effectively one-to-one.
- Admin-only visibility: `GET /api/channels/concurrency` + chips on the request-log action
  bar showing `in-flight/limit` and queue length. Channel names stay admin-only.
- Also fix `ClearChannel` never clearing `chat:` RPM state.

## Steps
- [x] Step 1: Config fields, migration 031, DB read/write, update paths, channel list JSON
- [x] Step 2: Concurrency limiter + unit tests
- [x] Step 3: Wire into the 8 HTTP acquire sites (Messages/Responses/Chat/Gemini, single + multi)
- [x] Step 4: Admin status endpoint
- [x] Step 5: Channel modal settings + action-bar chips
- [x] Step 6: Tests, type-check, version + changelog

## Review follow-up
- Self review: a client disconnecting while queued left the log pending (later mislabelled
  `timeout` by the stale sweeper) — now logged as 499 at all 8 sites. UI copy no longer
  promises a 429, since multi-channel mode answers 503 when every channel is full.
- External review: limit changes did not reach requests already holding/waiting, and deleting
  a channel let its waiters through to the deleted channel. The limiter now re-reads the
  channel's limit via `ConfigManager.ConcurrencyLimit` before every release and on a 1 s sync:
  lowered limits apply to the next grant, disabled limits release waiters, deleted channels
  turn waiters away.
- Deferred (agreed with reviewer): releasing the slot during failover retry waits. The wait
  follows an upstream error on this channel, holding the slot keeps pressure off it, and a
  released slot would force the retry to re-queue after already waiting.

## Commits
- `b808277` - Steps 1–6 complete: concurrency limit, queue, admin chips, review fixes
