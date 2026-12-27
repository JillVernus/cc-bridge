# Model degrade detection

Status: redesigned in v1.5.169. Conversations are pinned to checked upstream sessions and the sessions are checked
by separate requests. v1.5.166 to v1.5.168 put a question into every request instead; see "Why not a question in every
request".

## Background

Some upstreams route requests to accounts that answer with a weaker model while still reporting and billing the
requested one.

## Agreed with the owner

- It is a channel-level switch, off by default. The admin chooses which models it applies to.
- The conversation is not touched: no added question and no edited response.
- When a request arrives and the last check of its session is older than x minutes, a separate request checks the same
  session. With such small requests every minute is affordable, so that is the default.
- When no healthy session can be found, the turn stops with an error. There is no failover to another channel.
- Checks have a price like any other request.

## The probe

A request of its own that asks for 6 facts of late 2025, with "unknown" allowed, and passes with 4. It uses about 200 to
250 tokens. Healthy accounts named all 6 in 9 of 9 responses and degraded ones none in 7 of 7. Facts of 2026 separate
`gpt-6.3-astra` just as well, but a healthy `gpt-6.2-sol` does not know them.

A degraded account is not a model with older knowledge. Allowed to say "unknown" it does so; forced to answer it is
usually right. For the same low-effort problems it used 126 to 309 output tokens against 16 to 82. So any future question
must:

- **State its date.** Codex always sends `current_date`, which gives "current" facts away.
- **Allow "unknown".** Without it the degraded model usually answers correctly.

## How one such upstream picks accounts

Measured on 2026-12-27. The feature only helps on upstreams that pick the account by session.

| Question | Result |
|---|---|
| New sessions | They land on one shared account, which answered well in 13 of 44 requests, at random |
| What decides the account | `session-id` and `prompt_cache_key` together. `thread-id`, `x-client-request-id` and the metadata have no effect |
| Which IDs reach other accounts | Only a `session-id` that has left the shared account once: 12 of 12 new cache keys then reached other accounts. For other IDs 12 of 12 stayed |
| How an ID leaves | By chance: 3 of the IDs in about 150 requests of one day. Other models, a service tier, a long input and a higher effort did not cause it |
| How long that lasts | About an hour after the last use. 38 and 47 minutes worked, an hour or more did not |
| How many other accounts are good | 16 of 36 (44%) passed 4 of 4 probes. Of 21 that passed once, 5 failed later, 2 of those after a second pass |
| Whether a good account stays good | Yes. Of pairs of checks on one account where the first passed, the second passed in 636 of 641 within 5 minutes and in 194 of 194 later than that |
| Requests at the same time in one session | One of them is often served by another account, and later requests may stay there: seen in all 3 sessions tried. Once a check that started just before a request pushed the conversation to another account, while the check itself and the next one stayed on the old one |
| Requests one after the other in one session | 22 of 22 checks and conversation requests stayed on one account, with two sessions running side by side |

## Approach

### Settings

One JSON column, `channels.degrade_check`, for Responses-pool channels with `serviceType` `responses`:

```json
{"enabled": true, "rules": [{"model": "gpt-6.3-astra"}], "checkMinutes": 1, "searchLimit": 8}
```

`checkMinutes` is 1 to 30 (default 1), `searchLimit` 1 to 20 (default 8). Enabling without a model is rejected by the
form and the API. The model is compared with the one sent upstream, after model mapping. Settings of older versions load;
their `efforts` and `switchSession` are ignored.

### Routing a request

`routeResponsesSession` runs before `ConvertToProviderRequest` in both the single- and multi-channel loops and replaces
the session ID and `prompt_cache_key` sent upstream.

- A conversation, known by its own `prompt_cache_key`, stays in the session it used last. So its prompt cache is lost once
  per change of session.
- Conversations get a session each, because requests at the same time in one session may move to other accounts. A new
  conversation takes a checked session that nobody used in the last 10 minutes. When it takes the last one, a search for
  a spare starts in the background, so that the next conversation need not wait.
- When no free session is known, the request waits for a search. If that finds nothing, it shares the session with the
  fewest conversations.
- The request with which Codex names a new conversation is left alone: it is recognized by an output schema with only a
  `title`. Codex sends it beside the first turn with a cache key of its own, so it took a second session, started a second
  search, and failed when that took longer than the 30 seconds Codex waits.
- Sessions are kept per channel, model and API key, in memory. After a restart they are read back from the request log.

### Checking

- When a request uses a session whose last pass is older than `checkMinutes`, a check runs first and the request waits
  for it, 7 seconds on average. Nothing is checked while nobody uses the channel.
- A check never overlaps a request of its session: it is put off while one is being served.
- A failed check is repeated at once. If both fail, the session is dropped and the waiting request gets another one.
- Responses name the account in `safety_identifier`. When it differs from the checked one, the next request waits for a
  check. If that does not reach the account of the conversation, the session is dropped.
- A check without an answer after 30 seconds, or with an upstream error, decides nothing. The next one is a minute later.

### Searching

- Two sessions are tried at a time, up to `searchLimit` and for at most 60 seconds. A session must pass two probes.
- Each try pairs a new `prompt_cache_key` with the ID of a known session, a seed. An account where at least 2 IDs have
  been and stayed in the past 24 hours counts as the shared one, and an ID that is on it now is no seed. IDs that have
  been on more accounts come first.
- An account that failed is not accepted for 2 minutes, even if it passes then. With no seed, or after 3 probes on such
  accounts, both values are new. After 3 more, the search ends: the upstream has no others to offer.
- Requests for the same channel, model and key share one search. After one that found nothing there is none for 2
  minutes; then, for 30 minutes after a request was turned away, searches go on by themselves.
- If no probe gets any answer, the request is sent as usual, so normal errors and failover apply.

### Keep-alive

Every 5 minutes cc-bridge looks for the best 2 IDs that have been on more than one account, and sends one probe with
each that was not used for 40 minutes. That is at most about 70 requests a day per channel.

### Stopping

A request without a session gets `response.failed` with code `invalid_prompt` and the text
`model degrade detected, request abort`, which Codex 0.180.0 shows as written and does not retry; 403, 422 and unknown
codes were tried 6 times and 502 30 times. Non-streaming requests get HTTP 400. Normal users see this text in their
request log, while other errors are reduced to a code for them.

### Logs

- `degrade_check`: `routed` or `blocked` for client requests, `pass`, `fail` or `inconclusive` for probes. Rows of older
  versions keep their labels. `upstream_account` and `upstream_session` are visible to admins only.
- Probes are logged as client `cc-bridge` with `session check`, `session search` or `session keep-alive`, and have a debug
  log like other requests. They have a price and count towards the channel's quota.
- A check or search is charged to the API key whose request started it, so its user pays, also when other users then share
  the session. The keep-alive belongs to no key.
- Only admins see probes. For normal users the request log, its statistics, active sessions, debug logs and live events
  leave them out. The credit history shows them as `System check` with the amount only, because the balances would not add
  up without them. So the cost in a user's statistics is a little lower than what was debited.
- In the admin's request log, probes have a blue bar at the left edge and `Check`, `Search` or `Keep-alive` as client.
  Requests sent in a checked session have no mark; the tooltip of the client says so.

### Status in the request log

The bar above the request log has one chip per channel with detection, for admins only. It counts down to the earliest
check of a session in use; when the time is over it says `Check on next request`, because nothing runs on a timer. A
click lists the healthy accounts: how many conversations use each, its last and next check, and how long it stays usable
(an hour after its last passed check).

`GET /api/responses/checked-sessions` returns this from memory, with times in seconds from now, so the clock of the
browser does not matter. After a restart the list is empty until the first request reads the sessions from the log.

### Interactions

Continue Thinking and the Responses WebSocket cannot be combined with this feature. The form disables them, the config
normalizer enforces it, and `isResponsesWebSocketEligible` refuses the channel.

## Why not a question in every request

v1.5.166 to v1.5.168 inserted a question after every turn and removed the answer. On real traffic:

- On short messages healthy sessions looked the answer up instead: 17 of 21 replays ended in a web search that the user
  saw. "Never look it up or verify it." stopped that.
- In tool loops healthy sessions left the answer out. All 40 replays did, with every wording tried. That was counted as
  degraded, so working turns were stopped and searches started for nothing. Earlier results that found sessions "go bad
  again" came mostly from this.

Because good accounts stay good, a check every few minutes is enough and none of this is needed.

## Trade-offs

| Choice | Alternative | Why |
|---|---|---|
| Check every few minutes | Check in every request | See above. The price: answers can be degraded until the next check |
| The request waits for the check | Check beside it | Overlapping requests change accounts, so such a check may move the conversation to an unchecked account and report on the old one. The price is about 7 seconds per check, a tenth of the time of a busy conversation at the default |
| Check only when a request arrives | A timer | Nothing is spent while the channel is idle |
| A session per conversation, with a spare | Share sessions | The same reason. The price is about 5 more probes per new conversation |
| Search before the first request | Send it and search beside it | New sessions are mostly degraded, so the first answer would be too. The price is a wait of up to 60 seconds |
| Stop, no channel failover | Try the next channel | The owner wants to be told; failover can be added later |
| Two passes for a new session, two failures to drop one | One each | One probe misjudges accounts that are good only now and then |
| Models only | Models and efforts | The probe is a request of its own, so the effort of the conversation no longer matters |
| Sessions in memory, results in the log | A table for sessions | The log already holds them |
| Facts and threshold as constants | Admin settings | Any change needs recalibration anyway |
| API-key `responses` channels only | Also `openai-oauth` | Official accounts passed every serial test |

## Limits

- On an upstream that does not pick the account by session, only the account watch and the periodic checks remain, and
  a new session may be served by any account. If the response names no account, only the checks remain.
- A turn can still stop when no ID has left the shared account yet, or when no try passes.
- Conversations share a session when no other is found, and one conversation can send requests at the same time. The
  account watch then starts a check once nothing is in flight.
- A model that is not degraded but does not know the facts fails every check. Try a new model on a healthy account
  before adding it. Some weaker models also know the facts, so a downgrade to those is not caught.
- Re-measure when the upstream models change.

## Steps

- [x] Per-request question, verdict, answer removal, log columns (v1.5.166); switching and searching sessions
  (v1.5.167); keep-alive and prices (v1.5.168)
- [x] Redesign step 1: remove the question, the verdict and the response filter
- [x] Redesign step 2: session guard with routing, checks, account watch and shared search
- [x] Redesign step 3: settings, channel form and log labels
- [x] Redesign step 4: real Codex through a local bridge, `gpt-6.3-astra` and `gpt-6.2-sol`: tool loops finished with
  the right result, none stopped, and a start without any known ID was stopped with the message shown
- [x] Redesign step 4b: checks before the request in place of beside it, a session per conversation. Two tool loops of 15
  files at the same time: 36 requests, one account per conversation, no overlap, 3 checks, the first search 16 seconds
- [x] Redesign step 5: full Go suite on the CI runner, `bun run type-check`, `bun test`
- [x] Marker for probes, countdown and list of healthy accounts in the request log

## Commits

- `85f31abd` - Detection (v1.5.166)
- `f0fc6792` - Switching and searching sessions (v1.5.167)
- `4727af26` - Keep-alive and prices (v1.5.168)
- `c2894b9b` - Separate checks and a session per conversation (v1.5.169)
- `2e39fa0d` - Naming request, charges and visibility of checks (v1.5.170)
- `2b8405a6` - Marker, countdown and list of healthy accounts (v1.5.171)
